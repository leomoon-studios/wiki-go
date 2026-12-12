package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"wiki-go/internal/config"
)

func TestCreateSessionWithOptionsRecordsSourceAndHint(t *testing.T) {
	cfg := &config.Config{}
	w := httptest.NewRecorder()
	err := CreateSessionWithOptions(w, SessionOptions{
		Username: "alice", Role: config.RoleEditor, Groups: []string{"g"},
		Source: "oidc", LogoutHint: "hint-123",
	}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	for _, c := range w.Result().Cookies() {
		r.AddCookie(c)
	}
	s := GetSession(r)
	if s == nil || s.Username != "alice" || s.Source != "oidc" || s.LogoutHint != "hint-123" || s.Role != config.RoleEditor {
		t.Fatalf("session = %+v", s)
	}
}

func TestCreateSessionLeavesSourceEmpty(t *testing.T) {
	w := httptest.NewRecorder()
	if err := CreateSession(w, "bob", config.RoleViewer, nil, false, &config.Config{}); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	for _, c := range w.Result().Cookies() {
		r.AddCookie(c)
	}
	if s := GetSession(r); s == nil || s.Source != "" || s.LogoutHint != "" {
		t.Fatalf("local session must have no source: %+v", s)
	}
}
