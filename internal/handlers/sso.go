package handlers

import (
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"wiki-go/internal/auth"
	"wiki-go/internal/basepath"
	"wiki-go/internal/config"
	"wiki-go/internal/logger"
	"wiki-go/internal/roles"
)

// ssoSource marks sessions created from trusted-proxy identity headers.
const ssoSource = "sso"

const maxSSOUsernameLen = 128

func init() { RegisterLogoutRedirect(ssoSource, ssoLogoutRedirect) }

var (
	ssoWarnOnce     sync.Once
	ssoSpoofMu      sync.Mutex
	ssoSpoofLastLog time.Time
)

// ssoActive reports whether header SSO is enabled and can possibly work.
func ssoActive(c *config.Config) bool {
	return c != nil && c.SSO.Enabled && c.SSO.UserHeader != ""
}

// SSOMiddleware signs users in from identity headers set by a trusted reverse
// proxy (Traefik forward-auth + Authelia). Headers are honoured only when the
// request comes from an address in server.trusted_proxies; from anywhere else
// they are ignored. A session created by a local or OIDC login is never
// replaced, so a local admin can still sign in with a password.
func SSOMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !ssoActive(cfg) {
			existing := auth.GetSession(r)
			_, err := auth.RevokeSourceSessions(ssoSource)
			if existing != nil && existing.Source == ssoSource {
				cookieConfig := cfg
				if cookieConfig == nil {
					cookieConfig = &config.Config{}
				}
				auth.ClearSessionCookies(w, cookieConfig)
				removeSessionCookies(r)
				if err != nil {
					logger.Error("SSO: failed to revoke inactive source sessions: %v", err)
					http.Error(w, "Authentication temporarily unavailable", http.StatusServiceUnavailable)
					return
				}
			} else if err != nil {
				logger.Error("SSO: failed to revoke inactive source sessions: %v", err)
			}
			next.ServeHTTP(w, r)
			return
		}
		// Local password authentication must be reachable before any SSO
		// provisioning decision. This middleware wraps the router, so match
		// the exact public endpoints before the router removes the base path.
		if r.URL.Path == basepath.URL("/login") || r.URL.Path == basepath.URL("/api/login") {
			next.ServeHTTP(w, r)
			return
		}
		ssoWarnOnce.Do(warnSSOMisconfiguration)

		rawUser := r.Header.Get(cfg.SSO.UserHeader)
		if rawUser == "" {
			next.ServeHTTP(w, r)
			return
		}
		peer := parseRemoteIP(r.RemoteAddr)
		if peer == nil || !isTrustedProxy(peer, cfg.Server.TrustedProxies) {
			warnSpoofedSSOHeader(r)
			next.ServeHTTP(w, r)
			return
		}

		username, ok := cleanSSOUsername(rawUser)
		if !ok {
			logger.Warn("SSO: ignoring invalid %s header value", cfg.SSO.UserHeader)
			next.ServeHTTP(w, r)
			return
		}
		existing := auth.GetSession(r)
		if existing != nil && existing.Source != ssoSource {
			next.ServeHTTP(w, r) // keep local and OIDC sessions
			return
		}

		groups := splitSSOGroups(r.Header.Get(cfg.SSO.GroupsHeader))
		role, ok := roles.FromGroups(groups, cfg.SSO.GroupRoles, cfg.SSO.DefaultRole)
		if !ok {
			logger.Warn("SSO: user %s denied: no group maps to a role and default_role is empty", username)
			http.Error(w, "Access denied", http.StatusForbidden)
			return
		}
		if !cfg.SSO.LinkLocalUsers && ssoNameIsLocalUser(username) {
			logger.Warn("SSO: user %s denied: name collides with a local user (see sso.link_local_users)", username)
			http.Error(w, "Access denied", http.StatusForbidden)
			return
		}

		// Reuse the session while the proxy still reports the same identity;
		// otherwise (first visit, other user, changed groups) start a new one.
		if existing != nil && existing.Username == username && existing.Role == role && slices.Equal(existing.Groups, groups) {
			next.ServeHTTP(w, r)
			return
		}
		opts := auth.SessionOptions{Username: username, Role: role, Groups: groups, Source: ssoSource}
		if err := auth.CreateSessionWithOptions(w, opts, cfg); err != nil {
			logger.Error("SSO: failed to create session: %v", err)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		adoptSessionCookie(w, r)
		if existing == nil {
			logger.Info("User %s signed in via SSO headers (role %s) from %s", username, role, clientIP(r, cfg))
		}
		next.ServeHTTP(w, r)
	})
}

// removeSessionCookies prevents downstream handlers from reusing a rejected
// token, including when revocation could not be persisted. Keep other cookies.
func removeSessionCookies(r *http.Request) {
	cookies := r.Cookies()
	r.Header.Del("Cookie")
	for _, cookie := range cookies {
		if cookie.Name != "session_token" && cookie.Name != "session_user" {
			r.AddCookie(cookie)
		}
	}
}

// adoptSessionCookie makes the session just created for w visible to the rest
// of this request, which still carries the browser's old (or no) cookie.
func adoptSessionCookie(w http.ResponseWriter, r *http.Request) {
	resp := &http.Response{Header: http.Header{"Set-Cookie": w.Header().Values("Set-Cookie")}}
	var fresh *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == "session_token" && c.Value != "" {
			fresh = c
		}
	}
	if fresh == nil {
		return
	}
	var keep []*http.Cookie
	for _, c := range r.Cookies() {
		if c.Name != "session_token" {
			keep = append(keep, c)
		}
	}
	r.Header.Del("Cookie")
	for _, c := range keep {
		r.AddCookie(c)
	}
	r.AddCookie(&http.Cookie{Name: fresh.Name, Value: fresh.Value})
}

func cleanSSOUsername(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > maxSSOUsernameLen {
		return "", false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return "", false
		}
	}
	return s, true
}

// splitSSOGroups parses a comma-separated group header (Authelia's Remote-Groups).
func splitSSOGroups(header string) []string {
	var groups []string
	for _, g := range strings.Split(header, ",") {
		if g = strings.TrimSpace(g); g != "" {
			groups = append(groups, g)
		}
	}
	slices.Sort(groups)
	return slices.Compact(groups)
}

func ssoLogoutRedirect(_ *http.Request, _ *auth.Session) string {
	if !ssoActive(cfg) {
		return ""
	}
	return cfg.SSO.LogoutURL
}

func warnSSOMisconfiguration() {
	if len(cfg.Server.TrustedProxies) == 0 {
		logger.Warn("SSO is enabled but server.trusted_proxies is empty: identity headers will be ignored")
	}
	if cfg.SSO.LogoutURL == "" {
		logger.Warn("SSO is enabled without sso.logout_url: logging out of the wiki will sign the user straight back in while the proxy still authenticates them")
	}
}

// warnSpoofedSSOHeader logs, at most once a minute, an identity header that
// arrived from an address that is not a trusted proxy: either a spoofing
// attempt or a proxy missing from server.trusted_proxies.
func warnSpoofedSSOHeader(r *http.Request) {
	ssoSpoofMu.Lock()
	defer ssoSpoofMu.Unlock()
	if time.Since(ssoSpoofLastLog) < time.Minute {
		return
	}
	ssoSpoofLastLog = time.Now()
	logger.Warn("SSO: ignoring %s header from %s, which is not in server.trusted_proxies", cfg.SSO.UserHeader, r.RemoteAddr)
}

func ssoNameIsLocalUser(username string) bool {
	for _, u := range cfg.Users {
		if u.Username == username {
			return true
		}
	}
	return false
}
