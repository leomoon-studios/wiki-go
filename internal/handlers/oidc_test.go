package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"wiki-go/internal/auth"
	"wiki-go/internal/config"
	"wiki-go/internal/oidc"
	"wiki-go/internal/oidc/oidctest"
)

const (
	testClientID     = "wikigo"
	testClientSecret = "s3cret"
)

// oidcFixture points the package-level config at a fake provider.
func oidcFixture(t *testing.T, mutate func(*config.Config)) (*oidctest.Provider, *config.Config) {
	t.Helper()
	p := oidctest.New(testClientID, testClientSecret)
	t.Cleanup(p.Close)

	previous := cfg
	c := &config.Config{}
	c.Server.PublicURL = "https://wiki.test"
	c.Users = []config.User{{Username: "localadmin", Role: config.RoleAdmin}}
	c.OIDC = config.OIDCConfig{
		Enabled:       true,
		Issuer:        p.Issuer(),
		ClientID:      testClientID,
		ClientSecret:  testClientSecret,
		UsernameClaim: "preferred_username",
		GroupsClaim:   "groups",
		GroupRoles:    map[string]string{"wiki-admins": "admin", "wiki-editors": "editor"},
		DefaultRole:   "viewer",
	}
	if mutate != nil {
		mutate(c)
	}
	cfg = c
	oidcMu.Lock()
	oidcClients = map[string]*oidc.Client{}
	oidcFlows = map[string]oidcFlow{}
	oidcAdmissions = map[string]oidcAdmission{}
	oidcFlowSequence = 0
	oidcMu.Unlock()
	t.Cleanup(func() { cfg = previous })
	return p, c
}

type ssoResult struct {
	status   int
	location string
	cookies  map[string]*http.Cookie
}

func (s ssoResult) session(t *testing.T) *auth.Session {
	t.Helper()
	c := s.cookies["session_token"]
	if c == nil || c.Value == "" {
		return nil
	}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.AddCookie(c)
	return auth.GetSession(r)
}

func serve(h http.HandlerFunc, target string, cookies ...*http.Cookie) ssoResult {
	r := httptest.NewRequest(http.MethodGet, target, nil)
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h(w, r)
	res := ssoResult{status: w.Code, location: w.Header().Get("Location"), cookies: map[string]*http.Cookie{}}
	for _, c := range w.Result().Cookies() {
		res.cookies[c.Name] = c
	}
	return res
}

// runSSO performs login + provider round trip + callback.
func runSSO(t *testing.T, p *oidctest.Provider, redirect string) (login, callback ssoResult) {
	t.Helper()
	target := "/api/oidc/login"
	if redirect != "" {
		target += "?redirect=" + url.QueryEscape(redirect)
	}
	login = serve(OIDCLoginHandler, target)
	if login.status != http.StatusFound {
		t.Fatalf("login status = %d, location %q", login.status, login.location)
	}
	code, state := p.Authorize(login.location)
	callback = serve(OIDCCallbackHandler, "/api/oidc/callback?code="+code+"&state="+state, login.cookies[oidcStateCookie])
	return login, callback
}

func assertDenied(t *testing.T, r ssoResult) {
	t.Helper()
	if r.status != http.StatusSeeOther || r.location != "/login?sso_error=1" {
		t.Fatalf("expected redirect to login error, got %d %q", r.status, r.location)
	}
	if c := r.cookies["session_token"]; c != nil && c.Value != "" {
		t.Fatal("a session was created for a denied login")
	}
}

func TestOIDCLoginRedirectsWithPKCEAndStateCookie(t *testing.T) {
	p, _ := oidcFixture(t, nil)
	login := serve(OIDCLoginHandler, "/api/oidc/login")
	u, _ := url.Parse(login.location)
	q := u.Query()
	if u.Host != mustHost(p.URL) || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" ||
		q.Get("nonce") == "" || q.Get("state") == "" || q.Get("redirect_uri") != "https://wiki.test/api/oidc/callback" ||
		q.Get("client_id") != testClientID || q.Get("response_type") != "code" {
		t.Fatalf("bad authorization request: %s", login.location)
	}
	c := login.cookies[oidcStateCookie]
	if c == nil || c.Value != q.Get("state") || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode {
		t.Fatalf("bad state cookie: %+v", c)
	}
}

func mustHost(raw string) string { u, _ := url.Parse(raw); return u.Host }

func TestOIDCAdminViaGroupsFromUserinfo(t *testing.T) {
	p, _ := oidcFixture(t, nil)
	p.UserInfo = map[string]any{"preferred_username": "alice", "groups": []any{"wiki-admins", "other"}}
	_, cb := runSSO(t, p, "/docs/page?x=1")
	if cb.status != http.StatusSeeOther || cb.location != "/docs/page?x=1" {
		t.Fatalf("callback = %d %q", cb.status, cb.location)
	}
	s := cb.session(t)
	if s == nil || s.Username != "alice" || s.Role != config.RoleAdmin || len(s.Groups) != 2 || s.Source != "oidc" {
		t.Fatalf("session = %+v", s)
	}
}

func TestOIDCClaimsInIDTokenWorkWithoutUserinfo(t *testing.T) {
	p, _ := oidcFixture(t, nil)
	p.IDClaims["preferred_username"] = "bob"
	p.IDClaims["groups"] = []string{"wiki-editors"}
	_, cb := runSSO(t, p, "")
	if s := cb.session(t); s == nil || s.Username != "bob" || s.Role != config.RoleEditor {
		t.Fatalf("session = %+v", s)
	}
}

func TestOIDCDefaultRoleAndDenial(t *testing.T) {
	p, _ := oidcFixture(t, nil)
	p.UserInfo = map[string]any{"preferred_username": "carol", "groups": []any{"nobody"}}
	_, cb := runSSO(t, p, "")
	if s := cb.session(t); s == nil || s.Role != config.RoleViewer {
		t.Fatalf("default role not applied: %+v", s)
	}

	p, _ = oidcFixture(t, func(c *config.Config) { c.OIDC.DefaultRole = "" })
	p.UserInfo = map[string]any{"preferred_username": "carol", "groups": []any{"nobody"}}
	_, cb = runSSO(t, p, "")
	assertDenied(t, cb)
}

func TestOIDCInvalidRoleMappingNeverGrantsAnything(t *testing.T) {
	p, _ := oidcFixture(t, func(c *config.Config) {
		c.OIDC.GroupRoles = map[string]string{"wiki-admins": "root"}
		c.OIDC.DefaultRole = ""
	})
	p.UserInfo = map[string]any{"preferred_username": "mallory", "groups": []any{"wiki-admins"}}
	_, cb := runSSO(t, p, "")
	assertDenied(t, cb)
}

func TestOIDCStateProtections(t *testing.T) {
	p, _ := oidcFixture(t, nil)
	p.UserInfo = map[string]any{"preferred_username": "alice"}

	login := serve(OIDCLoginHandler, "/api/oidc/login")
	code, state := p.Authorize(login.location)
	cb := "/api/oidc/callback?code=" + code + "&state=" + state

	// Missing cookie (login CSRF: attacker's link opened in the victim's browser).
	assertDenied(t, serve(OIDCCallbackHandler, cb))
	// Cookie from another flow.
	other := serve(OIDCLoginHandler, "/api/oidc/login")
	assertDenied(t, serve(OIDCCallbackHandler, cb, other.cookies[oidcStateCookie]))

	// A failed attempt must not have consumed the flow; the legitimate one works once...
	ok := serve(OIDCCallbackHandler, cb, login.cookies[oidcStateCookie])
	if ok.session(t) == nil {
		t.Fatalf("legitimate callback failed: %d %q", ok.status, ok.location)
	}
	// ...and a replay of the same callback fails.
	assertDenied(t, serve(OIDCCallbackHandler, cb, login.cookies[oidcStateCookie]))
}

func TestOIDCProviderErrorAndMissingCode(t *testing.T) {
	p, _ := oidcFixture(t, nil)
	login := serve(OIDCLoginHandler, "/api/oidc/login")
	_, state := p.Authorize(login.location)
	assertDenied(t, serve(OIDCCallbackHandler, "/api/oidc/callback?error=access_denied&state="+state, login.cookies[oidcStateCookie]))

	login = serve(OIDCLoginHandler, "/api/oidc/login")
	_, state = p.Authorize(login.location)
	assertDenied(t, serve(OIDCCallbackHandler, "/api/oidc/callback?state="+state, login.cookies[oidcStateCookie]))
}

func TestOIDCRejectsBadIDToken(t *testing.T) {
	p, _ := oidcFixture(t, nil)
	p.UserInfo = map[string]any{"preferred_username": "alice"}
	p.NonceOverride = "attacker-nonce"
	_, cb := runSSO(t, p, "")
	assertDenied(t, cb)
}

func TestOIDCLocalUserCollision(t *testing.T) {
	p, _ := oidcFixture(t, nil)
	p.UserInfo = map[string]any{"preferred_username": "localadmin", "groups": []any{"wiki-admins"}}
	_, cb := runSSO(t, p, "")
	assertDenied(t, cb)

	p, _ = oidcFixture(t, func(c *config.Config) { c.OIDC.LinkLocalUsers = true })
	p.UserInfo = map[string]any{"preferred_username": "localadmin"}
	_, cb = runSSO(t, p, "")
	if cb.session(t) == nil {
		t.Fatal("link_local_users should allow the login")
	}
}

func TestOIDCRedirectIsSameSiteOnly(t *testing.T) {
	for _, bad := range []string{"https://evil.example/", "//evil.example", "/\\evil.example", "javascript:alert(1)", "evil", "/a\nb"} {
		p, _ := oidcFixture(t, nil)
		p.UserInfo = map[string]any{"preferred_username": "alice"}
		_, cb := runSSO(t, p, bad)
		if cb.location != "/" {
			t.Errorf("redirect %q -> %q, want /", bad, cb.location)
		}
	}
}

func TestOIDCDisabledOrIncompleteIs404(t *testing.T) {
	oidcFixture(t, func(c *config.Config) { c.OIDC.Enabled = false })
	if r := serve(OIDCLoginHandler, "/api/oidc/login"); r.status != http.StatusNotFound {
		t.Fatalf("disabled login = %d", r.status)
	}
	if r := serve(OIDCCallbackHandler, "/api/oidc/callback?code=x&state=y"); r.status != http.StatusNotFound {
		t.Fatalf("disabled callback = %d", r.status)
	}
	oidcFixture(t, func(c *config.Config) { c.OIDC.ClientSecret = "" })
	t.Setenv("WIKIGO_OIDC_CLIENT_SECRET", "")
	if OIDCEnabled(cfg) {
		t.Fatal("OIDC must not be enabled without a client secret")
	}
}

func TestOIDCSecretFromEnvironment(t *testing.T) {
	p, _ := oidcFixture(t, func(c *config.Config) { c.OIDC.ClientSecret = "" })
	t.Setenv("WIKIGO_OIDC_CLIENT_SECRET", testClientSecret)
	p.UserInfo = map[string]any{"preferred_username": "dave"}
	_, cb := runSSO(t, p, "")
	if cb.session(t) == nil {
		t.Fatalf("env secret not used: %d %q", cb.status, cb.location)
	}
}

// logoutAfterLogin signs in through the provider, then calls /api/logout.
func logoutAfterLogin(t *testing.T, p *oidctest.Provider) (sessionHint string, body map[string]any) {
	t.Helper()
	p.UserInfo = map[string]any{"preferred_username": "alice"}
	_, cb := runSSO(t, p, "")
	s := cb.session(t)
	if s == nil {
		t.Fatal("login failed")
	}
	r := httptest.NewRequest(http.MethodPost, "/api/logout", nil)
	r.AddCookie(cb.cookies["session_token"])
	out := httptest.NewRecorder()
	LogoutHandler(out, r)
	if auth.GetSession(r) != nil {
		t.Fatal("wiki session survived logout")
	}
	_ = json.Unmarshal(out.Body.Bytes(), &body)
	return s.LogoutHint, body
}

func TestOIDCLogoutDisabledByDefault(t *testing.T) {
	p, _ := oidcFixture(t, nil)
	p.EndSession = true
	hint, body := logoutAfterLogin(t, p)
	if body["redirect"] != nil || hint != "" {
		t.Fatalf("logout must be opt-in; hint=%q body=%v", hint, body)
	}
}

func TestOIDCLogoutUsesEndSessionEndpoint(t *testing.T) {
	p, _ := oidcFixture(t, func(c *config.Config) { c.OIDC.Logout = true })
	p.EndSession = true
	hint, body := logoutAfterLogin(t, p)
	if hint == "" {
		t.Fatal("ID token was not kept as logout hint")
	}
	u, err := url.Parse(body["redirect"].(string))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if u.Host != mustHost(p.URL) || u.Path != "/logout" || q.Get("id_token_hint") != hint ||
		q.Get("post_logout_redirect_uri") != "https://wiki.test/login" || q.Get("client_id") != testClientID {
		t.Fatalf("bad end-session URL: %s", body["redirect"])
	}
}

func TestOIDCLogoutURLOverrideForProvidersWithoutEndSession(t *testing.T) {
	custom := "https://auth.example.com/logout?rd=https://wiki.test/login"
	p, _ := oidcFixture(t, func(c *config.Config) { c.OIDC.Logout = true; c.OIDC.LogoutURL = custom })
	hint, body := logoutAfterLogin(t, p)
	if body["redirect"] != custom {
		t.Fatalf("redirect = %v", body["redirect"])
	}
	if hint != "" {
		t.Fatal("ID token must not be stored when logout_url is used")
	}
}

func TestOIDCLogoutWithoutAnyEndpointStillLogsOutLocally(t *testing.T) {
	p, _ := oidcFixture(t, func(c *config.Config) { c.OIDC.Logout = true })
	_, body := logoutAfterLogin(t, p)
	if body["success"] != true || body["redirect"] != nil {
		t.Fatalf("body = %v", body)
	}
}
