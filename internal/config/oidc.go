package config

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"wiki-go/internal/roles"
)

// OIDCConfig configures optional single sign-on through an OpenID Connect
// provider such as Authelia, Keycloak or Authentik. Local users keep working
// alongside it.
type OIDCConfig struct {
	Enabled bool `yaml:"enabled"`
	// Issuer is the provider's issuer URL, for example https://auth.example.com.
	Issuer   string `yaml:"issuer"`
	ClientID string `yaml:"client_id"`
	// ClientSecret may be left empty and supplied through the
	// WIKIGO_OIDC_CLIENT_SECRET environment variable instead.
	ClientSecret string `yaml:"client_secret"`
	// RedirectURL overrides the callback URL. By default it is derived from
	// server.public_url (or the request) plus /api/oidc/callback.
	RedirectURL   string   `yaml:"redirect_url"`
	Scopes        []string `yaml:"scopes"`
	UsernameClaim string   `yaml:"username_claim"`
	GroupsClaim   string   `yaml:"groups_claim"`
	// GroupRoles maps provider groups to a Wiki-Go role (admin, editor, viewer).
	GroupRoles map[string]string `yaml:"group_roles"`
	// DefaultRole applies when no group matches. Empty denies those users.
	DefaultRole string `yaml:"default_role"`
	// LinkLocalUsers lets an SSO login use the name of an existing local
	// user. Disabled by default so an SSO identity cannot be confused with a
	// local account.
	LinkLocalUsers bool `yaml:"link_local_users"`
	// Logout also ends the provider session when a user logs out of the wiki.
	Logout bool `yaml:"logout"`
	// LogoutURL is where the browser is sent on logout instead of the
	// provider's end_session_endpoint. Needed for providers that publish no
	// such endpoint (Authelia: https://auth.example.com/logout?rd=https://wiki.example.com/login).
	LogoutURL string `yaml:"logout_url"`
}

// Secret returns the client secret, preferring the environment variable.
func (o OIDCConfig) Secret() string {
	if v := os.Getenv("WIKIGO_OIDC_CLIENT_SECRET"); v != "" {
		return v
	}
	return o.ClientSecret
}

func init() {
	defaultHooks = append(defaultHooks, func(c *Config) {
		c.OIDC.Scopes = []string{"openid", "profile", "email", "groups"}
		c.OIDC.UsernameClaim = "preferred_username"
		c.OIDC.GroupsClaim = "groups"
		c.OIDC.DefaultRole = roles.RoleViewer
	})
	renderHooks = append(renderHooks, renderOIDC)
}

func renderOIDC(cfg *Config) string {
	o := cfg.OIDC
	return fmt.Sprintf(`oidc:
    # Single sign-on with an OpenID Connect provider (for example Authelia).
    # Register <public_url>/api/oidc/callback as the redirect URI at the provider.
    enabled: %t
    issuer: %s
    client_id: %s
    # Prefer the WIKIGO_OIDC_CLIENT_SECRET environment variable over storing the secret here.
    client_secret: %s
    # Optional override of the callback URL (defaults to public_url + /api/oidc/callback).
    redirect_url: %s
    scopes: [%s]
    username_claim: %s
    groups_claim: %s
    # Map provider groups to roles (admin, editor, viewer); the highest match wins.
    group_roles:%s
    # Role for users matching no group. Leave empty to deny them.
    default_role: %s
    # Allow an SSO login whose name equals a local user's (not recommended).
    link_local_users: %t
    # Also end the provider session when a user logs out of the wiki.
    logout: %t
    # Where to send the browser on logout instead of the provider's end_session_endpoint.
    logout_url: %s
`,
		o.Enabled, yamlString(o.Issuer), yamlString(o.ClientID), yamlString(o.ClientSecret),
		yamlString(o.RedirectURL), formatYAMLStringList(o.Scopes), yamlString(o.UsernameClaim),
		yamlString(o.GroupsClaim), formatGroupRoles(o.GroupRoles), yamlString(o.DefaultRole),
		o.LinkLocalUsers, o.Logout, yamlString(o.LogoutURL))
}

// formatGroupRoles renders the group-to-role map deterministically so an
// unchanged configuration never triggers a rewrite of config.yaml.
func formatGroupRoles(m map[string]string) string {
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
