package routes

import (
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"wiki-go/internal/auth"
	"wiki-go/internal/basepath"
	"wiki-go/internal/config"
	"wiki-go/internal/oidc/oidctest"
)

func oidcRouteFixture(t *testing.T, base string, private bool) (*config.Config, *oidctest.Provider) {
	t.Helper()
	cfg := ssoRouteFixture(t, base, private)
	cfg.SSO.Enabled = false
	p := oidctest.New("wiki", "secret")
	t.Cleanup(p.Close)
	cfg.OIDC = config.OIDCConfig{Enabled: true, Issuer: p.Issuer(), ClientID: "wiki", ClientSecret: "secret", UsernameClaim: "preferred_username", DefaultRole: "viewer", GroupRoles: map[string]string{"admins": "admin"}}
	cfg.Server.PublicURL = "https://wiki.test"
	p.UserInfo = map[string]any{"preferred_username": "alice", "groups": []any{"admins"}}
	return cfg, p
}

func oidcRouteCookie(t *testing.T, w *httptest.ResponseRecorder, name string) *http.Cookie {
	t.Helper()
	for _, c := range w.Result().Cookies() {
		if c.Name == name && c.Value != "" {
			return c
		}
	}
	t.Fatalf("missing %s cookie", name)
	return nil
}

func completeOIDCRoute(t *testing.T, p *oidctest.Provider, base, target string) *httptest.ResponseRecorder {
	t.Helper()
	start := ssoRouteRequest("GET", target, "", "", "", nil)
	if start.Code != 302 {
		t.Fatalf("start=%d body=%s", start.Code, start.Body.String())
	}
	code, state := p.Authorize(start.Header().Get("Location"))
	return ssoRouteRequest("GET", base+"/api/oidc/callback?code="+url.QueryEscape(code)+"&state="+url.QueryEscape(state), "", "", "", oidcRouteCookie(t, start, "oidc_state"))
}

func TestOIDCRouteReturnDestination(t *testing.T) {
	for _, base := range []string{"", "/wiki", "/docs/wiki"} {
		for _, relative := range []string{"/public?x=1", "/wiki/public?x=%2F"} {
			t.Run(base+relative, func(t *testing.T) {
				cfg, p := oidcRouteFixture(t, base, true)
				if strings.HasPrefix(relative, "/wiki/") {
					file := filepath.Join(cfg.Wiki.RootDir, "documents", "wiki", "public", "document.md")
					if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(file, []byte("# Nested"), 0644); err != nil {
						t.Fatal(err)
					}
				}
				denied := ssoRouteRequest("GET", base+relative, "", "", "", nil)
				if denied.Code != 303 {
					t.Fatalf("private request=%d", denied.Code)
				}
				page := ssoRouteRequest("GET", denied.Header().Get("Location"), "", "", "", nil)
				match := regexp.MustCompile(`class="login-button sso-button" href="([^"]+)"`).FindStringSubmatch(page.Body.String())
				if len(match) != 2 {
					t.Fatal("missing SSO link")
				}
				cb := completeOIDCRoute(t, p, base, html.UnescapeString(match[1]))
				if cb.Code != 303 || cb.Header().Get("Location") != base+relative {
					t.Fatalf("callback=%d %s want=%s", cb.Code, cb.Header().Get("Location"), base+relative)
				}
				cookie := oidcRouteCookie(t, cb, "session_token")
				if got := ssoRouteRequest("GET", cb.Header().Get("Location"), "", "", "", cookie).Code; got != http.StatusOK {
					t.Fatalf("returned page=%d", got)
				}
			})
		}
	}
}

func TestOIDCRouteInactiveSessions(t *testing.T) {
	for _, base := range []string{"", "/wiki"} {
		for _, private := range []bool{false, true} {
			t.Run(fmt.Sprintf("base=%s/private=%v", base, private), func(t *testing.T) {
				cfg, p := oidcRouteFixture(t, base, private)
				cb := completeOIDCRoute(t, p, base, base+"/api/oidc/login")
				oidcCookie := oidcRouteCookie(t, cb, "session_token")
				if got := ssoRouteRequest("GET", base+"/api/users", "", "", "", oidcCookie).Code; got != 200 {
					t.Fatalf("OIDC admin=%d", got)
				}
				local := routeSessionCookie(t, cfg, "localadmin", config.RoleAdmin, nil)
				w := httptest.NewRecorder()
				if err := auth.CreateSessionWithOptions(w, auth.SessionOptions{Username: "alice", Role: "admin", Source: "sso"}, cfg); err != nil {
					t.Fatal(err)
				}
				header := oidcRouteCookie(t, w, "session_token")
				cfg.SSO.Enabled = true
				cfg.OIDC.Enabled = false
				store := filepath.Join(cfg.Wiki.RootDir, "sessions.json")
				if err := auth.InitSessionStore(store); err != nil {
					t.Fatal(err)
				}
				check := ssoRouteRequest("GET", base+"/api/check-auth", "", "", "", oidcCookie)
				if check.Code != 401 {
					t.Fatalf("inactive OIDC auth=%d", check.Code)
				}
				for _, c := range check.Result().Cookies() {
					if c.Name == "session_token" && (c.MaxAge >= 0 || c.Path != basepath.CookiePath()) {
						t.Fatal("incorrect expired cookie")
					}
				}
				if got := ssoRouteRequest("GET", base+"/api/users", "", "", "", oidcCookie).Code; got != 403 {
					t.Fatalf("inactive OIDC admin=%d", got)
				}
				page := ssoRouteRequest("GET", base+"/public", "", "", "", oidcCookie)
				if private {
					if page.Code != 303 || strings.Contains(page.Body.String(), "SSO_ROUTE_MARKER") {
						t.Fatal("private content disclosed")
					}
				} else if page.Code != 200 {
					t.Fatal("public access blocked")
				}
				if err := auth.InitSessionStore(store); err != nil {
					t.Fatal(err)
				}
				for _, c := range []*http.Cookie{local, header} {
					if got := ssoRouteRequest("GET", base+"/api/users", "", "", "", c).Code; got != 200 {
						t.Fatalf("unrelated admin revoked: %d", got)
					}
				}
				if got := ssoRouteRequest("GET", base+"/api/check-auth", "", "", "", oidcCookie).Code; got != 401 {
					t.Fatal("OIDC cookie returned after restart")
				}
			})
		}
	}
}

func TestOIDCRouteFlowCapacityRecovery(t *testing.T) {
	_, p := oidcRouteFixture(t, "/wiki", false)
	for i := 0; i < 2000; i++ {
		r := httptest.NewRequest("GET", "/wiki/api/oidc/login", nil)
		r.RemoteAddr = fmt.Sprintf("198.18.%d.%d:1234", i/256, i%256)
		w := httptest.NewRecorder()
		http.DefaultServeMux.ServeHTTP(w, r)
		if w.Code != 302 || w.Header().Get("Location") == "" {
			t.Fatalf("seed login %d=%d", i, w.Code)
		}
	}
	cb := completeOIDCRoute(t, p, "/wiki", "/wiki/api/oidc/login?redirect=%2Fpublic")
	if cb.Code != 303 || cb.Header().Get("Location") != "/wiki/public" {
		t.Fatalf("full cache callback=%d %s", cb.Code, cb.Header().Get("Location"))
	}
	cookie := oidcRouteCookie(t, cb, "session_token")
	if got := ssoRouteRequest("GET", "/wiki/api/users", "", "", "", cookie).Code; got != 200 {
		t.Fatalf("capacity recovery admin=%d", got)
	}
	// One direct peer cannot evade its budget with untrusted forwarding headers.
	for i := 0; i < 10; i++ {
		r := httptest.NewRequest("GET", "/wiki/api/oidc/login", nil)
		r.RemoteAddr = "203.0.113.25:2345"
		r.Header.Set("X-Forwarded-For", fmt.Sprint(i))
		w := httptest.NewRecorder()
		http.DefaultServeMux.ServeHTTP(w, r)
		if w.Code != 302 {
			t.Fatalf("burst login=%d", w.Code)
		}
	}
	r := httptest.NewRequest("GET", "/wiki/api/oidc/login", nil)
	r.RemoteAddr = "203.0.113.25:2345"
	r.Header.Set("X-Forwarded-For", "203.0.113.99")
	w := httptest.NewRecorder()
	http.DefaultServeMux.ServeHTTP(w, r)
	if w.Code != 429 || w.Header().Get("Retry-After") == "" || w.Header().Get("Location") != "" || len(w.Result().Cookies()) != 0 {
		t.Fatalf("budget rejection=%d", w.Code)
	}
}
