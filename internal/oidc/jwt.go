package oidc

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
)

// jwk is the subset of a JSON Web Key needed to verify RSA and EC signatures.
type jwk struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	Alg string `json:"alg"`
	N   string `json:"n"`
	E   string `json:"e"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

type jwtHeader struct {
	Alg string `json:"alg"`
	Kid string `json:"kid"`
}

func b64(s string) ([]byte, error) { return base64.RawURLEncoding.DecodeString(s) }

// publicKey converts the JWK into an RSA or ECDSA public key.
func (k jwk) publicKey() (crypto.PublicKey, error) {
	switch k.Kty {
	case "RSA":
		n, err := b64(k.N)
		if err != nil {
			return nil, err
		}
		e, err := b64(k.E)
		if err != nil {
			return nil, err
		}
		if len(n) < 256 { // reject RSA keys smaller than 2048 bits
			return nil, errors.New("RSA key too small")
		}
		exp := new(big.Int).SetBytes(e)
		if !exp.IsInt64() || exp.Int64() < 3 || exp.Int64() > 1<<31-1 {
			return nil, errors.New("invalid RSA exponent")
		}
		return &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(exp.Int64())}, nil
	case "EC":
		var curve elliptic.Curve
		switch k.Crv {
		case "P-256":
			curve = elliptic.P256()
		case "P-384":
			curve = elliptic.P384()
		case "P-521":
			curve = elliptic.P521()
		default:
			return nil, fmt.Errorf("unsupported curve %q", k.Crv)
		}
		x, err := b64(k.X)
		if err != nil {
			return nil, err
		}
		y, err := b64(k.Y)
		if err != nil {
			return nil, err
		}
		pub := &ecdsa.PublicKey{Curve: curve, X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}
		if !curve.IsOnCurve(pub.X, pub.Y) {
			return nil, errors.New("EC point is not on curve")
		}
		return pub, nil
	}
	return nil, fmt.Errorf("unsupported key type %q", k.Kty)
}

// splitJWT parses a compact JWS into its header, raw payload, signing input and signature.
func splitJWT(raw string) (hdr jwtHeader, payload []byte, signingInput string, sig []byte, err error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return hdr, nil, "", nil, errors.New("malformed JWT")
	}
	h, err := b64(parts[0])
	if err != nil {
		return hdr, nil, "", nil, errors.New("malformed JWT header")
	}
	if err := json.Unmarshal(h, &hdr); err != nil {
		return hdr, nil, "", nil, errors.New("malformed JWT header")
	}
	if payload, err = b64(parts[1]); err != nil {
		return hdr, nil, "", nil, errors.New("malformed JWT payload")
	}
	if sig, err = b64(parts[2]); err != nil {
		return hdr, nil, "", nil, errors.New("malformed JWT signature")
	}
	return hdr, payload, parts[0] + "." + parts[1], sig, nil
}

// verifySignature checks the JWS signature. Only asymmetric algorithms are
// accepted: "none" and HMAC algorithms are rejected so a token can never be
// validated with a key an attacker chose or knows.
func verifySignature(alg string, key crypto.PublicKey, signingInput string, sig []byte) error {
	switch alg {
	case "RS256", "RS384", "RS512", "PS256", "PS384", "PS512":
		pub, ok := key.(*rsa.PublicKey)
		if !ok {
			return errors.New("key type does not match algorithm")
		}
		h, hash := hashFor(alg[2:])
		if h == nil {
			return errors.New("unsupported algorithm")
		}
		h.Write([]byte(signingInput))
		if strings.HasPrefix(alg, "PS") {
			return rsa.VerifyPSS(pub, hash, h.Sum(nil), sig, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash})
		}
		return rsa.VerifyPKCS1v15(pub, hash, h.Sum(nil), sig)
	case "ES256", "ES384", "ES512":
		pub, ok := key.(*ecdsa.PublicKey)
		if !ok {
			return errors.New("key type does not match algorithm")
		}
		h, _ := hashFor(alg[2:])
		want := map[string]string{"ES256": "P-256", "ES384": "P-384", "ES512": "P-521"}[alg]
		if pub.Curve.Params().Name != want {
			return errors.New("curve does not match algorithm")
		}
		size := (pub.Curve.Params().BitSize + 7) / 8
		if len(sig) != 2*size {
			return errors.New("invalid ECDSA signature length")
		}
		h.Write([]byte(signingInput))
		r := new(big.Int).SetBytes(sig[:size])
		s := new(big.Int).SetBytes(sig[size:])
		if !ecdsa.Verify(pub, h.Sum(nil), r, s) {
			return errors.New("invalid signature")
		}
		return nil
	}
	return fmt.Errorf("unsupported signing algorithm %q", alg)
}

type hasher interface {
	Write([]byte) (int, error)
	Sum([]byte) []byte
}

func hashFor(bits string) (hasher, crypto.Hash) {
	switch bits {
	case "256":
		return sha256.New(), crypto.SHA256
	case "384":
		return sha512.New384(), crypto.SHA384
	case "512":
		return sha512.New(), crypto.SHA512
	}
	return nil, 0
}
