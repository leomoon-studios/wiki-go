package routes

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"wiki-go/internal/auth"
	"wiki-go/internal/basepath"
	"wiki-go/internal/config"
	"wiki-go/internal/crypto"
)

func ssoRouteFixture(t *testing.T, base string, private bool) *config.Config {
	t.Helper()
	previous := basepath.Get()
	basepath.Set(base)
	t.Cleanup(func() { basepath.Set(previous) })
	cfg := newRouteSecurityTestConfig(t)
	cfg.Server.BasePath = base
	cfg.Wiki.Private = private
	cfg.SSO = config.SSOConfig{Enabled: true, UserHeader: "Remote-User", GroupsHeader: "Remote-Groups", GroupRoles: map[string]string{"admins": "admin", "editors": "editor"}, DefaultRole: ""}
	cfg.Server.TrustedProxies = []string{"172.18.0.5"}
	cfg.Users = []config.User{{Username: "localadmin", Role: config.RoleAdmin, Groups: []string{"local-group"}}}
	filename := filepath.Join(cfg.Wiki.RootDir, "documents", "public", "document.md")
	if err := os.MkdirAll(filepath.Dir(filename), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filename, []byte("# SSO_ROUTE_MARKER"), 0644); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func ssoRouteRequest(method, target, body, user, groups string, cookie *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.RemoteAddr = "172.18.0.5:12345"
	if user != "" {
		r.Header.Set("Remote-User", user)
		r.Header.Set("Remote-Groups", groups)
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	http.DefaultServeMux.ServeHTTP(w, r)
	return w
}

func ssoRouteCookie(t *testing.T, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range w.Result().Cookies() {
		if c.Name == "session_token" && c.Value != "" {
			return c
		}
	}
	t.Fatal("missing session cookie")
	return nil
}

func TestSSORoutesDisablePersistedAdmin(t *testing.T) {
	for _, base := range []string{"", "/wiki"} {
		for _, private := range []bool{false, true} {
			for _, emptyHeader := range []bool{false, true} {
				t.Run(fmt.Sprintf("base=%s/private=%v/emptyHeader=%v", base, private, emptyHeader), func(t *testing.T) {
					cfg := ssoRouteFixture(t, base, private)
					signed := ssoRouteRequest(http.MethodGet, base+"/api/check-auth", "", "alice", "admins", nil)
					if signed.Code != http.StatusOK {
						t.Fatalf("SSO login=%d", signed.Code)
					}
					cookie := ssoRouteCookie(t, signed)
					if got := ssoRouteRequest(http.MethodGet, base+"/api/users", "", "alice", "admins", cookie).Code; got != http.StatusOK {
						t.Fatalf("SSO admin=%d", got)
					}
					local := routeSessionCookie(t, cfg, "localadmin", config.RoleAdmin, nil)
					if emptyHeader {
						cfg.SSO.UserHeader = ""
					} else {
						cfg.SSO.Enabled = false
					}
					storePath := filepath.Join(cfg.Wiki.RootDir, "sessions.json")
					if err := auth.InitSessionStore(storePath); err != nil {
						t.Fatal(err)
					}
					denied := ssoRouteRequest(http.MethodGet, base+"/api/users", "", "alice", "admins", cookie)
					if denied.Code != http.StatusForbidden {
						t.Fatalf("disabled SSO admin=%d", denied.Code)
					}
					expired := false
					for _, c := range denied.Result().Cookies() {
						if c.Name == "session_token" && c.MaxAge < 0 && c.Path == basepath.CookiePath() {
							expired = true
						}
					}
					if !expired {
						t.Fatal("SSO cookie was not expired at the deployment path")
					}
					persisted, err := auth.NewSessionStore(storePath).LoadSessions()
					if err != nil {
						t.Fatal(err)
					}
					for _, s := range persisted {
						if s.Source == "sso" {
							t.Fatal("SSO session remains persisted")
						}
					}
					if err := auth.InitSessionStore(storePath); err != nil {
						t.Fatal(err)
					}
					page := ssoRouteRequest(http.MethodGet, base+"/public", "", "", "", cookie)
					if private {
						if page.Code != http.StatusSeeOther || strings.Contains(page.Body.String(), "SSO_ROUTE_MARKER") {
							t.Fatal("private document disclosed after disable")
						}
					} else if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "SSO_ROUTE_MARKER") {
						t.Fatal("public document stopped working")
					}
					if got := ssoRouteRequest(http.MethodGet, base+"/api/users", "", "", "", cookie).Code; got != http.StatusForbidden {
						t.Fatal("SSO admin returned after reload")
					}
					if got := ssoRouteRequest(http.MethodGet, base+"/api/users", "", "", "", local).Code; got != http.StatusOK {
						t.Fatalf("local admin=%d", got)
					}
					if got := ssoRouteRequest(http.MethodGet, base+"/public", "", "", "", local).Code; got != http.StatusOK {
						t.Fatalf("local page=%d", got)
					}
				})
			}
		}
	}
}

func TestSSORoutesLocalPasswordFallback(t *testing.T) {
	hash, err := crypto.HashPassword("local-secret", 4)
	if err != nil {
		t.Fatal(err)
	}
	for _, base := range []string{"", "/wiki"} {
		for _, private := range []bool{false, true} {
			for _, collision := range []bool{false, true} {
				t.Run(fmt.Sprintf("base=%s/private=%v/collision=%v", base, private, collision), func(t *testing.T) {
					cfg := ssoRouteFixture(t, base, private)
					cfg.Users[0].Password = hash
					user, groups := "unmapped", "other"
					if collision {
						user, groups = "localadmin", "editors"
					}
					page := ssoRouteRequest(http.MethodGet, base+"/login", "", user, groups, nil)
					if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "password") {
						t.Fatalf("login page=%d", page.Code)
					}
					bad := ssoRouteRequest(http.MethodPost, base+"/api/login", `{"username":"localadmin","password":"wrong"}`, user, groups, nil)
					if bad.Code != http.StatusUnauthorized {
						t.Fatalf("wrong password=%d", bad.Code)
					}
					for _, c := range bad.Result().Cookies() {
						if c.Name == "session_token" && c.Value != "" {
							t.Fatal("invalid password created a session")
						}
					}
					good := ssoRouteRequest(http.MethodPost, base+"/api/login", `{"username":"localadmin","password":"local-secret"}`, user, groups, nil)
					if good.Code != http.StatusOK {
						t.Fatalf("local login=%d", good.Code)
					}
					cookie := ssoRouteCookie(t, good)
					if cookie.Path != basepath.CookiePath() {
						t.Fatal("wrong local cookie path")
					}
					r := httptest.NewRequest(http.MethodGet, "/", nil)
					r.AddCookie(cookie)
					s := auth.GetSession(r)
					if s == nil || s.Source != "" || s.Role != config.RoleAdmin || !slices.Equal(s.Groups, []string{"local-group"}) {
						t.Fatalf("local identity=%+v", s)
					}
					for _, path := range []string{"/api/users", "/public"} {
						if got := ssoRouteRequest(http.MethodGet, base+path, "", user, groups, cookie).Code; got != http.StatusOK {
							t.Errorf("local %s=%d", path, got)
						}
					}
					for _, path := range []string{"/api/users", "/login-extra", "/login/extra", "/api/login-extra", "/api/login/"} {
						if got := ssoRouteRequest(http.MethodGet, base+path, "", user, groups, nil).Code; got != http.StatusForbidden {
							t.Errorf("SSO exception leaked to %s=%d", path, got)
						}
					}
				})
			}
		}
	}
}
