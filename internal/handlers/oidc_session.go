package handlers

import (
	"net/http"
	"wiki-go/internal/auth"
	"wiki-go/internal/config"
	"wiki-go/internal/logger"
)

// revokeInactiveOIDC also discards pending logins, so re-enabling the source
// cannot resurrect a flow observed while authentication was inactive.
func revokeInactiveOIDC() error {
	if OIDCEnabled(cfg) {
		return nil
	}
	oidcMu.Lock()
	clear(oidcFlows)
	clear(oidcAdmissions)
	oidcMu.Unlock()
	_, err := auth.RevokeSourceSessions(oidcSource)
	return err
}

// OIDCSessionMiddleware runs before header SSO can preserve an OIDC cookie.
func OIDCSessionMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !OIDCEnabled(cfg) {
			existing := auth.GetSession(r)
			err := revokeInactiveOIDC()
			if err != nil {
				logger.Error("OIDC: cannot persist inactive session revocation: %v", err)
			}
			if existing != nil && existing.Source == oidcSource {
				c := cfg
				if c == nil {
					c = &config.Config{}
				}
				auth.ClearSessionCookies(w, c)
				removeSessionCookies(r)
				if err != nil {
					http.Error(w, "Authentication temporarily unavailable", http.StatusServiceUnavailable)
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}
