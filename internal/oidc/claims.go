package oidc

import (
	"sort"
	"strings"
	"unicode"
)

const maxUsernameLen = 128

// Username returns the first usable value among the configured claim and the
// usual fallbacks. Control characters and over-long names are rejected.
func Username(claims map[string]any, claim string) (string, bool) {
	for _, name := range []string{claim, "preferred_username", "email", "sub"} {
		if name == "" {
			continue
		}
		s, _ := claims[name].(string)
		s = strings.TrimSpace(s)
		if s == "" || len(s) > maxUsernameLen {
			continue
		}
		clean := true
		for _, r := range s {
			if unicode.IsControl(r) {
				clean = false
				break
			}
		}
		if clean {
			return s, true
		}
	}
	return "", false
}

// Groups reads a group list from a claim that may be an array of strings or a
// single string.
func Groups(claims map[string]any, claim string) []string {
	var out []string
	switch v := claims[claim].(type) {
	case []any:
		for _, g := range v {
			if s, ok := g.(string); ok && s != "" {
				out = append(out, s)
			}
		}
	case string:
		if v != "" {
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}
