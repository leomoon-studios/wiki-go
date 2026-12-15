package handlers

import (
	"crypto/subtle"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"wiki-go/internal/auth"
	"wiki-go/internal/basepath"
	"wiki-go/internal/config"
	"wiki-go/internal/logger"
	"wiki-go/internal/oidc"
	"wiki-go/internal/roles"
)

// oidcSource marks sessions created by an OIDC login.
const oidcSource = "oidc"

func init() { RegisterLogoutRedirect(oidcSource, oidcLogoutRedirect) }

const (
	oidcStateCookie = "oidc_state"
	oidcFlowTTL     = 10 * time.Minute
	oidcMaxFlows    = 2000
)

// oidcFlow is the server-side state of one in-progress authorization request.
type oidcFlow struct {
	nonce    string
	verifier string
	redirect string
	expires  time.Time
	client   string
	order    uint64
}

var (
	oidcMu      sync.Mutex
	oidcClients = map[string]*oidc.Client{}
	oidcFlows   = map[string]oidcFlow{}
)

// OIDCEnabled reports whether single sign-on is configured and usable.
func OIDCEnabled(c *config.Config) bool {
	return c != nil && c.OIDC.Enabled && c.OIDC.Issuer != "" && c.OIDC.ClientID != "" && c.OIDC.Secret() != ""
}

// oidcClientFor returns the provider client for the current configuration.
func oidcClientFor(c *config.Config) *oidc.Client {
	scopes := c.OIDC.Scopes
	if len(scopes) == 0 {
		scopes = []string{"openid", "profile", "email", "groups"}
	}
	key := c.OIDC.Issuer + "\x00" + c.OIDC.ClientID + "\x00" + c.OIDC.Secret() + "\x00" + strings.Join(scopes, " ")

	oidcMu.Lock()
	defer oidcMu.Unlock()
	if cl, ok := oidcClients[key]; ok {
		return cl
	}
	cl := oidc.New(oidc.Config{
		Issuer:       c.OIDC.Issuer,
		ClientID:     c.OIDC.ClientID,
		ClientSecret: c.OIDC.Secret(),
		Scopes:       scopes,
	})
	oidcClients = map[string]*oidc.Client{key: cl}
	return cl
}

// oidcRedirectURI is the callback URL registered at the provider.
func oidcRedirectURI(r *http.Request, c *config.Config) (string, error) {
	if c.OIDC.RedirectURL != "" {
		return c.OIDC.RedirectURL, nil
	}
	origin, err := requestPublicOrigin(r, c)
	if err != nil {
		return "", err
	}
	return origin + basepath.URL("/api/oidc/callback"), nil
}

// safeRedirect accepts only same-site, wiki-relative destinations.
func safeRedirect(dest string) string {
	if dest == "" || !strings.HasPrefix(dest, "/") || strings.HasPrefix(dest, "//") || strings.HasPrefix(dest, "/\\") {
		return "/"
	}
	for _, r := range dest {
		if r < 0x20 || r == 0x7f {
			return "/"
		}
	}
	u, err := url.Parse(dest)
	if err != nil || u.Scheme != "" || u.Host != "" {
		return "/"
	}
	// Browsers normalize dot segments and backslashes before navigation.
	// Validate the decoded path too, so escaped spellings cannot leave the mount.
	if strings.Contains(u.Path, "\\") || strings.HasPrefix(u.Path, "//") {
		return "/"
	}
	for _, ch := range u.Path {
		if ch < 0x20 || ch == 0x7f {
			return "/"
		}
	}
	for _, segment := range strings.Split(u.Path, "/") {
		if segment == "." || segment == ".." {
			return "/"
		}
	}
	return dest
}

// oidcLoginDestination converts a public return URI from the login page into
// the wiki-relative contract consumed by the OIDC login endpoint.
func oidcLoginDestination(dest string) string {
	dest = safeRedirect(dest)
	u, err := url.Parse(dest)
	if err != nil {
		return "/"
	}
	base := basepath.Get()
	if base == "" {
		return dest
	}
	if u.Path == base {
		u.Path, u.RawPath = "/", ""
	} else if rest, ok := strings.CutPrefix(u.Path, base+"/"); ok {
		// Consume the decoded mount prefix in its escaped spelling. A slash
		// inside the prefix may itself be escaped; do not split raw segments.
		escaped := u.EscapedPath()
		offset := 0
		for decoded := 0; decoded < len(base)+1; decoded++ {
			if escaped[offset] == '%' {
				offset += 3
			} else {
				offset++
			}
		}
		u.Path = "/" + rest
		u.RawPath = "/" + escaped[offset:]
	} else {
		return "/"
	}
	return safeRedirect(u.String())
}

func setOIDCStateCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     oidcStateCookie,
		Value:    value,
		Path:     basepath.CookiePath(),
		HttpOnly: true,
		Secure:   !cfg.Server.AllowInsecureCookies,
		SameSite: http.SameSiteLaxMode, // must accompany the top-level redirect back from the provider
		MaxAge:   maxAge,
	})
}

func oidcFailure(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, basepath.URL("/login?sso_error=1"), http.StatusSeeOther)
}

// OIDCLoginHandler starts the authorization code flow with PKCE.
func OIDCLoginHandler(w http.ResponseWriter, r *http.Request) {
	if !OIDCEnabled(cfg) {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if auth.GetSession(r) != nil {
		http.Redirect(w, r, basepath.URL("/"), http.StatusSeeOther)
		return
	}

	clientAddr := clientIP(r, cfg)
	if ok, retry := allowOIDCStart(clientAddr, time.Now()); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(retry))
		http.Error(w, "Too many authentication attempts", http.StatusTooManyRequests)
		return
	}

	redirectURI, err := oidcRedirectURI(r, cfg)
	if err != nil {
		logger.Error("OIDC: cannot determine redirect URI: %v", err)
		oidcFailure(w, r)
		return
	}
	state, err1 := oidc.RandomToken(32)
	nonce, err2 := oidc.RandomToken(32)
	verifier, challenge, err3 := oidc.NewPKCE()
	if err1 != nil || err2 != nil || err3 != nil {
		oidcFailure(w, r)
		return
	}
	authURL, err := oidcClientFor(cfg).AuthCodeURL(r.Context(), redirectURI, state, nonce, challenge)
	if err != nil {
		logger.Error("OIDC: cannot build authorization URL: %v", err)
		oidcFailure(w, r)
		return
	}

	previous := ""
	if cookie, err := r.Cookie(oidcStateCookie); err == nil {
		previous = cookie.Value
	}
	if !storeOIDCFlow(state, oidcFlow{
		nonce:    nonce,
		verifier: verifier,
		redirect: safeRedirect(r.URL.Query().Get("redirect")),
		expires:  time.Now().Add(oidcFlowTTL),
		client:   clientAddr,
	}, previous, time.Now()) {
		w.Header().Set("Retry-After", "10")
		http.Error(w, "Too many pending authentication attempts", http.StatusTooManyRequests)
		return
	}
	setOIDCStateCookie(w, state, int(oidcFlowTTL.Seconds()))
	http.Redirect(w, r, authURL, http.StatusFound)
}

// OIDCCallbackHandler completes the flow and opens a regular Wiki-Go session.
func OIDCCallbackHandler(w http.ResponseWriter, r *http.Request) {
	if !OIDCEnabled(cfg) {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	ip := clientIP(r, cfg)

	// The cookie binds the flow to the browser that started it (login CSRF).
	setOIDCStateCookie(w, "", -1)
	state := r.URL.Query().Get("state")
	cookie, err := r.Cookie(oidcStateCookie)
	if state == "" || err != nil || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(state)) != 1 {
		logger.Warn("OIDC: callback with missing or mismatched state from %s", ip)
		oidcFailure(w, r)
		return
	}
	flow, ok := takeOIDCFlow(state)
	if !ok {
		logger.Warn("OIDC: callback with unknown or expired flow from %s", ip)
		oidcFailure(w, r)
		return
	}
	if e := r.URL.Query().Get("error"); e != "" {
		logger.Warn("OIDC: provider returned error %q from %s", e, ip)
		oidcFailure(w, r)
		return
	}
	code := r.URL.Query().Get("code")
	if code == "" {
		oidcFailure(w, r)
		return
	}

	redirectURI, err := oidcRedirectURI(r, cfg)
	if err != nil {
		logger.Error("OIDC: cannot determine redirect URI: %v", err)
		oidcFailure(w, r)
		return
	}
	client := oidcClientFor(cfg)
	tokens, err := client.Exchange(r.Context(), redirectURI, code, flow.verifier)
	if err != nil {
		logger.Warn("OIDC: code exchange failed: %v", err)
		oidcFailure(w, r)
		return
	}
	idClaims, err := client.VerifyIDToken(r.Context(), tokens.IDToken, flow.nonce)
	if err != nil {
		logger.Warn("OIDC: id_token rejected: %v", err)
		oidcFailure(w, r)
		return
	}
	userinfo, err := client.UserInfo(r.Context(), tokens.AccessToken)
	if err != nil {
		logger.Warn("OIDC: %v", err)
		oidcFailure(w, r)
		return
	}
	claims, err := oidc.MergeClaims(idClaims, userinfo)
	if err != nil {
		logger.Warn("OIDC: %v", err)
		oidcFailure(w, r)
		return
	}

	username, ok := oidc.Username(claims, cfg.OIDC.UsernameClaim)
	if !ok {
		logger.Warn("OIDC: no usable username claim for subject %v", claims["sub"])
		oidcFailure(w, r)
		return
	}
	groups := oidc.Groups(claims, groupsClaimName(cfg))
	role, ok := roles.FromGroups(groups, cfg.OIDC.GroupRoles, cfg.OIDC.DefaultRole)
	if !ok {
		logger.Warn("OIDC: user %s denied: no group maps to a role and default_role is empty", username)
		oidcFailure(w, r)
		return
	}
	if !cfg.OIDC.LinkLocalUsers && localUserExists(username) {
		logger.Warn("OIDC: user %s denied: name collides with a local user (see oidc.link_local_users)", username)
		oidcFailure(w, r)
		return
	}

	if !OIDCEnabled(cfg) {
		oidcFailure(w, r)
		return
	}
	opts := auth.SessionOptions{Username: username, Role: role, Groups: groups, Source: oidcSource}
	if cfg.OIDC.Logout && cfg.OIDC.LogoutURL == "" {
		// Only keep the ID token when it is needed as id_token_hint at logout.
		opts.LogoutHint = tokens.IDToken
	}
	if err := auth.CreateSessionWithOptions(w, opts, cfg); err != nil {
		logger.Error("OIDC: failed to create session: %v", err)
		oidcFailure(w, r)
		return
	}
	logger.Info("User %s logged in via OIDC (role %s) from %s", username, role, ip)
	http.Redirect(w, r, basepath.URL(flow.redirect), http.StatusSeeOther)
}

func groupsClaimName(c *config.Config) string {
	if c.OIDC.GroupsClaim != "" {
		return c.OIDC.GroupsClaim
	}
	return "groups"
}

func localUserExists(username string) bool {
	for _, u := range cfg.Users {
		if u.Username == username {
			return true
		}
	}
	return false
}

// oidcLogoutRedirect ends the provider session along with the wiki session
// when oidc.logout is enabled. A configured logout_url wins; otherwise the
// provider's end_session_endpoint is used if it publishes one.
func oidcLogoutRedirect(r *http.Request, s *auth.Session) string {
	if !OIDCEnabled(cfg) || !cfg.OIDC.Logout {
		return ""
	}
	if cfg.OIDC.LogoutURL != "" {
		return cfg.OIDC.LogoutURL
	}
	origin, err := requestPublicOrigin(r, cfg)
	if err != nil {
		logger.Warn("OIDC logout: cannot determine public origin: %v", err)
		return ""
	}
	target, err := oidcClientFor(cfg).EndSessionURL(r.Context(), s.LogoutHint, origin+basepath.URL("/login"))
	if err != nil {
		logger.Warn("OIDC logout: %v", err)
		return ""
	}
	if target == "" {
		logger.Warn("OIDC logout is enabled but the provider has no end_session_endpoint; set oidc.logout_url")
	}
	return target
}

// LoginRedirectURL keeps password-login return targets wiki-relative and marks
// that namespace for OIDC, whose login page also accepts public return URIs.
func LoginRedirectURL(target string) string {
	query := "/login?redirect=" + url.QueryEscape(target)
	if OIDCEnabled(cfg) {
		query += "&redirect_scope=wiki"
	}
	return basepath.URL(query)
}
