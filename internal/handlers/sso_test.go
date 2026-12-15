package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"wiki-go/internal/auth"
	"wiki-go/internal/config"
)

const proxyAddr = "172.18.0.5:41234"

func ssoFixture(t *testing.T, mutate func(*config.Config)) {
	t.Helper()
	previous := cfg
	c := &config.Config{}
	c.Server.TrustedProxies = []string{"172.18.0.0/16"}
	c.Users = []config.User{{Username: "localadmin", Role: config.RoleAdmin}}
	c.SSO = config.SSOConfig{
		Enabled:      true,
		UserHeader:   "Remote-User",
		GroupsHeader: "Remote-Groups",
		GroupRoles:   map[string]string{"wiki-admins": "admin", "wiki-editors": "editor"},
		DefaultRole:  "viewer",
		LogoutURL:    "https://auth.example.com/logout?rd=https://wiki.example.com/",
	}
	if mutate != nil {
		mutate(c)
	}
	cfg = c
	t.Cleanup(func() { cfg = previous })
}

type ssoOutcome struct {
	status  int
	session *auth.Session // what the wrapped handler saw
	cookies []*http.Cookie
}

func throughSSO(remote string, headers map[string]string, cookies ...*http.Cookie) ssoOutcome {
	var seen *auth.Session
	h := SSOMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = auth.GetSession(r)
		w.WriteHeader(http.StatusOK)
	}))
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = remote
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return ssoOutcome{status: w.Code, session: seen, cookies: w.Result().Cookies()}
}

func sessionCookie(cs []*http.Cookie) *http.Cookie {
	for _, c := range cs {
		if c.Name == "session_token" && c.Value != "" {
			return c
		}
	}
	return nil
}

func TestSSOSignsInFromTrustedProxyHeaders(t *testing.T) {
	ssoFixture(t, nil)
	out := throughSSO(proxyAddr, map[string]string{"Remote-User": "alice", "Remote-Groups": "wiki-admins, other"})
	s := out.session
	if out.status != http.StatusOK || s == nil || s.Username != "alice" || s.Role != config.RoleAdmin || s.Source != "sso" || len(s.Groups) != 2 {
		t.Fatalf("outcome = %+v session = %+v", out, s)
	}
	if sessionCookie(out.cookies) == nil {
		t.Fatal("no session cookie set for the browser")
	}
}

func TestSSOIgnoresHeadersFromUntrustedPeers(t *testing.T) {
	ssoFixture(t, nil)
	hdr := map[string]string{"Remote-User": "root", "Remote-Groups": "wiki-admins"}
	for _, remote := range []string{"203.0.113.9:5555", "192.168.1.10:80", "not-an-address"} {
		out := throughSSO(remote, hdr)
		if out.session != nil || sessionCookie(out.cookies) != nil {
			t.Fatalf("spoofed header from %s created a session: %+v", remote, out.session)
		}
	}
}

func TestSSOInactiveCases(t *testing.T) {
	hdr := map[string]string{"Remote-User": "alice"}
	ssoFixture(t, func(c *config.Config) { c.SSO.Enabled = false })
	if out := throughSSO(proxyAddr, hdr); out.session != nil {
		t.Fatal("disabled SSO signed a user in")
	}
	ssoFixture(t, func(c *config.Config) { c.Server.TrustedProxies = nil })
	if out := throughSSO(proxyAddr, hdr); out.session != nil {
		t.Fatal("SSO without trusted proxies signed a user in")
	}
	ssoFixture(t, nil)
	if out := throughSSO(proxyAddr, nil); out.session != nil || out.status != http.StatusOK {
		t.Fatal("request without identity header must pass through anonymously")
	}
}

func TestSSOInvalidHeaderValuesAreIgnored(t *testing.T) {
	ssoFixture(t, nil)
	long := make([]byte, 300)
	for i := range long {
		long[i] = 'a'
	}
	for _, bad := range []string{"   ", string(long), "bo\x01b"} {
		if out := throughSSO(proxyAddr, map[string]string{"Remote-User": bad}); out.session != nil {
			t.Fatalf("header %q created a session", bad)
		}
	}
}

func TestSSORolesDefaultAndDenial(t *testing.T) {
	ssoFixture(t, nil)
	if s := throughSSO(proxyAddr, map[string]string{"Remote-User": "bob", "Remote-Groups": "dev"}).session; s == nil || s.Role != config.RoleViewer {
		t.Fatalf("default role not applied: %+v", s)
	}
	ssoFixture(t, func(c *config.Config) { c.SSO.DefaultRole = "" })
	out := throughSSO(proxyAddr, map[string]string{"Remote-User": "bob", "Remote-Groups": "dev"})
	if out.status != http.StatusForbidden || out.session != nil {
		t.Fatalf("expected 403, got %d", out.status)
	}
}

func TestSSOLocalUserCollision(t *testing.T) {
	ssoFixture(t, nil)
	hdr := map[string]string{"Remote-User": "localadmin", "Remote-Groups": "wiki-admins"}
	if out := throughSSO(proxyAddr, hdr); out.status != http.StatusForbidden {
		t.Fatalf("status = %d", out.status)
	}
	ssoFixture(t, func(c *config.Config) { c.SSO.LinkLocalUsers = true })
	if out := throughSSO(proxyAddr, hdr); out.session == nil {
		t.Fatal("link_local_users should allow the login")
	}
}

func TestSSOKeepsLocalSessions(t *testing.T) {
	ssoFixture(t, nil)
	w := httptest.NewRecorder()
	if err := auth.CreateSession(w, "localadmin", config.RoleAdmin, nil, false, cfg); err != nil {
		t.Fatal(err)
	}
	local := sessionCookie(w.Result().Cookies())
	out := throughSSO(proxyAddr, map[string]string{"Remote-User": "alice", "Remote-Groups": "dev"}, local)
	if out.session == nil || out.session.Username != "localadmin" || sessionCookie(out.cookies) != nil {
		t.Fatalf("a local session was replaced: %+v", out.session)
	}
}

func TestSSOSessionReuseAndRefresh(t *testing.T) {
	ssoFixture(t, nil)
	hdr := map[string]string{"Remote-User": "alice", "Remote-Groups": "wiki-editors"}
	first := throughSSO(proxyAddr, hdr)
	cookie := sessionCookie(first.cookies)

	// Same identity: session reused, no new cookie.
	again := throughSSO(proxyAddr, hdr, cookie)
	if again.session == nil || again.session.Username != "alice" || sessionCookie(again.cookies) != nil {
		t.Fatalf("session not reused: %+v, cookies %v", again.session, again.cookies)
	}
	// Groups changed at the provider: role refreshed immediately.
	promoted := throughSSO(proxyAddr, map[string]string{"Remote-User": "alice", "Remote-Groups": "wiki-admins"}, cookie)
	if promoted.session == nil || promoted.session.Role != config.RoleAdmin || sessionCookie(promoted.cookies) == nil {
		t.Fatalf("role not refreshed: %+v", promoted.session)
	}
	// Another user on the same browser: new identity.
	other := throughSSO(proxyAddr, map[string]string{"Remote-User": "carol", "Remote-Groups": "dev"}, cookie)
	if other.session == nil || other.session.Username != "carol" {
		t.Fatalf("identity not switched: %+v", other.session)
	}
}

func TestSSOLogoutRedirect(t *testing.T) {
	ssoFixture(t, nil)
	out := throughSSO(proxyAddr, map[string]string{"Remote-User": "alice"})
	r := httptest.NewRequest(http.MethodPost, "/api/logout", nil)
	r.AddCookie(sessionCookie(out.cookies))
	w := httptest.NewRecorder()
	LogoutHandler(w, r)
	var body map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if body["redirect"] != cfg.SSO.LogoutURL {
		t.Fatalf("body = %v", body)
	}
}
