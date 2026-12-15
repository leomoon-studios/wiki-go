package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"sync"
	"time"
	"wiki-go/internal/basepath"
	"wiki-go/internal/config"
	"wiki-go/internal/crypto"
	"wiki-go/internal/logger"
	"wiki-go/internal/utils"
)

// Session represents a user session
type Session struct {
	Username string   `json:"username"`
	Role     string   `json:"role"`             // User role: "admin", "editor", or "viewer"
	Groups   []string `json:"groups,omitempty"` // User groups
	// Source names the external identity source that created the session
	// (for example "oidc"); empty for sessions created by a local login.
	Source string `json:"source,omitempty"`
	// LogoutHint is an opaque value the identity source needs at logout.
	LogoutHint   string    `json:"logout_hint,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	ExpiresAt    time.Time `json:"expires_at"`
	LastAccessed time.Time `json:"last_accessed"`
}

var (
	sessions     = make(map[string]Session)
	mu           sync.RWMutex
	sessionStore *SessionStore
)

// IsExpired checks if the session has expired
func (s *Session) IsExpired() bool {
	return time.Now().After(s.ExpiresAt)
}

// InitSessionStore initializes the session store and loads existing sessions
func InitSessionStore(filePath string) error {
	sessionStore = NewSessionStore(filePath)
	loadedSessions, err := sessionStore.LoadSessions()
	if err != nil {
		return err
	}

	mu.Lock()
	sessions = loadedSessions
	// Cleanup expired sessions on startup
	for token, session := range sessions {
		if session.IsExpired() {
			delete(sessions, token)
		}
	}
	mu.Unlock()

	// Start background cleanup goroutine
	go func() {
		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()
		for range ticker.C {
			// We need to pass the map to CleanupExpiredSessions
			// But we need to be careful about concurrency.
			// The CleanupExpiredSessions in session_store.go as I wrote it
			// takes the map and modifies it.
			// However, the map 'sessions' is global here and protected by 'mu'.
			// The SessionStore.CleanupExpiredSessions I wrote assumes it owns the map or locks it.
			// But here 'sessions' is the global map.

			// Let's adjust the strategy.
			// We should lock 'mu', perform cleanup on 'sessions', and then save.
			mu.Lock()
			deleted := 0
			for token, session := range sessions {
				if session.IsExpired() {
					delete(sessions, token)
					deleted++
				}
			}
			if deleted > 0 {
				sessionStore.SaveSessions(sessions)
			}
			mu.Unlock()
		}
	}()

	return nil
}

// hashToken returns the SHA256 hash of the token
func hashToken(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}

// GenerateSessionToken generates a random session token
func GenerateSessionToken() (string, error) {
	b := make([]byte, 32)
	_, err := rand.Read(b)
	if err != nil {
		return "", err
	}
	return base64.URLEncoding.EncodeToString(b), nil
}

// SessionOptions describes a session to create.
type SessionOptions struct {
	Username     string
	Role         string
	Groups       []string
	KeepLoggedIn bool
	// Source and LogoutHint are recorded on the session; see Session.
	Source     string
	LogoutHint string
}

// CreateSession creates a new session for the user
func CreateSession(w http.ResponseWriter, username string, role string, groups []string, keepLoggedIn bool, cfg *config.Config) error {
	return CreateSessionWithOptions(w, SessionOptions{Username: username, Role: role, Groups: groups, KeepLoggedIn: keepLoggedIn}, cfg)
}

// CreateSessionWithOptions creates a new session and sets the session cookies.
func CreateSessionWithOptions(w http.ResponseWriter, opts SessionOptions, cfg *config.Config) error {
	username, role, groups, keepLoggedIn := opts.Username, opts.Role, opts.Groups, opts.KeepLoggedIn
	token, err := GenerateSessionToken()
	if err != nil {
		return err
	}

	// Set cookie expiration time based on keepLoggedIn flag
	maxAge := 3600 * 24 // 24 hours by default
	if keepLoggedIn {
		maxAge = 3600 * 24 * 30 // 30 days for persistent login
	}

	hashedToken := hashToken(token)

	mu.Lock()
	sessions[hashedToken] = Session{
		Username:     username,
		Role:         role,
		Groups:       groups,
		Source:       opts.Source,
		LogoutHint:   opts.LogoutHint,
		CreatedAt:    time.Now(),
		ExpiresAt:    time.Now().Add(time.Duration(maxAge) * time.Second),
		LastAccessed: time.Now(),
	}
	if sessionStore != nil {
		if err := sessionStore.SaveSessions(sessions); err != nil {
			logger.Error("Error saving sessions in CreateSession: %v", err)
		}
	} else {
		logger.Warn("sessionStore is nil in CreateSession")
	}
	mu.Unlock()

	// Set the secure HTTP-only session token cookie
	http.SetCookie(w, &http.Cookie{
		Name:     "session_token",
		Value:    token,
		Path:     basepath.CookiePath(),
		HttpOnly: true,
		Secure:   !cfg.Server.AllowInsecureCookies,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   maxAge,
	})

	// Set a non-HTTP-only cookie for the username to be accessible by JavaScript
	http.SetCookie(w, &http.Cookie{
		Name:     "session_user",
		Value:    username,
		Path:     basepath.CookiePath(),
		HttpOnly: false,
		Secure:   !cfg.Server.AllowInsecureCookies,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   maxAge,
	})

	return nil
}

// GetSession retrieves the session for the current request
func GetSession(r *http.Request) *Session {
	c, err := r.Cookie("session_token")
	if err != nil {
		return nil
	}

	mu.Lock()
	defer mu.Unlock()

	hashedToken := hashToken(c.Value)
	session, exists := sessions[hashedToken]
	if !exists {
		return nil
	}

	if session.IsExpired() {
		delete(sessions, hashedToken)
		if sessionStore != nil {
			sessionStore.SaveSessions(sessions)
		}
		return nil
	}

	// Update LastAccessed
	session.LastAccessed = time.Now()
	sessions[hashedToken] = session

	return &session
}

// RevokeUserSessions removes every active session for username from memory and
// the persistent session store. The in-memory map is replaced only after the
// updated store has been written successfully.
func RevokeUserSessions(username string) (int, error) {
	return revokeSessions(func(session Session) bool { return session.Username == username })
}

// RevokeSourceSessions removes sessions belonging to one external identity
// source. A failed persistent write leaves the in-memory sessions unchanged.
func RevokeSourceSessions(source string) (int, error) {
	return revokeSessions(func(session Session) bool { return session.Source == source })
}

func revokeSessions(matches func(Session) bool) (int, error) {
	mu.Lock()
	defer mu.Unlock()

	updatedSessions := make(map[string]Session, len(sessions))
	revoked := 0
	for token, session := range sessions {
		if matches(session) {
			revoked++
			continue
		}
		updatedSessions[token] = session
	}
	if revoked == 0 {
		return 0, nil
	}

	if sessionStore != nil {
		if err := sessionStore.SaveSessions(updatedSessions); err != nil {
			return 0, err
		}
	}
	sessions = updatedSessions
	return revoked, nil
}

// ClearSessionCookies expires the browser-visible parts of a session. It is
// used after bulk revocation because the session token has already been
// removed from the server-side store.
func ClearSessionCookies(w http.ResponseWriter, cfg *config.Config) {
	http.SetCookie(w, &http.Cookie{
		Name:     "session_token",
		Value:    "",
		Path:     basepath.CookiePath(),
		HttpOnly: true,
		Secure:   !cfg.Server.AllowInsecureCookies,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})

	http.SetCookie(w, &http.Cookie{
		Name:     "session_user",
		Value:    "",
		Path:     basepath.CookiePath(),
		HttpOnly: false,
		Secure:   !cfg.Server.AllowInsecureCookies,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

// ClearSession removes the session from the sessions map and clears the cookie
func ClearSession(w http.ResponseWriter, r *http.Request, cfg *config.Config) {
	c, err := r.Cookie("session_token")
	if err == nil {
		hashedToken := hashToken(c.Value)

		mu.Lock()
		if _, exists := sessions[hashedToken]; exists {
			delete(sessions, hashedToken)
			if sessionStore != nil {
				if err := sessionStore.SaveSessions(sessions); err != nil {
					logger.Error("Error saving sessions in ClearSession: %v", err)
				}
			}
		} else {
			logger.Warn("Session not found during logout")
		}
		mu.Unlock()
	}

	ClearSessionCookies(w, cfg)
}

// ValidateCredentials validates user credentials against the config
func ValidateCredentials(username, password string, cfg *config.Config) (bool, string, []string) {
	for _, user := range cfg.Users {
		if user.Username == username && crypto.CheckPasswordHash(password, user.Password) {
			// Use the user's role and groups
			return true, user.Role, user.Groups
		}
	}
	return false, "", nil
}

// CheckAuth verifies if the user is authenticated and returns their session
func CheckAuth(r *http.Request) *Session {
	return GetSession(r)
}

// RequireAuth checks if the user is allowed to access the requested path
func RequireAuth(r *http.Request, cfg *config.Config) bool {
	_, allowed := CheckAccess(r, cfg)
	return allowed
}

// CheckAccess checks if the user is allowed to access the requested path and
// returns both the result and the session so callers don't need a second lookup.
func CheckAccess(r *http.Request, cfg *config.Config) (*Session, bool) {
	_, session, allowed, _ := RequestDocumentAccess(r, cfg)
	return session, allowed
}

type documentRequestKey struct{}

type documentRequestAccess struct {
	path     string
	config   *config.Config
	document utils.ResolvedDocumentPath
	session  *Session
	allowed  bool
	err      error
}

// PrepareDocumentRequest resolves and authorizes a page once, carrying that
// identity to the handler so its subsequent reads use the same filesystem path.
func PrepareDocumentRequest(r *http.Request, cfg *config.Config) (*http.Request, *Session, bool) {
	document, session, allowed, err := RequestDocumentAccess(r, cfg)
	state := documentRequestAccess{r.URL.Path, cfg, document, session, allowed, err}
	return r.WithContext(context.WithValue(r.Context(), documentRequestKey{}, state)), session, allowed
}

// RequestDocumentAccess uses the route's resolved identity, or resolves and
// authorizes it directly when a handler is invoked without the route wrapper.
func RequestDocumentAccess(r *http.Request, cfg *config.Config) (utils.ResolvedDocumentPath, *Session, bool, error) {
	if state, ok := r.Context().Value(documentRequestKey{}).(documentRequestAccess); ok && state.path == r.URL.Path && state.config == cfg {
		return state.document, state.session, state.allowed, state.err
	}
	session := GetSession(r)
	document, allowed, err := ResolveDocumentAccess(r.URL.Path, session, cfg)
	return document, session, allowed, err
}

// RequireRole checks if user has required role or higher
func RequireRole(r *http.Request, requiredRole string) bool {
	session := GetSession(r)
	if session == nil {
		return false
	}

	// Role hierarchy: admin > editor > viewer
	switch requiredRole {
	case "admin":
		return session.Role == "admin"
	case "editor":
		return session.Role == "admin" || session.Role == "editor"
	case "viewer":
		return session.Role == "admin" || session.Role == "editor" || session.Role == "viewer"
	default:
		return false
	}
}
