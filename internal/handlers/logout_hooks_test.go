package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"wiki-go/internal/auth"
	"wiki-go/internal/config"
)

func logoutWith(t *testing.T, opts auth.SessionOptions) map[string]any {
	t.Helper()
	previous := cfg
	cfg = &config.Config{}
	t.Cleanup(func() { cfg = previous })

	w := httptest.NewRecorder()
	if err := auth.CreateSessionWithOptions(w, opts, cfg); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/api/logout", nil)
	for _, c := range w.Result().Cookies() {
		r.AddCookie(c)
	}
	out := httptest.NewRecorder()
	LogoutHandler(out, r)
	var body map[string]any
	if err := json.Unmarshal(out.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if auth.GetSession(r) != nil {
		t.Fatal("local session survived logout")
	}
	return body
}

func TestLogoutRedirectComesFromRegisteredSource(t *testing.T) {
	RegisterLogoutRedirect("test-source", func(r *http.Request, s *auth.Session) string {
		return "https://idp.example/logout?hint=" + s.LogoutHint
	})
	t.Cleanup(func() { delete(logoutRedirects, "test-source") })

	body := logoutWith(t, auth.SessionOptions{Username: "a", Role: "viewer", Source: "test-source", LogoutHint: "h1"})
	if body["redirect"] != "https://idp.example/logout?hint=h1" {
		t.Fatalf("redirect = %v", body["redirect"])
	}

	if body := logoutWith(t, auth.SessionOptions{Username: "a", Role: "viewer"}); body["redirect"] != nil {
		t.Fatalf("local session must not redirect: %v", body["redirect"])
	}
	if body := logoutWith(t, auth.SessionOptions{Username: "a", Role: "viewer", Source: "unregistered"}); body["redirect"] != nil {
		t.Fatalf("unregistered source must not redirect: %v", body["redirect"])
	}
}

func TestLogoutRedirectOnlyAllowsAbsoluteHTTPURLs(t *testing.T) {
	for _, bad := range []string{"javascript:alert(1)", "//evil.example", "/relative", "ftp://x/y", "https:///nohost", ""} {
		RegisterLogoutRedirect("bad", func(*http.Request, *auth.Session) string { return bad })
		if got := logoutRedirectFor(nil, &auth.Session{Source: "bad"}); got != "" {
			t.Errorf("redirect %q was allowed as %q", bad, got)
		}
	}
	delete(logoutRedirects, "bad")
}
