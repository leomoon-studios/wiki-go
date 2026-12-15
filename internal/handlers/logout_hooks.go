package handlers

import (
	"net/http"
	"net/url"

	"wiki-go/internal/auth"
)

// LogoutRedirectFunc returns the URL the browser should be sent to once the
// local session has ended, so an external identity source can end its own
// session too. It returns "" when no redirect is wanted.
type LogoutRedirectFunc func(r *http.Request, s *auth.Session) string

var logoutRedirects = map[string]LogoutRedirectFunc{}

// RegisterLogoutRedirect installs the logout redirect for sessions created by
// the identity source named source (see auth.Session.Source). It is meant to
// be called from init functions.
func RegisterLogoutRedirect(source string, fn LogoutRedirectFunc) {
	logoutRedirects[source] = fn
}

// logoutRedirectFor returns the post-logout redirect for the session, or "".
// Only absolute http(s) URLs are ever returned.
func logoutRedirectFor(r *http.Request, s *auth.Session) string {
	if s == nil || s.Source == "" {
		return ""
	}
	fn, ok := logoutRedirects[s.Source]
	if !ok {
		return ""
	}
	target := fn(r, s)
	u, err := url.Parse(target)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return target
}
