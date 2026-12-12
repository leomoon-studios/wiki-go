package config

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSSOConfigDefaultsAndRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SSO.Enabled || cfg.SSO.UserHeader != "Remote-User" || cfg.SSO.GroupsHeader != "Remote-Groups" || cfg.SSO.DefaultRole != RoleViewer {
		t.Fatalf("unexpected defaults: %+v", cfg.SSO)
	}
	first, _ := os.ReadFile(path)
	if _, err := LoadConfig(path); err != nil {
		t.Fatal(err)
	}
	if second, _ := os.ReadFile(path); !bytes.Equal(first, second) {
		t.Fatal("config.yaml changed on reload")
	}

	cfg.SSO = SSOConfig{
		Enabled: true, UserHeader: "X-Auth-User", GroupsHeader: "X-Auth-Groups",
		GroupRoles:  map[string]string{"wiki admins": "admin", "eds": "editor"},
		DefaultRole: "", LinkLocalUsers: true, LogoutURL: "https://auth.example.com/logout?rd=https://wiki.example.com/",
	}
	var buf bytes.Buffer
	if err := SaveConfig(cfg, &buf); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(loaded.SSO, cfg.SSO) {
		t.Fatalf("round trip mismatch:\n got %+v\nwant %+v", loaded.SSO, cfg.SSO)
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(after, buf.Bytes()) {
		t.Fatal("config.yaml rewritten although nothing changed")
	}
}
