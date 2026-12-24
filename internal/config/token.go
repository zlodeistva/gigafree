package config

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
)

// TokenPrefix marks an auto-generated GigaFree access token.
const TokenPrefix = "sk-"

// generateToken returns a cryptographically random ephemeral bearer token.
func generateToken() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("config: generate token: %w", err)
	}
	return TokenPrefix + base64.RawURLEncoding.EncodeToString(raw[:]), nil
}
