// Package oidctest provides an in-process OpenID Provider for tests.
package oidctest

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Provider is a minimal OP supporting discovery, JWKS, token and userinfo.
type Provider struct {
	*httptest.Server
	ClientID, ClientSecret string

	mu sync.Mutex
	// Key is the current signing key; KID its identifier.
	Key *rsa.PrivateKey
	KID string
	// IDClaims are merged into every issued ID token; UserInfo is returned
	// by the userinfo endpoint (nil disables the endpoint's claims).
	IDClaims map[string]any
	UserInfo map[string]any
	// Mutators let tests corrupt the next token.
	Alg      string
	Audience any
	Expires  time.Duration
	// EndSession publishes an end_session_endpoint in the discovery document.
	EndSession bool
	// NonceOverride replaces the nonce the client sent when non-empty.
	NonceOverride string

	pending map[string]request // code -> authorization request
}

type request struct{ nonce, challenge, redirect string }

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// New starts a provider for the given client credentials.
func New(clientID, clientSecret string) *Provider {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	p := &Provider{
		ClientID: clientID, ClientSecret: clientSecret,
		Key: key, KID: "k1", Alg: "RS256", Expires: time.Hour,
		IDClaims: map[string]any{"sub": "user-1"},
		pending:  map[string]request{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", p.discovery)
	mux.HandleFunc("/jwks", p.jwks)
	mux.HandleFunc("/token", p.token)
	mux.HandleFunc("/userinfo", p.userinfo)
	p.Server = httptest.NewServer(mux)
	return p
}

// Issuer is the provider's issuer URL.
func (p *Provider) Issuer() string { return p.URL }

// Authorize records the authorization request found in authURL and returns
// the code a user agent would receive after authenticating.
func (p *Provider) Authorize(authURL string) (code, state string) {
	u, err := url.Parse(authURL)
	if err != nil {
		panic(err)
	}
	q := u.Query()
	code = "code-" + q.Get("state")
	p.mu.Lock()
	p.pending[code] = request{q.Get("nonce"), q.Get("code_challenge"), q.Get("redirect_uri")}
	p.mu.Unlock()
	return code, q.Get("state")
}

// Rotate replaces the signing key.
func (p *Provider) Rotate(kid string) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	p.mu.Lock()
	p.Key, p.KID = key, kid
	p.mu.Unlock()
}

func (p *Provider) discovery(w http.ResponseWriter, r *http.Request) {
	doc := map[string]any{
		"issuer":                 p.URL,
		"authorization_endpoint": p.URL + "/authorize",
		"token_endpoint":         p.URL + "/token",
		"userinfo_endpoint":      p.URL + "/userinfo",
		"jwks_uri":               p.URL + "/jwks",
	}
	if p.EndSession {
		doc["end_session_endpoint"] = p.URL + "/logout"
	}
	json.NewEncoder(w).Encode(doc)
}

func (p *Provider) jwks(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
		"kty": "RSA", "use": "sig", "alg": "RS256", "kid": p.KID,
		"n": b64(p.Key.N.Bytes()), "e": b64(big.NewInt(int64(p.Key.E)).Bytes()),
	}}})
}

func (p *Provider) token(w http.ResponseWriter, r *http.Request) {
	user, pass, ok := r.BasicAuth()
	if !ok || user != p.ClientID || pass != p.ClientSecret {
		http.Error(w, `{"error":"invalid_client"}`, http.StatusUnauthorized)
		return
	}
	r.ParseForm()
	p.mu.Lock()
	req, found := p.pending[r.PostForm.Get("code")]
	delete(p.pending, r.PostForm.Get("code"))
	p.mu.Unlock()
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	if !found || r.PostForm.Get("redirect_uri") != req.redirect || b64(sum[:]) != req.challenge {
		http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
		return
	}

	nonce := req.nonce
	if p.NonceOverride != "" {
		nonce = p.NonceOverride
	}
	claims := map[string]any{
		"iss": p.URL, "aud": p.ClientID, "nonce": nonce,
		"iat": time.Now().Unix(), "exp": time.Now().Add(p.Expires).Unix(),
	}
	if p.Audience != nil {
		claims["aud"] = p.Audience
	}
	for k, v := range p.IDClaims {
		claims[k] = v
	}
	json.NewEncoder(w).Encode(map[string]any{
		"access_token": "at-123", "token_type": "Bearer", "id_token": p.Sign(claims),
	})
}

func (p *Provider) userinfo(w http.ResponseWriter, r *http.Request) {
	if !strings.EqualFold(r.Header.Get("Authorization"), "Bearer at-123") {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	out := map[string]any{"sub": p.IDClaims["sub"]}
	for k, v := range p.UserInfo {
		out[k] = v
	}
	json.NewEncoder(w).Encode(out)
}

// Sign builds a compact JWS for claims using the provider's current key and Alg.
func (p *Provider) Sign(claims map[string]any) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	hdr, _ := json.Marshal(map[string]string{"alg": p.Alg, "typ": "JWT", "kid": p.KID})
	body, _ := json.Marshal(claims)
	input := b64(hdr) + "." + b64(body)
	if p.Alg == "none" {
		return input + "."
	}
	sum := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, p.Key, crypto.SHA256, sum[:])
	if err != nil {
		panic(err)
	}
	return input + "." + b64(sig)
}
