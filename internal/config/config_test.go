package config

import (
	"strings"
	"testing"
)

func TestGenerateTokenIsRandomAndPrefixed(t *testing.T) {
	a, err := generateToken()
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	b, err := generateToken()
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if !strings.HasPrefix(a, TokenPrefix) {
		t.Fatalf("token must carry the %q prefix, got %q", TokenPrefix, a)
	}
	if len(a) < 40 {
		t.Fatalf("token too short: %d chars", len(a))
	}
	if a == b {
		t.Fatalf("two generated tokens must differ")
	}
}

func TestLoadGeneratesKeyWhenNoneConfigured(t *testing.T) {
	t.Setenv("GIGACHAT_CLIENT_ID", "id")
	t.Setenv("GIGACHAT_CLIENT_SECRET", "secret")
	t.Setenv("GIGAPROXY_API_KEY", "")
	t.Setenv("GIGAPROXY_API_KEYS", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(cfg.APIKeys) != 1 {
		t.Fatalf("expected exactly one generated key, got %d", len(cfg.APIKeys))
	}
	if cfg.GeneratedKey == "" || cfg.GeneratedKey != cfg.APIKeys[0] {
		t.Fatalf("generated key must be recorded")
	}
	if cfg.AuthDisabled() {
		t.Fatalf("auth must never be disabled")
	}
	if !cfg.ValidKey(cfg.GeneratedKey) {
		t.Fatalf("generated key must be accepted")
	}
	if cfg.ValidKey("wrong") {
		t.Fatalf("foreign key must be rejected")
	}
	if cfg.BasicAuth() == "" {
		t.Fatalf("basic auth must be set")
	}
}

func TestLoadKeepsConfiguredKeys(t *testing.T) {
	t.Setenv("GIGACHAT_CREDENTIALS", "aWQ6c2VjcmV0")
	t.Setenv("GIGAPROXY_API_KEYS", "one, two")
	t.Setenv("GIGAPROXY_API_KEY", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.GeneratedKey != "" {
		t.Fatalf("no key must be generated when keys are configured")
	}
	if len(cfg.APIKeys) != 2 || !cfg.ValidKey("two") {
		t.Fatalf("configured keys not parsed: %#v", cfg.APIKeys)
	}
	if cfg.ClientID != "id" || cfg.ClientSecret != "secret" {
		t.Fatalf("credentials not decoded: %q/%q", cfg.ClientID, cfg.ClientSecret)
	}
}

func TestLoadRequiresCredentials(t *testing.T) {
	t.Setenv("GIGAPROXY_UPSTREAM", "direct")
	t.Setenv("GIGACHAT_CREDENTIALS", "")
	t.Setenv("GIGACHAT_CLIENT_ID", "")
	t.Setenv("GIGACHAT_CLIENT_SECRET", "")
	if _, err := Load(); err == nil {
		t.Fatalf("expected an error without GigaChat credentials")
	}
}
