package config

import (
	"fmt"
	"sort"
	"strings"

	"wiki-go/internal/roles"
)

// SSOConfig configures single sign-on through identity headers set by a
// trusted reverse proxy, for example Traefik forward-auth with Authelia.
// The proxy must be listed in server.trusted_proxies.
type SSOConfig struct {
	Enabled bool `yaml:"enabled"`
	// UserHeader carries the authenticated user name (Authelia: Remote-User).
	UserHeader string `yaml:"user_header"`
	// GroupsHeader carries a comma-separated group list (Authelia: Remote-Groups).
	GroupsHeader string `yaml:"groups_header"`
	// GroupRoles maps proxy-supplied groups to a Wiki-Go role (admin, editor, viewer).
	GroupRoles map[string]string `yaml:"group_roles"`
	// DefaultRole applies when no group matches. Empty denies those users.
	DefaultRole string `yaml:"default_role"`
	// LinkLocalUsers lets an SSO identity use the name of an existing local
	// user. Disabled by default so it cannot be confused with a local account.
	LinkLocalUsers bool `yaml:"link_local_users"`
	// LogoutURL is where the browser is sent when a user logs out of the wiki,
	// so the identity provider session ends too (Authelia:
	// https://auth.example.com/logout?rd=https://wiki.example.com/). Without
	// it the proxy keeps authenticating the user and the wiki signs them
	// straight back in.
	LogoutURL string `yaml:"logout_url"`
}

func init() {
	defaultHooks = append(defaultHooks, func(c *Config) {
		c.SSO.UserHeader = "Remote-User"
		c.SSO.GroupsHeader = "Remote-Groups"
		c.SSO.DefaultRole = roles.RoleViewer
	})
	renderHooks = append(renderHooks, renderSSO)
}

func renderSSO(cfg *Config) string {
	o := cfg.SSO
	return fmt.Sprintf(`sso:
    # Single sign-on through identity headers set by a trusted reverse proxy
    # (for example Traefik forward-auth with Authelia). Requires the proxy to be
    # listed in server.trusted_proxies, and the wiki to be reachable only through it.
    enabled: %t
    user_header: %s
    groups_header: %s
    # Map proxy-supplied groups to roles (admin, editor, viewer); the highest match wins.
    group_roles:%s
    # Role for users matching no group. Leave empty to deny them.
    default_role: %s
    # Allow an SSO identity whose name equals a local user's (not recommended).
    link_local_users: %t
    # Where to send the browser on logout so the identity provider session ends too.
    logout_url: %s
`,
		o.Enabled, yamlString(o.UserHeader), yamlString(o.GroupsHeader), ssoGroupRoles(o.GroupRoles),
		yamlString(o.DefaultRole), o.LinkLocalUsers, yamlString(o.LogoutURL))
}

// ssoGroupRoles renders the group-to-role map deterministically so an
// unchanged configuration never triggers a rewrite of config.yaml.
func ssoGroupRoles(m map[string]string) string {
	if len(m) == 0 {
		return " {}"
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString("\n        " + yamlString(k) + ": " + yamlString(m[k]))
	}
	return b.String()
}
