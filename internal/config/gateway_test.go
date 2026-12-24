package config

import (
	"os"
	"strings"
	"testing"
)

func clearCreds(t *testing.T) {
	t.Helper()
	t.Setenv("GIGACHAT_CREDENTIALS", "")
	t.Setenv("GIGACHAT_CLIENT_ID", "")
	t.Setenv("GIGACHAT_CLIENT_SECRET", "")
	t.Setenv("GIGACHAT_STATIC_TOKEN", "")
}

func TestLoadAutoSelectsGatewayWithoutCredentials(t *testing.T) {
	clearCreds(t)
	t.Setenv("GIGAPROXY_UPSTREAM", "")
	t.Setenv("GIGAPROXY_GATEWAY_STATE", t.TempDir())

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Mode != "gateway" || !cfg.GatewayEnabled() {
		t.Fatalf("mode = %q", cfg.Mode)
	}
	if cfg.UpstreamAuthMode() != "install-token" {
		t.Fatalf("auth mode = %q", cfg.UpstreamAuthMode())
	}
	if cfg.DefaultModel != DefaultGatewayModel {
		t.Fatalf("gateway default model = %q", cfg.DefaultModel)
	}
	if !strings.HasSuffix(cfg.BaseURL, "/gigachat") || !strings.HasPrefix(cfg.BaseURL, "https://") {
		t.Fatalf("base url = %q", cfg.BaseURL)
	}
	if len(cfg.GatewayBases) < 2 || cfg.GatewayBases[0] != DefaultGatewayURL {
		t.Fatalf("gateway bases = %#v", cfg.GatewayBases)
	}
	if cfg.UserAgent != "GigaChat-MultiTool" {
		t.Fatalf("gateway user agent = %q", cfg.UserAgent)
	}
}

func TestLoadGatewayKeepsExplicitModelAndUserAgent(t *testing.T) {
	clearCreds(t)
	t.Setenv("GIGAPROXY_GATEWAY_STATE", t.TempDir())
	t.Setenv("GIGAPROXY_DEFAULT_MODEL", "GigaChat-3.5-432B-A28B")
	t.Setenv("GIGACHAT_USER_AGENT", "custom-agent")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.DefaultModel != "GigaChat-3.5-432B-A28B" || cfg.UserAgent != "custom-agent" {
		t.Fatalf("overrides lost: %q / %q", cfg.DefaultModel, cfg.UserAgent)
	}
}

func TestLoadDirectStillRequiresCredentials(t *testing.T) {
	clearCreds(t)
	t.Setenv("GIGAPROXY_UPSTREAM", "direct")
	if _, err := Load(); err == nil {
		t.Fatal("direct without credentials must fail")
	}
}

func TestLoadStaticWinsAuto(t *testing.T) {
	clearCreds(t)
	t.Setenv("GIGACHAT_STATIC_TOKEN", "tok")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Mode != "static" {
		t.Fatalf("mode = %q", cfg.Mode)
	}
}

func TestLoadGatewayStateOffDisablesPersistence(t *testing.T) {
	clearCreds(t)
	t.Setenv("GIGAPROXY_GATEWAY_STATE", "off")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.GatewayState != "" {
		t.Fatalf("state dir = %q", cfg.GatewayState)
	}
}

func TestLoadRejectsUnknownMode(t *testing.T) {
	clearCreds(t)
	t.Setenv("GIGAPROXY_UPSTREAM", "carrier-pigeon")
	if _, err := Load(); err == nil {
		t.Fatal("unknown mode must fail")
	}
}

func TestLoadDisableGatewayFallsBackToDirect(t *testing.T) {
	clearCreds(t)
	t.Setenv("GIGAPROXY_DISABLE_GATEWAY", "1")
	t.Setenv("GIGACHAT_CREDENTIALS", "aWQ6c2VjcmV0")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Mode != "direct" {
		t.Fatalf("mode = %q", cfg.Mode)
	}
}

func TestLoadGatewayRequestLimit(t *testing.T) {
	clearCreds(t)
	t.Setenv("GIGAFREE_REQUEST_LIMIT", "500")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.RequestLimit != 500 {
		t.Fatalf("request limit = %d, want 500", cfg.RequestLimit)
	}
}

func TestGatewayStateDefaultIsUnderConfigDir(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	got := defaultGatewayState()
	if !strings.HasPrefix(got, dir) || !strings.HasSuffix(got, "gateway") {
		t.Fatalf("state dir = %q", got)
	}
	if _, err := os.Stat(got); err == nil {
		t.Fatal("state dir should be created lazily")
	}
}
