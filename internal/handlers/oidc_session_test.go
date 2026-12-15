package handlers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
	"wiki-go/internal/auth"
	"wiki-go/internal/config"
)

func TestOIDCInactiveSessions(t *testing.T) {
	for _, mode := range []string{"disabled", "issuer", "client", "secret", "environment"} {
		for _, fail := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/fail=%v", mode, fail), func(t *testing.T) {
				_, c := oidcFixture(t, nil)
				path := filepath.Join(t.TempDir(), "sessions.json")
				if err := auth.InitSessionStore(path); err != nil {
					t.Fatal(err)
				}
				var cookies []*http.Cookie
				for _, opts := range []auth.SessionOptions{{Username: "same", Role: "admin", Source: "oidc"}, {Username: "other", Role: "admin", Source: "oidc"}, {Username: "same", Role: "admin"}, {Username: "same", Role: "admin", Source: "sso"}} {
					w := httptest.NewRecorder()
					if err := auth.CreateSessionWithOptions(w, opts, c); err != nil {
						t.Fatal(err)
					}
					cookies = append(cookies, sessionCookie(w.Result().Cookies()))
				}
				if err := auth.InitSessionStore(path); err != nil {
					t.Fatal(err)
				}
				switch mode {
				case "disabled":
					c.OIDC.Enabled = false
				case "issuer":
					c.OIDC.Issuer = ""
				case "client":
					c.OIDC.ClientID = ""
				case "secret":
					c.OIDC.ClientSecret = ""
					t.Setenv("WIKIGO_OIDC_CLIENT_SECRET", "")
				case "environment":
					c.OIDC.ClientSecret = ""
					t.Setenv("WIKIGO_OIDC_CLIENT_SECRET", "temporary")
					t.Setenv("WIKIGO_OIDC_CLIENT_SECRET", "")
				}
				oidcMu.Lock()
				oidcFlows["pending"] = oidcFlow{expires: time.Now().Add(time.Minute)}
				oidcMu.Unlock()
				if fail {
					if err := os.Mkdir(path+".tmp", 0700); err != nil {
						t.Fatal(err)
					}
				}
				for i, cookie := range cookies {
					r := httptest.NewRequest(http.MethodGet, "/api/check-auth", nil)
					r.AddCookie(cookie)
					r.AddCookie(&http.Cookie{Name: "theme", Value: "dark"})
					w := httptest.NewRecorder()
					called := false
					OIDCSessionMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						called = true
						s := auth.GetSession(r)
						if (s != nil) != (i >= 2) {
							t.Fatalf("unexpected authority for source index %d", i)
						}
						if _, err := r.Cookie("theme"); err != nil {
							t.Fatal("lost unrelated cookie")
						}
					})).ServeHTTP(w, r)
					if fail && i < 2 {
						if called || w.Code != 503 {
							t.Fatal("persistence error did not fail closed")
						}
					} else if !called {
						t.Fatal("unrelated/public access blocked")
					}
					if i == 0 {
						for _, name := range []string{"session_token", "session_user"} {
							found := false
							for _, v := range w.Result().Cookies() {
								if v.Name == name && v.MaxAge < 0 {
									found = true
								}
							}
							if !found {
								t.Fatalf("did not expire %s", name)
							}
						}
					}
				}
				oidcMu.Lock()
				n := len(oidcFlows)
				oidcMu.Unlock()
				if n != 0 {
					t.Fatal("pending flow survived disable")
				}
				if !fail {
					if err := auth.InitSessionStore(path); err != nil {
						t.Fatal(err)
					}
					for _, cookie := range cookies[:2] {
						r := httptest.NewRequest("GET", "/", nil)
						r.AddCookie(cookie)
						if auth.GetSession(r) != nil {
							t.Fatal("session resurrected after reload")
						}
					}
				}
			})
		}
	}
}

func TestOIDCInactiveInitialization(t *testing.T) {
	_, c := oidcFixture(t, nil)
	path := filepath.Join(t.TempDir(), "sessions.json")
	if err := auth.InitSessionStore(path); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	if err := auth.CreateSessionWithOptions(w, auth.SessionOptions{Username: "a", Role: config.RoleAdmin, Source: oidcSource}, c); err != nil {
		t.Fatal(err)
	}
	cookie := sessionCookie(w.Result().Cookies())
	if err := auth.InitSessionStore(path); err != nil {
		t.Fatal(err)
	}
	c.OIDC.Enabled = false
	c.Wiki.RootDir = t.TempDir()
	InitHandlers(c)
	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(cookie)
	if auth.GetSession(r) != nil {
		t.Fatal("initialization kept inactive source")
	}
}
