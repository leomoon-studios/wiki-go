package config

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A registered feature can add defaults and a rendered section without
// touching the core template, and the file stays stable across reloads.
func TestConfigHooksAddDefaultsAndSection(t *testing.T) {
	savedDefaults, savedRender := defaultHooks, renderHooks
	t.Cleanup(func() { defaultHooks, renderHooks = savedDefaults, savedRender })
	defaultHooks = append(defaultHooks, func(c *Config) { c.Server.Port = 4242 })
	renderHooks = append(renderHooks, func(c *Config) string { return "feature:\n    enabled: true\n" })

	path := filepath.Join(t.TempDir(), "config.yaml")
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.Port != 4242 {
		t.Fatalf("default hook not applied: port = %d", cfg.Server.Port)
	}
	first, _ := os.ReadFile(path)
	if !strings.HasSuffix(string(first), "feature:\n    enabled: true\n") {
		t.Fatalf("section not rendered:\n%s", first)
	}
	if _, err := LoadConfig(path); err != nil {
		t.Fatal(err)
	}
	second, _ := os.ReadFile(path)
	if !bytes.Equal(first, second) {
		t.Fatal("config.yaml changed on reload")
	}
}

func TestYAMLStringQuoting(t *testing.T) {
	if got := yamlString(`a"b: #c`); got != `"a\"b: #c"` {
		t.Fatalf("yamlString = %s", got)
	}
}
