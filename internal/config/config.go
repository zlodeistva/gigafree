// Package config reads GigaFree settings from the environment.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gigafree/internal/gateway"
	"gigafree/internal/openai"
)

const (
	// DefaultBaseURL is the GigaChat API root observed in the MultiTool bundle.
	DefaultBaseURL = "https://gigachat.sberdevices.ru/v1"
	// DefaultOAuthURL is Sber's OAuth token endpoint.
	DefaultOAuthURL = "https://ngw.devices.sberbank.ru:9443/api/v2/oauth"
	// DefaultModel is the model GigaFree uses when the client sends none.
	DefaultModel = openai.ModelGigaChat4
	// DefaultGatewayModel is the default model in gateway mode.
	DefaultGatewayModel = openai.ModelGigaChat4
	// DefaultGatewayURL is the vendor gateway the desktop app uses.
	DefaultGatewayURL = "https://gw.gigatool.app"
	// DefaultGatewayPeers are the app's fallback gateways.
	DefaultGatewayPeers = "https://gw2.gigatool.app,https://gw3.multitool.works,https://gw4.multitool.works"
	// DefaultUserAgent is the User-Agent GigaFree sends when not using the gateway.
	DefaultUserAgent = "GigaFree"
)

// Config holds the runtime configuration of the proxy.
type Config struct {
	Addr               string
	BaseURL            string
	OAuthURL           string
	ClientID           string
	ClientSecret       string
	Scope              string
	UserAgent          string
	APIKeys            []string
	CAFile             string
	InsecureSkipVerify bool
	DefaultModel       string
	RequestTimeout     time.Duration
	UploadTimeout      time.Duration
	MaxBodyBytes       int64
	Debug              bool
	InlineImages       bool
	// StaticToken, when set, is used verbatim as the upstream bearer instead of
	// running the OAuth client-credentials exchange. This is how a brokered
	// gateway deployment (or a pre-minted token) is configured.
	StaticToken string
	// ExtraHeaders are added to every upstream request. Keys are header names.
	ExtraHeaders map[string]string
	// GeneratedKey is the ephemeral access token GigaFree minted for this run
	// when no key was configured. It is empty when keys came from the environment.
	GeneratedKey string
	// Mode is "direct", "static" or "gateway". Gateway means the vendor
	// gateway and its self-registered install token; no Sber key is needed.
	Mode string
	// GatewayBases are the gateway hosts in failover order.
	GatewayBases []string
	// GatewayState is the directory holding the install identity. Empty means
	// no persistence.
	GatewayState string
	// GatewayVersion is reported to the gateway as the client version.
	GatewayVersion string
	// RequestLimit is the maximum number of requests allowed before auto-rotating
	// the machine identity and acquiring a fresh token. 0 means auto/unlimited.
	RequestLimit int
}

// Load builds a Config from environment variables and validates it. A .env
// file (see loadDotEnv) is loaded first; real environment variables win.
func Load() (*Config, error) {
	if err := loadDotEnv(); err != nil {
		return nil, err
	}
	cfg := &Config{
		Addr:           envDual("GIGAFREE_ADDR", "GIGAPROXY_ADDR", ":8080"),
		BaseURL:        strings.TrimRight(env("GIGACHAT_BASE_URL", DefaultBaseURL), "/"),
		OAuthURL:       env("GIGACHAT_OAUTH_URL", DefaultOAuthURL),
		Scope:          env("GIGACHAT_SCOPE", "GIGACHAT_API_PERS"),
		UserAgent:      strings.TrimSpace(os.Getenv("GIGACHAT_USER_AGENT")),
		CAFile:         os.Getenv("GIGACHAT_CA_FILE"),
		DefaultModel:   envDual("GIGAFREE_DEFAULT_MODEL", "GIGAPROXY_DEFAULT_MODEL", DefaultModel),
		RequestTimeout: durationEnvDual("GIGAFREE_REQUEST_TIMEOUT", "GIGAPROXY_REQUEST_TIMEOUT", 5*time.Minute),
		UploadTimeout:  durationEnvDual("GIGAFREE_UPLOAD_TIMEOUT", "GIGAPROXY_UPLOAD_TIMEOUT", 90*time.Second),
		MaxBodyBytes:   int64EnvDual("GIGAFREE_MAX_BODY_BYTES", "GIGAPROXY_MAX_BODY_BYTES", 32<<20),
		Debug:          boolEnvDual("GIGAFREE_DEBUG", "GIGAPROXY_DEBUG"),
	}
	cfg.InsecureSkipVerify = boolEnv("GIGACHAT_INSECURE_SKIP_VERIFY")
	cfg.InlineImages = true
	if v, ok := lookupEnvDual("GIGAFREE_INLINE_IMAGES", "GIGAPROXY_INLINE_IMAGES"); ok {
		b, err := strconv.ParseBool(strings.TrimSpace(v))
		cfg.InlineImages = err != nil || b
	}

	cfg.StaticToken = strings.TrimSpace(os.Getenv("GIGACHAT_STATIC_TOKEN"))
	cfg.ExtraHeaders = parseHeaders(os.Getenv("GIGACHAT_EXTRA_HEADERS"))

	creds := strings.TrimSpace(os.Getenv("GIGACHAT_CREDENTIALS"))
	if creds == "" && cfg.StaticToken == "" {
		id := strings.TrimSpace(os.Getenv("GIGACHAT_CLIENT_ID"))
		secret := strings.TrimSpace(os.Getenv("GIGACHAT_CLIENT_SECRET"))
		if id != "" && secret != "" {
			creds = base64.StdEncoding.EncodeToString([]byte(id + ":" + secret))
		}
	}
	if creds != "" {
		if raw, err := base64.StdEncoding.DecodeString(creds); err == nil {
			parts := strings.SplitN(string(raw), ":", 2)
			if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
				return nil, errors.New("config: GIGACHAT_CREDENTIALS must decode to client_id:client_secret")
			}
			cfg.ClientID, cfg.ClientSecret = parts[0], parts[1]
		} else {
			parts := strings.SplitN(creds, ":", 2)
			if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
				return nil, errors.New("config: GIGACHAT_CREDENTIALS is neither base64 nor client_id:client_secret")
			}
			cfg.ClientID, cfg.ClientSecret = parts[0], parts[1]
		}
	}

	// Pick the upstream. Auto prefers a static token, then the vendor gateway
	// (no credentials needed), then direct OAuth.
	mode := strings.ToLower(envDual("GIGAFREE_UPSTREAM", "GIGAPROXY_UPSTREAM", "auto"))
	switch mode {
	case "", "auto":
		switch {
		case cfg.StaticToken != "":
			mode = "static"
		case creds != "":
			mode = "direct"
		default:
			mode = "gateway"
		}
	case "direct", "static", "gateway":
	default:
		return nil, fmt.Errorf("config: upstream must be auto, direct, static or gateway, got %q", mode)
	}
	if raw := strings.TrimSpace(getEnvDual("GIGAFREE_DISABLE_GATEWAY", "GIGAPROXY_DISABLE_GATEWAY")); raw != "" {
		if b, err := strconv.ParseBool(raw); err == nil && b && mode == "gateway" {
			mode = "direct"
		}
	}
	switch mode {
	case "direct":
		if creds == "" {
			return nil, errors.New("config: direct mode needs GIGACHAT_CREDENTIALS (base64 client_id:client_secret) or GIGACHAT_CLIENT_ID/GIGACHAT_CLIENT_SECRET")
		}
	case "static":
		if cfg.StaticToken == "" {
			return nil, errors.New("config: static mode needs GIGACHAT_STATIC_TOKEN")
		}
	case "gateway":
		cfg.GatewayVersion = envDual("GIGAFREE_GATEWAY_VERSION", "GIGAPROXY_GATEWAY_VERSION", gateway.DefaultVersion)
		if limitStr := envDual("GIGAFREE_REQUEST_LIMIT", "GIGAPROXY_REQUEST_LIMIT", ""); limitStr != "" {
			if v, err := strconv.Atoi(limitStr); err == nil && v > 0 {
				cfg.RequestLimit = v
			}
		}
		cfg.GatewayBases = splitList(envDual("GIGAFREE_GATEWAY_URL", "GIGAPROXY_GATEWAY_URL", gateway.DefaultURL()))
		for _, peer := range splitList(envDual("GIGAFREE_GATEWAY_PEERS", "GIGAPROXY_GATEWAY_PEERS", gateway.DefaultPeers())) {
			if !contains(cfg.GatewayBases, peer) {
				cfg.GatewayBases = append(cfg.GatewayBases, peer)
			}
		}
		state := strings.TrimSpace(getEnvDual("GIGAFREE_GATEWAY_STATE", "GIGAPROXY_GATEWAY_STATE"))
		switch strings.ToLower(state) {
		case "off":
		case "":
			cfg.GatewayState = defaultGatewayState()
		default:
			cfg.GatewayState = state
		}
		cfg.BaseURL = strings.TrimRight(cfg.GatewayBases[0], "/") + "/gigachat"
		// The gateway admits only app-shaped requests; the app identifies
		// itself with this User-Agent on GigaChat calls.
		if cfg.UserAgent == "" {
			cfg.UserAgent = gateway.ChatUserAgent
		}
		if !isSetDual("GIGAFREE_DEFAULT_MODEL", "GIGAPROXY_DEFAULT_MODEL") {
			cfg.DefaultModel = DefaultGatewayModel
		}
	}
	if cfg.UserAgent == "" {
		cfg.UserAgent = DefaultUserAgent
	}
	cfg.Mode = mode
	if creds == "" && mode == "gateway" {
		cfg.ClientID, cfg.ClientSecret = "", ""
	}

	keysRaw := getEnvDual("GIGAFREE_API_KEYS", "GIGAPROXY_API_KEYS")
	for _, key := range strings.Split(keysRaw, ",") {
		if key = strings.TrimSpace(key); key != "" {
			cfg.APIKeys = append(cfg.APIKeys, key)
		}
	}
	if len(cfg.APIKeys) == 0 {
		if key := strings.TrimSpace(getEnvDual("GIGAFREE_API_KEY", "GIGAPROXY_API_KEY")); key != "" {
			cfg.APIKeys = []string{key}
		}
	}
	// Without configured keys the proxy mints an ephemeral access token for
	// this run so the API is never left open. It is not persisted to disk.
	if len(cfg.APIKeys) == 0 {
		token, err := generateToken()
		if err != nil {
			return nil, err
		}
		cfg.APIKeys = []string{token}
		cfg.GeneratedKey = token
	}
	return cfg, nil
}

// UpstreamAuthMode names how GigaFree authenticates to its upstream.
func (c *Config) UpstreamAuthMode() string {
	switch c.Mode {
	case "gateway":
		return "install-token"
	case "static":
		return "static-bearer"
	}
	return "oauth"
}

// GatewayEnabled reports whether the vendor gateway route is in use.
func (c *Config) GatewayEnabled() bool { return c.Mode == "gateway" }

func splitList(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, strings.TrimRight(part, "/"))
		}
	}
	return out
}

func contains(list []string, v string) bool {
	for _, item := range list {
		if item == v {
			return true
		}
	}
	return false
}

func defaultGatewayState() string {
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		free := filepath.Join(dir, "gigafree", "gateway")
		proxy := filepath.Join(dir, "gigaproxy", "gateway")
		if _, err := os.Stat(proxy); err == nil {
			if _, errFree := os.Stat(free); errFree != nil {
				return proxy
			}
		}
		return free
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		free := filepath.Join(home, ".config", "gigafree", "gateway")
		proxy := filepath.Join(home, ".config", "gigaproxy", "gateway")
		if _, err := os.Stat(proxy); err == nil {
			if _, errFree := os.Stat(free); errFree != nil {
				return proxy
			}
		}
		return free
	}
	return ""
}

// BasicAuth returns the value for the OAuth Authorization header.
func (c *Config) BasicAuth() string {
	return base64.StdEncoding.EncodeToString([]byte(c.ClientID + ":" + c.ClientSecret))
}

// AuthDisabled reports whether the proxy accepts unauthenticated clients.
// GigaFree always configures at least one key: either from the environment or
// generated at startup, so this is false unless the keys slice is emptied
// explicitly (for example by tests).
func (c *Config) AuthDisabled() bool { return len(c.APIKeys) == 0 }

// ValidKey reports whether key is an accepted proxy API key.
func (c *Config) ValidKey(key string) bool {
	if c.AuthDisabled() {
		return true
	}
	for _, k := range c.APIKeys {
		if subtleEqual(k, key) {
			return true
		}
	}
	return false
}

func env(name, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return fallback
}

func getEnvDual(primary, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(primary)); v != "" {
		return v
	}
	if v := strings.TrimSpace(os.Getenv(fallback)); v != "" {
		return v
	}
	return ""
}

func envDual(primary, fallback, def string) string {
	if v := getEnvDual(primary, fallback); v != "" {
		return v
	}
	return def
}

func lookupEnvDual(primary, fallback string) (string, bool) {
	if v, ok := os.LookupEnv(primary); ok {
		return v, true
	}
	return os.LookupEnv(fallback)
}

func isSetDual(primary, fallback string) bool {
	_, ok1 := os.LookupEnv(primary)
	_, ok2 := os.LookupEnv(fallback)
	return ok1 || ok2
}

func boolEnv(name string) bool {
	v, err := strconv.ParseBool(strings.TrimSpace(os.Getenv(name)))
	return err == nil && v
}

func boolEnvDual(primary, fallback string) bool {
	val := getEnvDual(primary, fallback)
	v, err := strconv.ParseBool(strings.TrimSpace(val))
	return err == nil && v
}

func int64EnvDual(primary, fallback string, def int64) int64 {
	val := getEnvDual(primary, fallback)
	v, err := strconv.ParseInt(strings.TrimSpace(val), 10, 64)
	if err != nil || v <= 0 {
		return def
	}
	return v
}

func durationEnvDual(primary, fallback string, def time.Duration) time.Duration {
	val := getEnvDual(primary, fallback)
	v, err := time.ParseDuration(strings.TrimSpace(val))
	if err != nil || v <= 0 {
		return def
	}
	return v
}

// String renders a redacted configuration summary for logs.
func (c *Config) String() string {
	var bld strings.Builder
	bld.WriteString("mode=" + c.Mode)
	bld.WriteString(" default_model=" + c.DefaultModel)
	if c.Mode == "gateway" {
		bld.WriteString(fmt.Sprintf(" gateways=%d", len(c.GatewayBases)))
		if c.GatewayState != "" {
			bld.WriteString(" state=" + c.GatewayState)
		} else {
			bld.WriteString(" state=ephemeral")
		}
	} else {
		bld.WriteString(" upstream=" + c.BaseURL)
	}
	if c.GeneratedKey != "" {
		bld.WriteString(" auth=auto-generated")
	} else if c.AuthDisabled() {
		bld.WriteString(" auth=disabled")
	} else {
		bld.WriteString(fmt.Sprintf(" auth=keys(%d)", len(c.APIKeys)))
	}
	return bld.String()
}
