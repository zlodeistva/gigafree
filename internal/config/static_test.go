package config

import "testing"

func TestParseHeadersNewlineAndSemicolon(t *testing.T) {
	got := parseHeaders("X-A: 1\nX-B: two")
	if got["X-A"] != "1" || got["X-B"] != "two" {
		t.Fatalf("newline form parsed as %#v", got)
	}
	got = parseHeaders("X-A: 1; X-B: two")
	if got["X-A"] != "1" || got["X-B"] != "two" {
		t.Fatalf("semicolon form parsed as %#v", got)
	}
}

func TestParseHeadersRejectsJunk(t *testing.T) {
	if got := parseHeaders(""); got != nil {
		t.Fatalf("empty input must yield nil, got %#v", got)
	}
	if got := parseHeaders("no-colon\n: empty-name\nX-Ok: v"); len(got) != 1 || got["X-Ok"] != "v" {
		t.Fatalf("junk entries must be skipped, got %#v", got)
	}
}

func TestLoadStaticTokenSkipsOAuth(t *testing.T) {
	t.Setenv("GIGACHAT_STATIC_TOKEN", "gw-install-token")
	t.Setenv("GIGACHAT_CREDENTIALS", "")
	t.Setenv("GIGACHAT_CLIENT_ID", "")
	t.Setenv("GIGACHAT_CLIENT_SECRET", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.StaticToken != "gw-install-token" {
		t.Fatalf("static token = %q", cfg.StaticToken)
	}
	if cfg.UpstreamAuthMode() != "static-bearer" {
		t.Fatalf("auth mode = %q", cfg.UpstreamAuthMode())
	}
	if cfg.ClientID != "" || cfg.ClientSecret != "" {
		t.Fatalf("OAuth credentials must stay empty in static mode")
	}
	// The proxy still mints its own client-facing key.
	if len(cfg.APIKeys) != 1 || cfg.GeneratedKey == "" {
		t.Fatalf("client key must still be generated: %#v", cfg.APIKeys)
	}
}

func TestLoadOAuthModeWhenNoStaticToken(t *testing.T) {
	t.Setenv("GIGACHAT_STATIC_TOKEN", "")
	t.Setenv("GIGACHAT_CREDENTIALS", "aWQ6c2VjcmV0")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.UpstreamAuthMode() != "oauth" {
		t.Fatalf("auth mode = %q", cfg.UpstreamAuthMode())
	}
}

func TestLoadReadsExtraHeaders(t *testing.T) {
	t.Setenv("GIGACHAT_STATIC_TOKEN", "tok")
	t.Setenv("GIGACHAT_EXTRA_HEADERS", "x-gigatool-version: 1.2.3\nx-multitool-referrals: 1")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(cfg.ExtraHeaders) != 2 {
		t.Fatalf("headers = %#v", cfg.ExtraHeaders)
	}
	if cfg.ExtraHeaders["x-gigatool-version"] != "1.2.3" {
		t.Fatalf("unexpected header value %#v", cfg.ExtraHeaders)
	}
}
