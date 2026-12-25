// Package gigachat is a client for the Sber GigaChat REST API.
//
// The wire shape restored from the MultiTool bundle (out/main/chunks/
// node-BYLY-YBw.js, init_constants3 / translateRequestToLegacy) is a legacy
// OpenAI dialect:
//
//	POST {base}/chat/completions
//	{
//	  "model": "GigaChat-3.5-432B-A28B",
//	  "messages": [{"role":"user","content":"...","attachments":["<file-uuid>"]}],
//	  "functions": [{"name":..., "description":..., "parameters": {...}}],
//	  "function_call": "auto" | "none" | {"name": "..."},
//	  "stream": true
//	}
//
// Assistant turns answer with message.function_call {name, arguments(object)},
// never with OpenAI tool_calls. Files are uploaded with multipart/form-data to
// {base}/files and referenced by UUID from message.attachments.
package gigachat

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"strings"
	"sync"
	"time"
)

// Client talks to GigaChat with a cached OAuth bearer token.
type Client struct {
	baseURL     string
	oauthURL    string
	basicAuth   string
	scope       string
	userAgent   string
	staticToken string
	extra       map[string]string
	tokenFunc   func(context.Context, bool) (string, error)
	http        *http.Client
	upload      *http.Client
	logger      *log.Logger

	mu     sync.Mutex
	token  string
	expiry time.Time
}

// Options configures a Client.
type Options struct {
	BaseURL       string
	OAuthURL      string
	BasicAuth     string
	Scope         string
	UserAgent     string
	Timeout       time.Duration
	UploadTimeout time.Duration
	CAFile        string
	Insecure      bool
	// StaticToken, when set, is used verbatim as the upstream bearer and no
	// OAuth exchange is attempted. Use it when a broker or gateway owns the
	// GigaChat credential.
	StaticToken string
	// ExtraHeaders are added to every upstream request.
	ExtraHeaders map[string]string
	// TokenFunc, when set, supplies the bearer. It is how gateway mode plugs
	// its install-token client in. StaticToken still wins when both are set.
	TokenFunc func(context.Context, bool) (string, error)
	// HTTP overrides the transport (gateway mode supplies its own).
	HTTP *http.Client
	// Logger receives one line per outbound request when Debug is set. It is
	// only used for diagnostics; no tokens or bodies are logged.
	Logger *log.Logger
	Debug  bool
}

// New builds a Client. It does not perform any network I/O.
func New(opts Options) (*Client, error) {
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: opts.Insecure}
	if opts.CAFile != "" {
		pem, err := os.ReadFile(opts.CAFile)
		if err != nil {
			return nil, fmt.Errorf("gigachat: read CA file: %w", err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, errors.New("gigachat: CA file contains no certificates")
		}
		tlsCfg.RootCAs = pool
	}
	transport := &http.Transport{
		TLSClientConfig:     tlsCfg,
		ForceAttemptHTTP2:   true,
		MaxIdleConns:        64,
		MaxIdleConnsPerHost: 16,
		IdleConnTimeout:     90 * time.Second,
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 5 * time.Minute
	}
	if opts.UploadTimeout <= 0 {
		opts.UploadTimeout = 90 * time.Second
	}
	var logger *log.Logger
	if opts.Debug {
		logger = opts.Logger
		if logger == nil {
			logger = log.Default()
		}
	}
	httpClient := opts.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Transport: transport}
	}
	if httpClient.Timeout <= 0 {
		clone := *httpClient
		clone.Timeout = opts.Timeout
		httpClient = &clone
	}
	return &Client{
		baseURL:     strings.TrimRight(opts.BaseURL, "/"),
		oauthURL:    opts.OAuthURL,
		basicAuth:   opts.BasicAuth,
		scope:       opts.Scope,
		userAgent:   opts.UserAgent,
		staticToken: strings.TrimSpace(opts.StaticToken),
		extra:       opts.ExtraHeaders,
		tokenFunc:   opts.TokenFunc,
		http:        httpClient,
		upload:      &http.Client{Transport: transport, Timeout: opts.UploadTimeout},
		logger:      logger,
	}, nil
}

// SetGateway switches the client onto a gateway transport and token source.
func (c *Client) SetGateway(httpClient *http.Client, token func(context.Context, bool) (string, error)) {
	clone := *httpClient
	if clone.Timeout <= 0 && c.http != nil {
		clone.Timeout = c.http.Timeout
	}
	c.http = &clone
	c.tokenFunc = token
	// Uploads must use the same transport so they get the gateway headers and
	// host failover; the timeout set at construction is kept.
	if c.upload != nil {
		c.upload.Transport = clone.Transport
	}
}

// Token returns a valid bearer token, minting a new one when needed. A static
// token is returned as-is: the caller owns its lifetime.
func (c *Client) Token(ctx context.Context, force bool) (string, error) {
	if c.staticToken != "" {
		return c.staticToken, nil
	}
	if c.tokenFunc != nil {
		return c.tokenFunc(ctx, force)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !force && c.token != "" && time.Now().Before(c.expiry) {
		return c.token, nil
	}
	tok, exp, err := c.mint(ctx)
	if err != nil {
		return "", err
	}
	c.token, c.expiry = tok, exp
	return tok, nil
}

func (c *Client) mint(ctx context.Context) (string, time.Time, error) {
	form := strings.NewReader("scope=" + c.scope)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.oauthURL, form)
	if err != nil {
		return "", time.Time{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("RqUID", newUUID())
	req.Header.Set("Authorization", "Basic "+c.basicAuth)
	req.Header.Set("User-Agent", c.userAgent)

	resp, err := c.http.Do(req)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("gigachat: token request: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", time.Time{}, fmt.Errorf("gigachat: token response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", time.Time{}, &APIError{Status: resp.StatusCode, Body: string(body), Stage: "oauth"}
	}
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresAt   int64  `json:"expires_at"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", time.Time{}, fmt.Errorf("gigachat: decode token response: %w", err)
	}
	if out.AccessToken == "" {
		return "", time.Time{}, errors.New("gigachat: token response has no access_token")
	}
	expiry := time.Now().Add(25 * time.Minute)
	if out.ExpiresAt > 0 {
		// GigaChat reports milliseconds since epoch.
		at := time.UnixMilli(out.ExpiresAt)
		if out.ExpiresAt < 1e12 {
			at = time.Unix(out.ExpiresAt, 0)
		}
		if at.After(time.Now()) {
			expiry = at.Add(-60 * time.Second)
		}
	}
	return out.AccessToken, expiry, nil
}

func (c *Client) endpoint(path string) string {
	if strings.HasPrefix(path, "/deepseek/") {
		return strings.TrimSuffix(c.baseURL, "/gigachat") + path
	}
	return c.baseURL + path
}

// ChatCompletion performs a non-streaming chat completion.
func (c *Client) ChatCompletion(ctx context.Context, body []byte) ([]byte, error) {
	return c.ChatCompletionAt(ctx, "/chat/completions", body)
}

func (c *Client) ChatCompletionAt(ctx context.Context, path string, body []byte) ([]byte, error) {
	resp, err := c.do(ctx, http.MethodPost, path, "application/json", bytes.NewReader(body), nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(resp.Body)
}

// ChatCompletionStream performs a streaming chat completion and returns the
// raw response for the caller to relay.
func (c *Client) ChatCompletionStream(ctx context.Context, body []byte) (*http.Response, error) {
	return c.ChatCompletionStreamAt(ctx, "/chat/completions", body)
}

func (c *Client) ChatCompletionStreamAt(ctx context.Context, path string, body []byte) (*http.Response, error) {
	url := c.endpoint(path)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	token, err := c.Token(ctx, false)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("X-Request-ID", newUUID())
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gigachat: stream request: %w", err)
	}
	if resp.StatusCode == http.StatusUnauthorized {
		resp.Body.Close()
		if token, err = c.Token(ctx, true); err != nil {
			return nil, err
		}
		req2, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req2.Header.Set("Content-Type", "application/json")
		req2.Header.Set("Accept", "text/event-stream")
		req2.Header.Set("Authorization", "Bearer "+token)
		req2.Header.Set("User-Agent", c.userAgent)
		req2.Header.Set("X-Request-ID", newUUID())
		if resp, err = c.http.Do(req2); err != nil {
			return nil, fmt.Errorf("gigachat: stream request: %w", err)
		}
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return nil, &APIError{Status: resp.StatusCode, Body: string(body), Stage: "chat"}
	}
	return resp, nil
}

// UploadFile uploads raw bytes and returns the GigaChat file UUID.
func (c *Client) UploadFile(ctx context.Context, filename, mime string, data []byte) (string, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	// The app appends a Blob with an explicit MIME type, so the part carries
	// Content-Type; CreateFormFile would send application/octet-stream and the
	// gateway rejects that for images.
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, escapeQuotes(filename)))
	if mime == "" {
		mime = "application/octet-stream"
	}
	header.Set("Content-Type", mime)
	part, err := mw.CreatePart(header)
	if err != nil {
		return "", err
	}
	if _, err := part.Write(data); err != nil {
		return "", err
	}
	if err := mw.WriteField("purpose", "general"); err != nil {
		return "", err
	}
	if err := mw.Close(); err != nil {
		return "", err
	}
	payload := buf.Bytes()

	resp, err := c.do(ctx, http.MethodPost, "/files", mw.FormDataContentType(), bytes.NewReader(payload), nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", fmt.Errorf("gigachat: decode upload response: %w", err)
	}
	if out.ID == "" {
		return "", fmt.Errorf("gigachat: upload response has no file id: %s", truncate(string(body), 200))
	}
	return out.ID, nil
}

// FileContent fetches the bytes of a previously uploaded or generated file.
func (c *Client) FileContent(ctx context.Context, id string) ([]byte, string, error) {
	resp, err := c.do(ctx, http.MethodGet, "/files/"+id+"/content", "", nil, nil)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", err
	}
	mime := resp.Header.Get("Content-Type")
	if i := strings.IndexByte(mime, ';'); i >= 0 {
		mime = mime[:i]
	}
	return body, strings.TrimSpace(mime), nil
}

// Models lists the models available to the credential.
func (c *Client) Models(ctx context.Context) ([]byte, error) {
	resp, err := c.do(ctx, http.MethodGet, "/models", "", nil, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(resp.Body)
}

// do issues an authenticated request, retrying once on 401 with a fresh token.
func (c *Client) do(ctx context.Context, method, path, contentType string, body io.Reader, extra map[string]string) (*http.Response, error) {
	var payload []byte
	if body != nil {
		b, err := io.ReadAll(body)
		if err != nil {
			return nil, err
		}
		payload = b
	}
	resp, err := c.send(ctx, method, path, contentType, payload, extra, false)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		resp.Body.Close()
		resp, err = c.send(ctx, method, path, contentType, payload, extra, true)
		if err != nil {
			return nil, err
		}
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return nil, &APIError{Status: resp.StatusCode, Body: string(b), Stage: strings.TrimPrefix(path, "/")}
	}
	return resp, nil
}

func (c *Client) send(ctx context.Context, method, path, contentType string, payload []byte, extra map[string]string, refresh bool) (*http.Response, error) {
	var rd io.Reader
	if payload != nil {
		rd = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.endpoint(path), rd)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("X-Request-ID", newUUID())
	for k, v := range c.extra {
		req.Header.Set(k, v)
	}
	for k, v := range extra {
		req.Header.Set(k, v)
	}
	token, err := c.Token(ctx, refresh)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	client := c.http
	if strings.HasPrefix(path, "/files") && method == http.MethodPost {
		client = c.upload
	}
	started := time.Now()
	resp, err := client.Do(req)
	if c.logger != nil {
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		c.logger.Printf("gigachat: %s %s status=%d bytes=%d duration=%s refreshed=%v err=%v",
			method, path, status, len(payload), time.Since(started).Round(time.Millisecond), refresh, err)
	}
	return resp, err
}

// APIError is a non-2xx GigaChat response.
type APIError struct {
	Status int
	Body   string
	Stage  string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("gigachat: %s failed with HTTP %d: %s", e.Stage, e.Status, truncate(e.Body, 300))
}

func escapeQuotes(s string) string {
	return strings.NewReplacer("\\", "\\\\", `"`, "\\\"").Replace(s)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
