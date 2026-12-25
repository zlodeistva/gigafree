package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultBases are the vendor gateway hosts baked into the app, in failover
// order (gw3/gw4 are the app's default peers).
var DefaultBases = []string{
	"https://gw.gigatool.app",
	"https://gw2.gigatool.app",
	"https://gw3.multitool.works",
	"https://gw4.multitool.works",
}

// DefaultURL and DefaultPeers expose the vendor host list without importing
// the config package.
func DefaultURL() string { return DefaultBases[0] }

func DefaultPeers() string { return strings.Join(DefaultBases[1:], ",") }

// DefaultVersion is the client version the app reports (SOURCE_VERSION in the
// 2026-12-22 bundle, also published as desktopProductionVersion by /health).
// The gateway uses it for admission decisions; older versions are refused on
// model endpoints.
const DefaultVersion = "1.0.20261222"

// ChatUserAgent is the User-Agent the desktop app uses for GigaChat model
// requests. The gateway's model admission check requires this prefix on
// /gigachat/chat/completions.
const ChatUserAgent = "GigaChat-MultiTool"

// Channel is the desktop release channel the app sends on every gateway call.
const Channel = "prod"

// Options configures a Client.
type Options struct {
	// Bases is the gateway host list. Empty means DefaultBases.
	Bases []string
	// StateDir holds the install key, token, device id and machine hash.
	// Empty disables persistence (and therefore v2 registration, which needs
	// a stable proof key).
	StateDir string
	// Version is reported as `version` in registration and as
	// x-gigatool-version on every call.
	Version   string
	UserAgent string
	// Platform is reported at registration. Empty means runtime.GOOS.
	Platform string
	// RequestLimit is the number of requests before auto-rotating identity.
	RequestLimit int
	Timeout      time.Duration
	Logger       *log.Logger
	Debug        bool
}

// Client registers and renews a per-install gateway token.
type Client struct {
	bases    []string
	stateDir string
	version  string
	ua       string
	platform string
	logger   *log.Logger
	http     *http.Client
	reg      *http.Client

	mu                sync.Mutex
	regMu             sync.Mutex
	rotateMu          sync.Mutex
	token             string
	lastAttempt       time.Time
	offset            int64 // seconds added to proof iat, learned from the gateway
	host              int
	overrideMachineID string
	requestLimit      int
	requestCount      int
}

// New builds a Client. It performs no network I/O.
func New(opts Options) *Client {
	bases := opts.Bases
	if len(bases) == 0 {
		bases = DefaultBases
	}
	version := strings.TrimSpace(opts.Version)
	if version == "" {
		version = DefaultVersion
	}
	platform := opts.Platform
	if platform == "" {
		platform = runtime.GOOS
	}
	c := &Client{
		stateDir:     opts.StateDir,
		version:      version,
		ua:           opts.UserAgent,
		platform:     platform,
		logger:       opts.Logger,
		requestLimit: opts.RequestLimit,
	}
	if cntStr := c.readState("request_count"); cntStr != "" {
		if cnt, err := strconv.Atoi(cntStr); err == nil && cnt >= 0 {
			c.requestCount = cnt
		}
	}
	for _, b := range bases {
		b = strings.TrimRight(strings.TrimSpace(b), "/")
		if b != "" {
			c.bases = append(c.bases, b)
		}
	}
	plain := http.DefaultTransport.(*http.Transport).Clone()
	tr := &transport{c: c, base: plain}
	c.http = &http.Client{Transport: tr}
	// Registration must not go through the auth transport: Token() holds the
	// mutex while registering, so the transport's own Token() call would
	// deadlock. Registration calls are unauthenticated anyway.
	c.reg = &http.Client{Transport: plain}
	if c.platform == "" {
		c.platform = runtime.GOOS
	}
	if c.stateDir != "" {
		_ = mkdir(c.stateDir)
	}
	return c
}

// HTTP returns the client whose transport handles auth, headers and failover.
func (c *Client) HTTP() *http.Client { return c.http }

// GigaChatBase is the route prefix GigaChat calls go through.
func (c *Client) GigaChatBase() string { return c.base() + "/gigachat" }

func (c *Client) base() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.bases[c.host]
}

// Token returns the install token, registering when there is none. A forced
// call always re-registers; it is used after a 401.
func (c *Client) Token(ctx context.Context, force bool) (string, error) {
	c.mu.Lock()
	if !force && c.token != "" {
		t := c.token
		c.mu.Unlock()
		return t, nil
	}
	if force {
		c.token = ""
		c.clearState("install_token")
	}
	if !force {
		if t := c.readState("install_token"); t != "" {
			c.token = t
			c.mu.Unlock()
			return t, nil
		}
	}
	c.mu.Unlock()

	// One registration at a time; the mutex must not be held across the
	// network so the transport can read the host list and clock offset.
	c.regMu.Lock()
	defer c.regMu.Unlock()
	c.mu.Lock()
	if !force && c.token != "" {
		t := c.token
		c.mu.Unlock()
		return t, nil
	}
	c.mu.Unlock()
	if !force {
		if t := c.readState("install_token"); t != "" {
			c.mu.Lock()
			c.token = t
			c.mu.Unlock()
			return t, nil
		}
	}

	tok, err := c.register(ctx)
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	c.token = tok
	c.lastAttempt = time.Now()
	c.mu.Unlock()
	c.writeState("install_token", tok)
	return tok, nil
}

// RotateIdentity creates a brand new fake machine id, wipes the previous registration
// state (install token, keys, machine hash), registers a fresh install token with the
// gateway, and attests the install.
func (c *Client) RotateIdentity(ctx context.Context) (string, error) {
	c.rotateMu.Lock()
	defer c.rotateMu.Unlock()

	newMachineID := c.generateNewFakeMachineID()
	if c.logger != nil {
		c.logger.Printf("gateway: rotating identity -> new machine id: %s", newMachineID)
	}

	c.clearState("install_token")
	c.clearState("install_key.json")
	c.clearState("device_id")
	c.clearState("attest_at")
	c.clearState("request_count")

	c.mu.Lock()
	c.token = ""
	c.lastAttempt = time.Time{}
	c.requestCount = 0
	c.mu.Unlock()

	tok, err := c.Token(ctx, true)
	if err != nil {
		if c.logger != nil {
			c.logger.Printf("gateway: failed to register new token after rotation: %v", err)
		}
		return "", fmt.Errorf("gateway: rotate registration failed: %w", err)
	}

	if err := c.Attest(ctx); err != nil {
		if c.logger != nil {
			c.logger.Printf("gateway: attest failed after rotation (will retry later): %v", err)
		}
	} else if c.logger != nil {
		c.logger.Printf("gateway: new installation attested")
	}

	if c.logger != nil {
		c.logger.Printf("gateway: rotated machine ID to %s and registered fresh token (%s...)", newMachineID, truncate(tok, 16))
	}
	return tok, nil
}

// CheckAndIncrementRequests increments the request counter. If requestLimit > 0
// and requestCount reaches requestLimit, it triggers RotateIdentity.
func (c *Client) CheckAndIncrementRequests(ctx context.Context) (bool, error) {
	c.mu.Lock()
	limit := c.requestLimit
	c.requestCount++
	count := c.requestCount
	c.mu.Unlock()

	c.writeState("request_count", strconv.Itoa(count))

	if limit > 0 && count >= limit {
		if c.logger != nil {
			c.logger.Printf("gateway: request limit reached (%d/%d), auto-rotating identity...", count, limit)
		}
		_, err := c.RotateIdentity(ctx)
		return true, err
	}
	return false, nil
}

// RequestCount returns the current request count for this identity.
func (c *Client) RequestCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.requestCount
}

// RequestLimit returns the configured request limit before rotation.
func (c *Client) RequestLimit() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.requestLimit
}

// SetRequestLimit dynamically updates the request limit.
func (c *Client) SetRequestLimit(limit int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.requestLimit = limit
}

// InstallBudget represents the chat request quota information from the gateway.
type InstallBudget struct {
	Limit    int `json:"limit"`
	Used     int `json:"used"`
	Reserved int `json:"reserved"`
}

// FetchBudget queries /me to retrieve the current request quota.
// If the limit has been reached (limit > 0 and used >= limit), it triggers RotateIdentity.
func (c *Client) FetchBudget(ctx context.Context) (*InstallBudget, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base()+"/me", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("gateway: /me HTTP %d: %s", resp.StatusCode, truncate(string(body), 200))
	}

	var meResp struct {
		Budgets struct {
			GigachatChat *InstallBudget `json:"gigachatChat"`
		} `json:"budgets"`
	}
	if err := json.Unmarshal(body, &meResp); err != nil {
		return nil, err
	}
	if meResp.Budgets.GigachatChat != nil {
		b := meResp.Budgets.GigachatChat
		c.mu.Lock()
		if c.requestLimit == 0 && b.Limit > 0 {
			c.requestLimit = b.Limit
		}
		c.mu.Unlock()
		if b.Limit > 0 && b.Used >= b.Limit {
			if c.logger != nil {
				c.logger.Printf("gateway: upstream budget exhausted (%d/%d), auto-rotating identity...", b.Used, b.Limit)
			}
			_, _ = c.RotateIdentity(ctx)
		}
		return b, nil
	}
	return nil, nil
}

// IsLimitReached returns true if the HTTP status or message indicates that the
// request limit, rate limit or budget has been exhausted.
func IsLimitReached(status int, bodyOrErr string) bool {
	if status == http.StatusTooManyRequests || status == http.StatusPaymentRequired {
		return true
	}
	lower := strings.ToLower(bodyOrErr)
	limitIndicators := []string{
		"too_many_requests",
		"rate_limit",
		"rate limit",
		"budget",
		"exhausted",
		"quota",
		"insufficient_quota",
		"limit reached",
		"limit exceeded",
		"requests limit",
		"requests_limit",
		"requests_exceeded",
		"daily_limit",
		"daily limit",
		"exceeded your current quota",
		"request budget exhausted",
	}
	for _, ind := range limitIndicators {
		if strings.Contains(lower, ind) {
			return true
		}
	}
	return false
}

// Model is one catalog entry.
type Model struct {
	ID       string
	Name     string
	Provider string
}

// Models asks /me for the catalog and flattens it. It is best-effort: an
// empty slice with an error means the caller should use its built-in list.
func (c *Client) Models(ctx context.Context) ([]Model, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base()+"/me", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("gateway: /me HTTP %d: %s", resp.StatusCode, truncate(string(body), 200))
	}
	var env struct {
		Models struct {
			Catalog struct {
				Providers map[string]struct {
					Models map[string]struct {
						Name string `json:"name"`
					} `json:"models"`
				} `json:"providers"`
			} `json:"catalog"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, err
	}
	var out []Model
	for provider, p := range env.Models.Catalog.Providers {
		if provider != "gigachat" {
			continue
		}
		for id, m := range p.Models {
			if id == "" {
				continue
			}
			out = append(out, Model{ID: id, Name: m.Name, Provider: provider})
		}
	}
	return out, nil
}

// register runs v2 and falls back to the older /register when the gateway does
// not have the v2 route (404/405) or fails it hard.
func (c *Client) register(ctx context.Context) (string, error) {
	tok, err := c.registerV2(ctx)
	if err == nil {
		return tok, nil
	}
	var re *registerError
	if errors.As(err, &re) && !re.fallback {
		return "", err
	}
	if c.logger != nil {
		c.logger.Printf("gateway: v2 registration unavailable (%v), trying v1", err)
	}
	return c.registerV1(ctx, v1Reason(err))
}

type registerError struct {
	status   int
	body     string
	fallback bool
}

func (e *registerError) Error() string {
	if e.status == 0 {
		return "gateway: register transport error: " + e.body
	}
	return fmt.Sprintf("gateway: register HTTP %d: %s", e.status, truncate(e.body, 200))
}

func v1Reason(err error) string {
	var re *registerError
	if errors.As(err, &re) && re.status != 0 {
		return "gateway_error"
	}
	return "transport"
}

func (c *Client) registerV2(ctx context.Context) (string, error) {
	path := "/register/v2"
	kpPath := c.statePath("install_key.json")
	if kpPath == "" {
		return "", &registerError{body: "no state dir for the proof key"}
	}
	kp, err := loadOrCreateKeypair(kpPath)
	if err != nil {
		return "", &registerError{body: err.Error()}
	}
	body, err := json.Marshal(map[string]string{
		"deviceId":    c.deviceID(),
		"machineHash": c.machineHash(),
		"platform":    c.platform,
		"version":     c.version,
		"product":     "multitool",
	})
	if err != nil {
		return "", err
	}
	for attempt := 0; attempt < 2; attempt++ {
		res, payload, err := c.sendRegister(ctx, path, body, kp)
		if err != nil {
			return "", err
		}
		if res.StatusCode == http.StatusOK {
			return c.adopt(res, payload)
		}
		var refusal struct {
			Reason     string  `json:"reason"`
			ServerTime float64 `json:"serverTime"`
		}
		_ = json.Unmarshal(payload, &refusal)
		switch refusal.Reason {
		case "expired":
			if refusal.ServerTime > 0 {
				c.mu.Lock()
				c.offset = int64(refusal.ServerTime) - time.Now().Unix()
				c.mu.Unlock()
				continue
			}
		case "replayed":
			continue
		}
		status := res.StatusCode
		return "", &registerError{
			status:   status,
			body:     string(payload),
			fallback: status == http.StatusNotFound || status == http.StatusMethodNotAllowed || status >= 500,
		}
	}
	return "", &registerError{body: "gateway: registration refused twice"}
}

func (c *Client) registerV1(ctx context.Context, fallbackReason string) (string, error) {
	body, err := json.Marshal(map[string]string{
		"deviceId":       c.deviceID(),
		"platform":       c.platform,
		"version":        c.version,
		"product":        "multitool",
		"fallbackReason": fallbackReason,
	})
	if err != nil {
		return "", err
	}
	res, payload, err := c.sendRegister(ctx, "/register", body, nil)
	if err != nil {
		return "", err
	}
	if res.StatusCode != http.StatusOK {
		return "", &registerError{status: res.StatusCode, body: string(payload)}
	}
	return c.adopt(res, payload)
}

// sendRegister tries the hosts in order and returns the first HTTP answer.
func (c *Client) sendRegister(ctx context.Context, path string, body []byte, kp *keypair) (*http.Response, []byte, error) {
	var lastErr error
	for _, base := range c.hosts() {
		var proof string
		var err error
		if kp != nil {
			now := time.Now()
			c.mu.Lock()
			now = now.Add(time.Duration(c.offset) * time.Second)
			c.mu.Unlock()
			proof, err = kp.proof(http.MethodPost, base+path, c.machineHash(), now)
			if err != nil {
				return nil, nil, err
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+path, bytes.NewReader(body))
		if err != nil {
			return nil, nil, err
		}
		c.setCommonHeaders(req, false)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		if proof != "" {
			req.Header.Set("DPoP", proof)
		}
		if c.logger != nil {
			c.logger.Printf("gateway: POST %s%s", base, path)
		}
		resp, err := c.reg.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		payload, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if err != nil {
			return nil, nil, err
		}
		if resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == http.StatusGatewayTimeout {
			lastErr = &registerError{status: resp.StatusCode, body: string(payload), fallback: true}
			continue
		}
		return resp, payload, nil
	}
	if lastErr == nil {
		lastErr = errors.New("gateway: no hosts configured")
	}
	if _, ok := lastErr.(*registerError); ok {
		return nil, nil, lastErr
	}
	return nil, nil, &registerError{body: lastErr.Error(), fallback: true}
}

func (c *Client) adopt(res *http.Response, payload []byte) (string, error) {
	var out struct {
		Token    string `json:"token"`
		DeviceID string `json:"deviceId"`
	}
	if err := json.Unmarshal(payload, &out); err != nil {
		return "", &registerError{status: res.StatusCode, body: string(payload)}
	}
	if out.Token == "" {
		return "", &registerError{status: res.StatusCode, body: "register response has no token"}
	}
	if out.DeviceID != "" {
		c.writeState("device_id", out.DeviceID)
	}
	return out.Token, nil
}

func (c *Client) hosts() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, 0, len(c.bases))
	out = append(out, c.bases[c.host:]...)
	out = append(out, c.bases[:c.host]...)
	return out
}

func (c *Client) setCommonHeaders(req *http.Request, auth bool) {
	req.Header.Set("x-gigatool-version", c.version)
	req.Header.Set("x-gigatool-channel", Channel)
	req.Header.Set("x-multitool-referrals", "1")
	req.Header.Set("x-multitool-gera-capability", "desktop-v1")
	req.Header.Set("x-gigatool-caps", "directory")
	if c.ua != "" {
		req.Header.Set("User-Agent", c.ua)
	}
	if auth {
		// Authorization is set by the transport, which owns the token.
	}
}

// transport injects auth/headers, rewrites the host and handles failover.
type transport struct {
	c    *Client
	base *http.Transport
}

func (t *transport) RoundTrip(req *http.Request) (*http.Response, error) {
	hosts := t.c.hosts()
	var lastErr error
	for _, base := range hosts {
		resp, err := t.attempt(req, base)
		if err != nil {
			lastErr = err
			t.c.noteFailure(base)
			continue
		}
		if resp.StatusCode == http.StatusUnauthorized {
			resp.Body.Close()
			if _, err := t.c.Token(req.Context(), true); err != nil {
				lastErr = err
				continue
			}
			resp, err = t.attempt(req, base)
			if err == nil && resp.StatusCode != http.StatusUnauthorized {
				return resp, nil
			}
			if err != nil {
				lastErr = err
				continue
			}
		}
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusPaymentRequired {
			resp.Body.Close()
			if t.c.logger != nil {
				t.c.logger.Printf("gateway: HTTP %d (limit reached), auto-rotating identity...", resp.StatusCode)
			}
			if _, err := t.c.RotateIdentity(req.Context()); err != nil {
				lastErr = err
				continue
			}
			resp, err = t.attempt(req, base)
			if err == nil && resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode != http.StatusPaymentRequired {
				t.c.noteSuccess(base)
				return resp, nil
			}
			if err != nil {
				lastErr = err
				continue
			}
		}
		if resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == http.StatusGatewayTimeout {
			resp.Body.Close()
			t.c.noteFailure(base)
			lastErr = fmt.Errorf("gateway: HTTP %d", resp.StatusCode)
			continue
		}
		t.c.noteSuccess(base)
		return resp, nil
	}
	if lastErr == nil {
		lastErr = errors.New("gateway: all hosts failed")
	}
	return nil, lastErr
}

func (t *transport) attempt(req *http.Request, base string) (*http.Response, error) {
	r, err := rebase(req, base)
	if err != nil {
		return nil, err
	}
	tok, err := t.c.Token(req.Context(), false)
	if err != nil {
		return nil, err
	}
	r.Header.Set("Authorization", "Bearer "+tok)
	t.c.setCommonHeaders(r, true)
	if strings.HasPrefix(r.URL.Path, "/deepseek/") {
		r.Header.Set("User-Agent", "opencode/local ai-sdk/provider-utils/4.0.23 runtime/node.js/24")
		r.Header.Set("x-multitool-drain-v1", strings.ReplaceAll(newUUID(), "-", ""))
	}
	if t.c.logger != nil {
		t.c.logger.Printf("gateway: %s %s", r.Method, r.URL.Path)
	}
	return t.base.RoundTrip(r)
}

func rebase(req *http.Request, base string) (*http.Request, error) {
	u, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	r := req.Clone(req.Context())
	copyURL := *req.URL
	copyURL.Scheme = u.Scheme
	copyURL.Host = u.Host
	r.URL = &copyURL
	r.Host = ""
	if req.GetBody != nil {
		body, err := req.GetBody()
		if err != nil {
			return nil, err
		}
		r.Body = body
	}
	return r, nil
}

func (c *Client) noteSuccess(base string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, b := range c.bases {
		if b == base {
			c.host = i
			return
		}
	}
}

func (c *Client) noteFailure(base string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.bases) < 2 {
		return
	}
	if c.bases[c.host] == base {
		c.host = (c.host + 1) % len(c.bases)
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
