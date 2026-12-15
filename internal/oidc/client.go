// Package oidc implements a minimal OpenID Connect relying party for the
// authorization code flow with PKCE, using only the standard library.
package oidc

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	metadataTTL   = time.Hour
	jwksTTL       = time.Hour
	jwksMinReload = time.Minute
	clockSkew     = 2 * time.Minute
	maxBody       = 1 << 20
)

// Config holds the static settings of the relying party.
type Config struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	Scopes       []string
	HTTPClient   *http.Client
}

type metadata struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	UserinfoEndpoint      string `json:"userinfo_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
	EndSessionEndpoint    string `json:"end_session_endpoint"`
}

// Tokens is the result of a successful code exchange.
type Tokens struct {
	IDToken     string
	AccessToken string
}

// Client talks to a single OpenID Provider.
type Client struct {
	cfg  Config
	http *http.Client

	mu        sync.Mutex
	meta      *metadata
	metaAt    time.Time
	keys      []jwk
	keysAt    time.Time
	keysTried time.Time
}

// New creates a client. No network access happens until it is first used.
func New(cfg Config) *Client {
	cfg.Issuer = strings.TrimRight(cfg.Issuer, "/")
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}
	return &Client{cfg: cfg, http: hc}
}

// NewPKCE returns a random code verifier and its S256 challenge.
func NewPKCE() (verifier, challenge string, err error) {
	verifier, err = RandomToken(32)
	if err != nil {
		return "", "", err
	}
	sum := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(sum[:]), nil
}

// RandomToken returns n random bytes encoded as unpadded base64url.
func RandomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func (c *Client) getJSON(ctx context.Context, endpoint string, out any, bearer string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: status %d", endpoint, resp.StatusCode)
	}
	return json.Unmarshal(body, out)
}

func (c *Client) metadata(ctx context.Context) (*metadata, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.meta != nil && time.Since(c.metaAt) < metadataTTL {
		return c.meta, nil
	}
	var m metadata
	if err := c.getJSON(ctx, c.cfg.Issuer+"/.well-known/openid-configuration", &m, ""); err != nil {
		return nil, fmt.Errorf("oidc discovery: %w", err)
	}
	if strings.TrimRight(m.Issuer, "/") != c.cfg.Issuer {
		return nil, fmt.Errorf("oidc discovery: issuer mismatch (got %q)", m.Issuer)
	}
	if m.AuthorizationEndpoint == "" || m.TokenEndpoint == "" || m.JWKSURI == "" {
		return nil, errors.New("oidc discovery: incomplete provider metadata")
	}
	c.meta, c.metaAt = &m, time.Now()
	return c.meta, nil
}

// AuthCodeURL builds the authorization request URL.
func (c *Client) AuthCodeURL(ctx context.Context, redirectURI, state, nonce, challenge string) (string, error) {
	m, err := c.metadata(ctx)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(m.AuthorizationEndpoint)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", c.cfg.ClientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", strings.Join(c.cfg.Scopes, " "))
	q.Set("state", state)
	q.Set("nonce", nonce)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// Exchange trades an authorization code for tokens.
func (c *Client) Exchange(ctx context.Context, redirectURI, code, verifier string) (*Tokens, error) {
	m, err := c.metadata(ctx)
	if err != nil {
		return nil, err
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"code_verifier": {verifier},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	// client_secret_basic (the default for Authelia and most providers).
	req.SetBasicAuth(url.QueryEscape(c.cfg.ClientID), url.QueryEscape(c.cfg.ClientSecret))

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("token endpoint: status %d", resp.StatusCode)
	}
	var tr struct {
		IDToken     string `json:"id_token"`
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
	}
	if err := json.Unmarshal(body, &tr); err != nil {
		return nil, fmt.Errorf("token endpoint: %w", err)
	}
	if tr.IDToken == "" {
		return nil, errors.New("token endpoint: no id_token in response")
	}
	return &Tokens{IDToken: tr.IDToken, AccessToken: tr.AccessToken}, nil
}

// findKey returns the key matching kid, refreshing the JWKS at most once a
// minute when the key is unknown (key rotation).
func (c *Client) findKey(ctx context.Context, m *metadata, kid, alg string) (crypto.PublicKey, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	lookup := func() (crypto.PublicKey, error) {
		var candidates []jwk
		for _, k := range c.keys {
			if k.Use != "" && k.Use != "sig" {
				continue
			}
			if k.Alg != "" && k.Alg != alg {
				continue
			}
			if kid != "" && k.Kid != kid {
				continue
			}
			candidates = append(candidates, k)
		}
		if len(candidates) == 0 || (kid == "" && len(candidates) > 1) {
			return nil, errors.New("no matching signing key")
		}
		return candidates[0].publicKey()
	}

	if len(c.keys) > 0 && time.Since(c.keysAt) < jwksTTL {
		if key, err := lookup(); err == nil {
			return key, nil
		}
	}
	if time.Since(c.keysTried) < jwksMinReload && len(c.keys) > 0 {
		return lookup()
	}
	c.keysTried = time.Now()
	var set struct {
		Keys []jwk `json:"keys"`
	}
	if err := c.getJSON(ctx, m.JWKSURI, &set, ""); err != nil {
		return nil, fmt.Errorf("fetch jwks: %w", err)
	}
	c.keys, c.keysAt = set.Keys, time.Now()
	return lookup()
}

// VerifyIDToken validates signature, issuer, audience, expiry and nonce and
// returns the token's claims.
func (c *Client) VerifyIDToken(ctx context.Context, raw, nonce string) (map[string]any, error) {
	m, err := c.metadata(ctx)
	if err != nil {
		return nil, err
	}
	hdr, payload, signingInput, sig, err := splitJWT(raw)
	if err != nil {
		return nil, err
	}
	key, err := c.findKey(ctx, m, hdr.Kid, hdr.Alg)
	if err != nil {
		return nil, err
	}
	if err := verifySignature(hdr.Alg, key, signingInput, sig); err != nil {
		return nil, err
	}
	return c.checkClaims(payload, nonce, time.Now())
}

func (c *Client) checkClaims(payload []byte, nonce string, now time.Time) (map[string]any, error) {
	var claims map[string]any
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, errors.New("malformed id_token claims")
	}
	if iss, _ := claims["iss"].(string); strings.TrimRight(iss, "/") != c.cfg.Issuer {
		return nil, errors.New("id_token issuer mismatch")
	}
	if !audienceContains(claims["aud"], c.cfg.ClientID) {
		return nil, errors.New("id_token audience mismatch")
	}
	if azp, ok := claims["azp"].(string); ok && azp != "" && azp != c.cfg.ClientID {
		return nil, errors.New("id_token authorized party mismatch")
	}
	exp, ok := claims["exp"].(float64)
	if !ok || now.After(time.Unix(int64(exp), 0).Add(clockSkew)) {
		return nil, errors.New("id_token expired")
	}
	if nbf, ok := claims["nbf"].(float64); ok && now.Add(clockSkew).Before(time.Unix(int64(nbf), 0)) {
		return nil, errors.New("id_token not yet valid")
	}
	got, _ := claims["nonce"].(string)
	if nonce == "" || subtle.ConstantTimeCompare([]byte(got), []byte(nonce)) != 1 {
		return nil, errors.New("id_token nonce mismatch")
	}
	if sub, _ := claims["sub"].(string); sub == "" {
		return nil, errors.New("id_token has no subject")
	}
	return claims, nil
}

func audienceContains(aud any, clientID string) bool {
	switch v := aud.(type) {
	case string:
		return v == clientID
	case []any:
		for _, a := range v {
			if s, ok := a.(string); ok && s == clientID {
				return true
			}
		}
	}
	return false
}

// EndSessionURL builds the RP-initiated logout URL (OpenID Connect RP-Initiated
// Logout 1.0). It returns "" when the provider publishes no end_session_endpoint.
func (c *Client) EndSessionURL(ctx context.Context, idTokenHint, postLogoutRedirectURI string) (string, error) {
	m, err := c.metadata(ctx)
	if err != nil {
		return "", err
	}
	if m.EndSessionEndpoint == "" {
		return "", nil
	}
	u, err := url.Parse(m.EndSessionEndpoint)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("client_id", c.cfg.ClientID)
	if idTokenHint != "" {
		q.Set("id_token_hint", idTokenHint)
	}
	if postLogoutRedirectURI != "" {
		q.Set("post_logout_redirect_uri", postLogoutRedirectURI)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// UserInfo fetches the userinfo claims. Some providers (Authelia >= 4.39 by
// default) only release profile, email and group claims there, not in the
// ID token. It returns nil, nil when the provider has no userinfo endpoint.
func (c *Client) UserInfo(ctx context.Context, accessToken string) (map[string]any, error) {
	m, err := c.metadata(ctx)
	if err != nil {
		return nil, err
	}
	if m.UserinfoEndpoint == "" || accessToken == "" {
		return nil, nil
	}
	var info map[string]any
	if err := c.getJSON(ctx, m.UserinfoEndpoint, &info, accessToken); err != nil {
		return nil, fmt.Errorf("userinfo: %w", err)
	}
	return info, nil
}

// MergeClaims returns the ID token claims, filled in with userinfo claims the
// ID token lacks. The userinfo subject must match the ID token's.
func MergeClaims(idClaims, userinfo map[string]any) (map[string]any, error) {
	out := make(map[string]any, len(idClaims)+len(userinfo))
	for k, v := range idClaims {
		out[k] = v
	}
	if userinfo == nil {
		return out, nil
	}
	if us, _ := userinfo["sub"].(string); us != idClaims["sub"] {
		return nil, errors.New("userinfo subject does not match id_token")
	}
	for k, v := range userinfo {
		if _, exists := out[k]; !exists {
			out[k] = v
		}
	}
	return out, nil
}
