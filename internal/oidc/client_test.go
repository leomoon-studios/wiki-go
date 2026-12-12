package oidc_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"wiki-go/internal/oidc"
	"wiki-go/internal/oidc/oidctest"
)

const clientID, clientSecret = "wikigo", "s3cret"

func setup(t *testing.T) (*oidctest.Provider, *oidc.Client) {
	t.Helper()
	p := oidctest.New(clientID, clientSecret)
	t.Cleanup(p.Close)
	return p, oidc.New(oidc.Config{Issuer: p.Issuer(), ClientID: clientID, ClientSecret: clientSecret, Scopes: []string{"openid"}})
}

// login runs authorize -> token and returns the raw ID token plus its nonce.
func login(t *testing.T, p *oidctest.Provider, c *oidc.Client) (*oidc.Tokens, string, error) {
	t.Helper()
	ctx := context.Background()
	verifier, challenge, _ := oidc.NewPKCE()
	authURL, err := c.AuthCodeURL(ctx, "https://wiki.test/api/oidc/callback", "st", "nonce-1", challenge)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(authURL, "code_challenge_method=S256") {
		t.Fatalf("PKCE not requested: %s", authURL)
	}
	code, _ := p.Authorize(authURL)
	tokens, err := c.Exchange(ctx, "https://wiki.test/api/oidc/callback", code, verifier)
	return tokens, "nonce-1", err
}

func TestHappyPathWithUserinfoMerge(t *testing.T) {
	p, c := setup(t)
	p.UserInfo = map[string]any{"preferred_username": "alice", "groups": []any{"wiki-admins"}}
	tokens, nonce, err := login(t, p, c)
	if err != nil {
		t.Fatal(err)
	}
	id, err := c.VerifyIDToken(context.Background(), tokens.IDToken, nonce)
	if err != nil {
		t.Fatal(err)
	}
	info, err := c.UserInfo(context.Background(), tokens.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := oidc.MergeClaims(id, info)
	if err != nil {
		t.Fatal(err)
	}
	if u, _ := oidc.Username(claims, "preferred_username"); u != "alice" {
		t.Fatalf("username = %q", u)
	}
	if g := oidc.Groups(claims, "groups"); len(g) != 1 || g[0] != "wiki-admins" {
		t.Fatalf("groups = %v", g)
	}
}

func TestEndSessionURL(t *testing.T) {
	p, c := setup(t)
	if u, err := c.EndSessionURL(context.Background(), "tok", "https://wiki.test/login"); err != nil || u != "" {
		t.Fatalf("provider without end_session_endpoint: %q, %v", u, err)
	}
	p.EndSession = true
	fresh := oidc.New(oidc.Config{Issuer: p.Issuer(), ClientID: clientID})
	u, err := fresh.EndSessionURL(context.Background(), "tok", "https://wiki.test/login")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"/logout?", "id_token_hint=tok", "client_id=wikigo", "post_logout_redirect_uri=https%3A%2F%2Fwiki.test%2Flogin"} {
		if !strings.Contains(u, want) {
			t.Errorf("%q missing %q", u, want)
		}
	}
}

func TestExchangeRejectsBadVerifierAndSecret(t *testing.T) {
	p, c := setup(t)
	ctx := context.Background()
	_, challenge, _ := oidc.NewPKCE()
	authURL, _ := c.AuthCodeURL(ctx, "https://wiki.test/cb", "st", "n", challenge)
	code, _ := p.Authorize(authURL)
	if _, err := c.Exchange(ctx, "https://wiki.test/cb", code, "wrong-verifier"); err == nil {
		t.Fatal("exchange succeeded with wrong PKCE verifier")
	}

	bad := oidc.New(oidc.Config{Issuer: p.Issuer(), ClientID: clientID, ClientSecret: "nope"})
	verifier, challenge, _ := oidc.NewPKCE()
	authURL, _ = bad.AuthCodeURL(ctx, "https://wiki.test/cb", "st", "n", challenge)
	code, _ = p.Authorize(authURL)
	if _, err := bad.Exchange(ctx, "https://wiki.test/cb", code, verifier); err == nil {
		t.Fatal("exchange succeeded with wrong client secret")
	}
}

func TestVerifyIDTokenRejections(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(p *oidctest.Provider)
		nonce  string
	}{
		{"wrong nonce", func(p *oidctest.Provider) { p.NonceOverride = "other" }, "nonce-1"},
		{"expired", func(p *oidctest.Provider) { p.Expires = -time.Hour }, "nonce-1"},
		{"wrong audience", func(p *oidctest.Provider) { p.Audience = "someone-else" }, "nonce-1"},
		{"audience list without client", func(p *oidctest.Provider) { p.Audience = []string{"a", "b"} }, "nonce-1"},
		{"wrong issuer", func(p *oidctest.Provider) { p.IDClaims["iss"] = "https://evil.example" }, "nonce-1"},
		{"alg none", func(p *oidctest.Provider) { p.Alg = "none" }, "nonce-1"},
		{"alg HS256", func(p *oidctest.Provider) { p.Alg = "HS256" }, "nonce-1"},
		{"no subject", func(p *oidctest.Provider) { p.IDClaims["sub"] = "" }, "nonce-1"},
		{"empty expected nonce", func(p *oidctest.Provider) {}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p, c := setup(t)
			tc.mutate(p)
			tokens, _, err := login(t, p, c)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := c.VerifyIDToken(context.Background(), tokens.IDToken, tc.nonce); err == nil {
				t.Fatal("token was accepted")
			}
		})
	}
}

func TestVerifyIDTokenRejectsTamperingAndForeignKey(t *testing.T) {
	p, c := setup(t)
	tokens, nonce, _ := login(t, p, c)
	parts := strings.Split(tokens.IDToken, ".")

	// Payload swapped for another subject but original signature kept.
	forged := p.Sign(map[string]any{"iss": p.Issuer(), "aud": clientID, "sub": "admin", "nonce": nonce, "exp": time.Now().Add(time.Hour).Unix()})
	fp := strings.Split(forged, ".")
	if _, err := c.VerifyIDToken(context.Background(), parts[0]+"."+fp[1]+"."+parts[2], nonce); err == nil {
		t.Fatal("tampered payload accepted")
	}

	// Signed by a key the provider does not publish.
	other, _ := setup(t)
	other.KID = p.KID
	foreign := other.Sign(map[string]any{"iss": p.Issuer(), "aud": clientID, "sub": "x", "nonce": nonce, "exp": time.Now().Add(time.Hour).Unix()})
	if _, err := c.VerifyIDToken(context.Background(), foreign, nonce); err == nil {
		t.Fatal("token signed by foreign key accepted")
	}
}

func TestKeyRotationRefetchesJWKS(t *testing.T) {
	p, c := setup(t)
	tokens, nonce, _ := login(t, p, c)
	if _, err := c.VerifyIDToken(context.Background(), tokens.IDToken, nonce); err != nil {
		t.Fatal(err)
	}
	// The provider rotates to a new key id. Within the one-minute reload
	// throttle the unknown kid must not trigger unbounded refetching, but a
	// brand new client (fresh cache) must pick the new key up.
	p.Rotate("k2")
	tokens, nonce, _ = login(t, p, c)
	fresh := oidc.New(oidc.Config{Issuer: p.Issuer(), ClientID: clientID, ClientSecret: clientSecret})
	if _, err := fresh.VerifyIDToken(context.Background(), tokens.IDToken, nonce); err != nil {
		t.Fatalf("rotated key not accepted by fresh client: %v", err)
	}
}

func TestIssuerMismatchInDiscovery(t *testing.T) {
	p, _ := setup(t)
	c := oidc.New(oidc.Config{Issuer: p.Issuer() + "/other", ClientID: clientID})
	if _, err := c.AuthCodeURL(context.Background(), "https://x/cb", "s", "n", "c"); err == nil {
		t.Fatal("discovery with mismatched issuer accepted")
	}
}

func TestMergeClaimsRejectsSubjectMismatch(t *testing.T) {
	if _, err := oidc.MergeClaims(map[string]any{"sub": "a"}, map[string]any{"sub": "b", "groups": []any{"admins"}}); err == nil {
		t.Fatal("userinfo for a different subject was merged")
	}
	got, err := oidc.MergeClaims(map[string]any{"sub": "a", "email": "id@x"}, map[string]any{"sub": "a", "email": "ui@x", "name": "N"})
	if err != nil || got["email"] != "id@x" || got["name"] != "N" {
		t.Fatalf("merge = %v, %v (ID token must win, userinfo fills gaps)", got, err)
	}
}

func TestClaimHelpers(t *testing.T) {
	if u, ok := oidc.Username(map[string]any{"email": "a@b.c", "sub": "1"}, "preferred_username"); !ok || u != "a@b.c" {
		t.Fatalf("fallback to email failed: %q", u)
	}
	if _, ok := oidc.Username(map[string]any{"preferred_username": "bad\nname"}, "preferred_username"); ok {
		t.Fatal("control characters accepted")
	}
	if _, ok := oidc.Username(map[string]any{"preferred_username": strings.Repeat("a", 500)}, ""); ok {
		t.Fatal("over-long username accepted")
	}

	if g := oidc.Groups(map[string]any{"groups": "solo"}, "groups"); len(g) != 1 || g[0] != "solo" {
		t.Fatalf("string groups claim = %v", g)
	}
}
