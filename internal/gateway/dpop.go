// Package gateway implements the MultiTool install-token gateway protocol.
//
// The desktop app never holds a Sber credential. It registers a per-install
// token against the vendor gateway (POST /register/v2, signed with a DPoP
// ES256 proof over a machine hash), stores the token, and sends GigaChat
// traffic to {gateway}/gigachat/... with that token. This package reproduces
// that handshake so GigaFree can use the same route without any user-supplied key.
package gateway

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// jwk is the public half of the install proof key.
type jwk struct {
	Kty string `json:"kty"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
	D   string `json:"d,omitempty"`
}

type keypair struct {
	priv *ecdsa.PrivateKey
}

func newKeypair() (*keypair, error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	return &keypair{priv: priv}, nil
}

func (k *keypair) publicJWK() jwk {
	return jwk{
		Kty: "EC",
		Crv: "P-256",
		X:   b64(k.priv.PublicKey.X.Bytes()),
		Y:   b64(k.priv.PublicKey.Y.Bytes()),
	}
}

func (k *keypair) privateJWK() jwk {
	pub := k.publicJWK()
	pub.D = b64(k.priv.D.Bytes())
	return pub
}

// loadOrCreateKeypair reads a persisted private JWK, generating one on first
// run. The key is written with mode 0600; it is the only long-lived identity
// the gateway ties the install to.
func loadOrCreateKeypair(path string) (*keypair, error) {
	if raw, err := os.ReadFile(path); err == nil {
		k, err := keypairFromJWK(raw)
		if err == nil {
			return k, nil
		}
		// A corrupt key would otherwise wedge every start; replace it.
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("gateway: read install key: %w", err)
	}
	k, err := newKeypair()
	if err != nil {
		return nil, fmt.Errorf("gateway: generate install key: %w", err)
	}
	raw, err := json.Marshal(k.privateJWK())
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		return nil, fmt.Errorf("gateway: persist install key: %w", err)
	}
	return k, nil
}

func keypairFromJWK(raw []byte) (*keypair, error) {
	var in jwk
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	if in.Kty != "EC" || in.Crv != "P-256" || in.D == "" {
		return nil, errors.New("gateway: install key is not a P-256 private JWK")
	}
	d, err := unb64(in.D)
	if err != nil {
		return nil, err
	}
	x, err := unb64(in.X)
	if err != nil {
		return nil, err
	}
	y, err := unb64(in.Y)
	if err != nil {
		return nil, err
	}
	priv := &ecdsa.PrivateKey{
		PublicKey: ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)},
		D:         new(big.Int).SetBytes(d),
	}
	return &keypair{priv: priv}, nil
}

// proof builds a DPoP JWT: ES256 over header.claims, with the public JWK in
// the header and sha256(binding) in the ath claim. This mirrors the app's
// createDpopProof exactly (ieee-p1363 signature: raw r||s, not ASN.1).
func (k *keypair) proof(method, url, binding string, iat time.Time) (string, error) {
	header, err := json.Marshal(map[string]interface{}{
		"typ": "dpop+jwt",
		"alg": "ES256",
		"jwk": k.publicJWK(),
	})
	if err != nil {
		return "", err
	}
	ath := sha256.Sum256([]byte(binding))
	claims, err := json.Marshal(map[string]interface{}{
		"htm": method,
		"htu": url,
		"iat": iat.Unix(),
		"jti": newUUID(),
		"ath": b64(ath[:]),
	})
	if err != nil {
		return "", err
	}
	signing := b64(header) + "." + b64(claims)
	digest := sha256.Sum256([]byte(signing))
	r, s, err := ecdsa.Sign(rand.Reader, k.priv, digest[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return signing + "." + b64(sig), nil
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func unb64(s string) ([]byte, error) {
	if b, err := base64.RawURLEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.URLEncoding.DecodeString(strings.TrimRight(s, "="))
}

func sha256Sum(b []byte) []byte {
	s := sha256.Sum256(b)
	return s[:]
}

func splitToken(t string) []string {
	var out []string
	start := 0
	for i := 0; i < len(t); i++ {
		if t[i] == '.' {
			out = append(out, t[start:i])
			start = i + 1
		}
	}
	return append(out, t[start:])
}
