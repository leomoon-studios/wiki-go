package auth

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"wiki-go/internal/config"
)

func TestRevokeUserSessionsRemovesAllMatchingSessionsAndPersists(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "sessions.json")
	if err := InitSessionStore(storePath); err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{}
	cfg.Server.AllowInsecureCookies = true
	aliceOne := createTestSession(t, cfg, "alice")
	aliceTwo := createTestSession(t, cfg, "alice")
	bob := createTestSession(t, cfg, "bob")

	revoked, err := RevokeUserSessions("alice")
	if err != nil {
		t.Fatal(err)
	}
	if revoked != 2 {
		t.Fatalf("revoked = %d, want 2", revoked)
	}
	if sessionForCookie(aliceOne) != nil || sessionForCookie(aliceTwo) != nil {
		t.Fatal("an alice session remained active")
	}
	if session := sessionForCookie(bob); session == nil || session.Username != "bob" {
		t.Fatal("unrelated bob session was revoked")
	}

	persisted, err := NewSessionStore(storePath).LoadSessions()
	if err != nil {
		t.Fatal(err)
	}
	if len(persisted) != 1 {
		t.Fatalf("persisted session count = %d, want 1", len(persisted))
	}
	for _, session := range persisted {
		if session.Username != "bob" {
			t.Fatalf("persisted unexpected session for %q", session.Username)
		}
	}
}

func createTestSession(t *testing.T, cfg *config.Config, username string) *http.Cookie {
	t.Helper()
	recorder := httptest.NewRecorder()
	if err := CreateSession(recorder, username, config.RoleEditor, nil, false, cfg); err != nil {
		t.Fatal(err)
	}
	for _, cookie := range recorder.Result().Cookies() {
		if cookie.Name == "session_token" {
			return cookie
		}
	}
	t.Fatal("session token cookie was not created")
	return nil
}

func sessionForCookie(cookie *http.Cookie) *Session {
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.AddCookie(cookie)
	return GetSession(request)
}

func TestCheckAccessCanonicalizesBeforeRuleMatching(t *testing.T) {
	cfg := &config.Config{}
	cfg.Wiki.RootDir = t.TempDir()
	cfg.Wiki.DocumentsDir = "documents"
	for _, directory := range []string{"public", "internal", "finance/report"} {
		if err := os.MkdirAll(filepath.Join(cfg.Wiki.RootDir, cfg.Wiki.DocumentsDir, filepath.FromSlash(directory)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cfg.AccessRules = []config.AccessRule{{
		Pattern: "/finance/**",
		Access:  "restricted",
		Groups:  []string{"finance"},
	}}

	tests := []struct {
		name    string
		path    string
		private bool
		want    bool
	}{
		{name: "normal public path", path: "/public", want: true},
		{name: "normal private path", path: "/internal", private: true, want: false},
		{name: "restricted path", path: "/finance/report", want: false},
		{name: "double encoded traversal", path: "/x/%252e%252e/finance", want: false},
		{name: "in-wiki traversal", path: "/x/../finance", want: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg.Wiki.Private = test.private
			request := httptest.NewRequest(http.MethodGet, test.path, nil)
			_, got := CheckAccess(request, cfg)
			if got != test.want {
				t.Fatalf("CheckAccess(%q) = %t, want %t", test.path, got, test.want)
			}
		})
	}
}

func TestRevokeSourceSessions(t *testing.T) {
	for _, failWrite := range []bool{false, true} {
		t.Run(fmt.Sprint("failWrite=", failWrite), func(t *testing.T) {
			storePath := filepath.Join(t.TempDir(), "sessions.json")
			if err := InitSessionStore(storePath); err != nil {
				t.Fatal(err)
			}
			cfg := &config.Config{}
			var cookies []*http.Cookie
			for _, opts := range []SessionOptions{
				{Username: "alice", Role: config.RoleAdmin, Source: "sso"},
				{Username: "bob", Role: config.RoleEditor, Source: "sso"},
				{Username: "alice", Role: config.RoleAdmin},
				{Username: "bob", Role: config.RoleViewer, Source: "oidc"},
			} {
				w := httptest.NewRecorder()
				if err := CreateSessionWithOptions(w, opts, cfg); err != nil {
					t.Fatal(err)
				}
				for _, c := range w.Result().Cookies() {
					if c.Name == "session_token" {
						cookies = append(cookies, c)
					}
				}
			}
			if err := InitSessionStore(storePath); err != nil {
				t.Fatal(err)
			}
			if failWrite {
				if err := os.Mkdir(storePath+".tmp", 0700); err != nil {
					t.Fatal(err)
				}
			}
			n, err := RevokeSourceSessions("sso")
			if failWrite {
				if err == nil || n != 0 {
					t.Fatal("failed persistence must report failure")
				}
			} else if err != nil || n != 2 {
				t.Fatalf("revoked=%d err=%v", n, err)
			}
			for i, c := range cookies {
				wantPresent := failWrite || i >= 2
				if (sessionForCookie(c) != nil) != wantPresent {
					t.Fatalf("unexpected in-memory session %d", i)
				}
			}
			persisted, err := NewSessionStore(storePath).LoadSessions()
			if err != nil {
				t.Fatal(err)
			}
			want := 2
			if failWrite {
				want = 4
			}
			if len(persisted) != want {
				t.Fatalf("persisted sessions=%d want=%d", len(persisted), want)
			}
			if err := InitSessionStore(storePath); err != nil {
				t.Fatal(err)
			}
			for i, c := range cookies {
				if (sessionForCookie(c) != nil) != (failWrite || i >= 2) {
					t.Fatalf("unexpected reloaded session %d", i)
				}
			}
		})
	}
}
