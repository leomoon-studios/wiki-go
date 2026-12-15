package routes

import (
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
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
