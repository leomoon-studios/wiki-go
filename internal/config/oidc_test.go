package config

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestOIDCConfigDefaultsAndStableRewrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")

	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.OIDC.Enabled || cfg.OIDC.UsernameClaim != "preferred_username" || cfg.OIDC.GroupsClaim != "groups" || cfg.OIDC.DefaultRole != RoleViewer {
		t.Fatalf("unexpected OIDC defaults: %+v", cfg.OIDC)
	}
	first, _ := os.ReadFile(path)

	if _, err := LoadConfig(path); err != nil {
		t.Fatal(err)
	}
	second, _ := os.ReadFile(path)
	if !bytes.Equal(first, second) {
		t.Fatalf("config.yaml changed on reload:\n%s\n---\n%s", first, second)
	}
}

func TestOIDCConfigRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg.OIDC = OIDCConfig{
		Enabled:        true,
		Issuer:         "https://auth.example.com",
		ClientID:       "wikigo",
		ClientSecret:   `se"cret: #1`,
		RedirectURL:    "https://wiki.example.com/api/oidc/callback",
		Scopes:         []string{"openid", "email"},
		UsernameClaim:  "email",
		GroupsClaim:    "roles",
		GroupRoles:     map[string]string{"wiki-admins": "admin", "wiki editors": "editor"},
		DefaultRole:    "",
		LinkLocalUsers: true,
		Logout:         true,
		LogoutURL:      "https://auth.example.com/logout?rd=https://wiki.example.com/login",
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
	if !reflect.DeepEqual(loaded.OIDC, cfg.OIDC) {
		t.Fatalf("round trip mismatch:\n got %+v\nwant %+v", loaded.OIDC, cfg.OIDC)
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(after, buf.Bytes()) {
		t.Fatal("config.yaml was rewritten although nothing changed")
	}
}

func TestOIDCSecretPrefersEnvironment(t *testing.T) {
	o := OIDCConfig{ClientSecret: "from-file"}
	if o.Secret() != "from-file" {
		t.Fatal("expected file secret")
	}
	t.Setenv("WIKIGO_OIDC_CLIENT_SECRET", "from-env")
	if o.Secret() != "from-env" {
		t.Fatal("expected environment secret")
	}
}

func TestLegacyConfigGainsOIDCSectionOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	legacy := "server:\n    port: 9090\nusers:\n    - username: bob\n      password: x\n      role: admin\n"
	if err := os.WriteFile(path, []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.Port != 9090 || cfg.OIDC.Enabled || cfg.OIDC.DefaultRole != RoleViewer {
		t.Fatalf("legacy config not preserved: %+v", cfg)
	}
	upgraded, _ := os.ReadFile(path)
	if !bytes.Contains(upgraded, []byte("oidc:")) {
		t.Fatal("oidc section not added")
	}
	if _, err := LoadConfig(path); err != nil {
		t.Fatal(err)
	}
	again, _ := os.ReadFile(path)
	if !bytes.Equal(upgraded, again) {
		t.Fatal("config rewritten twice")
	}
}
