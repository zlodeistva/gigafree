package gigachat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestTokenIsCached(t *testing.T) {
	var minted int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/oauth" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		atomic.AddInt32(&minted, 1)
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		if got := r.Form.Get("scope"); got != "GIGACHAT_API_PERS" {
			t.Errorf("scope = %q", got)
		}
		if got := r.Header.Get("Content-Type"); got != "application/x-www-form-urlencoded" {
			t.Errorf("content-type = %q", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"access_token": "tok",
			"expires_at":   time.Now().Add(time.Hour).UnixMilli(),
		})
	}))
	defer srv.Close()

	c, err := New(Options{
		BaseURL:   srv.URL,
		OAuthURL:  srv.URL + "/oauth",
		BasicAuth: "aWQ6c2VjcmV0",
		Scope:     "GIGACHAT_API_PERS",
		UserAgent: "test",
	})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		tok, err := c.Token(ctx, false)
		if err != nil {
			t.Fatalf("token: %v", err)
		}
		if tok != "tok" {
			t.Fatalf("token = %q", tok)
		}
	}
	if got := atomic.LoadInt32(&minted); got != 1 {
		t.Fatalf("token minted %d times, want 1", got)
	}
}

func TestTokenExpiryIsParsedFromMilliseconds(t *testing.T) {
	exp := time.Now().Add(10 * time.Minute).Truncate(time.Second)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"access_token": "tok",
			"expires_at":   exp.UnixMilli(),
		})
	}))
	defer srv.Close()

	c, err := New(Options{BaseURL: srv.URL, OAuthURL: srv.URL, BasicAuth: "x", UserAgent: "t"})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if _, err := c.Token(context.Background(), false); err != nil {
		t.Fatalf("token: %v", err)
	}
	c.mu.Lock()
	got := c.expiry
	c.mu.Unlock()
	// Expiry is set one minute early.
	if want := exp.Add(-time.Minute); got.Unix() != want.Unix() {
		t.Fatalf("expiry = %s, want %s", got, want)
	}
}

func TestOAuthFailureIsAPIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid_client"}`))
	}))
	defer srv.Close()

	c, err := New(Options{BaseURL: srv.URL, OAuthURL: srv.URL, BasicAuth: "x", UserAgent: "t"})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	_, err = c.Token(context.Background(), false)
	if err == nil {
		t.Fatalf("expected an error")
	}
	apiErr, ok := err.(*APIError)
	if !ok {
		t.Fatalf("error type = %T, want *APIError", err)
	}
	if apiErr.Status != http.StatusUnauthorized || apiErr.Stage != "oauth" {
		t.Fatalf("unexpected APIError %#v", apiErr)
	}
}

func TestChatRetriesOnceOn401(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"access_token": "tok",
				"expires_at":   time.Now().Add(time.Hour).UnixMilli(),
			})
		case "/chat/completions":
			n := atomic.AddInt32(&calls, 1)
			if n == 1 {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"choices":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c, err := New(Options{BaseURL: srv.URL, OAuthURL: srv.URL + "/oauth", BasicAuth: "x", UserAgent: "t"})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	body, err := c.ChatCompletion(context.Background(), []byte(`{"messages":[]}`))
	if err != nil {
		t.Fatalf("chat: %v", err)
	}
	if !strings.Contains(string(body), "choices") {
		t.Fatalf("unexpected body %s", body)
	}
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("upstream called %d times, want 2", got)
	}
}

func TestChatRetryFailureReturnsAPIError(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"access_token": "tok",
				"expires_at":   time.Now().Add(time.Hour).UnixMilli(),
			})
		case "/chat/completions":
			atomic.AddInt32(&calls, 1)
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"still unauthorized"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c, err := New(Options{BaseURL: srv.URL, OAuthURL: srv.URL + "/oauth", BasicAuth: "x", UserAgent: "t"})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	_, err = c.ChatCompletion(context.Background(), []byte(`{"messages":[]}`))
	apiErr, ok := err.(*APIError)
	if !ok {
		t.Fatalf("error = %T (%v), want *APIError", err, err)
	}
	if apiErr.Status != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", apiErr.Status)
	}
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("upstream called %d times, want 2", got)
	}
}

func TestNewAppliesRequestTimeout(t *testing.T) {
	c, err := New(Options{
		BaseURL:   "http://example.invalid",
		OAuthURL:  "http://example.invalid/oauth",
		BasicAuth: "x",
		Timeout:   7 * time.Second,
		UserAgent: "t",
	})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if c.http.Timeout != 7*time.Second {
		t.Fatalf("http timeout = %s, want 7s", c.http.Timeout)
	}
	shared := &http.Client{}
	c.SetGateway(shared, nil)
	if c.http.Timeout != 7*time.Second {
		t.Fatalf("gateway http timeout = %s, want 7s", c.http.Timeout)
	}
	if shared.Timeout != 0 {
		t.Fatalf("shared client must not be mutated, timeout = %s", shared.Timeout)
	}
}

func TestUploadFileReturnsID(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"access_token": "tok",
				"expires_at":   time.Now().Add(time.Hour).UnixMilli(),
			})
		case "/files":
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Errorf("parse multipart: %v", err)
			}
			if got := r.FormValue("purpose"); got != "general" {
				t.Errorf("purpose = %q", got)
			}
			file, header, err := r.FormFile("file")
			if err != nil {
				t.Errorf("form file: %v", err)
				return
			}
			defer file.Close()
			if !strings.HasSuffix(header.Filename, ".png") {
				t.Errorf("filename = %q", header.Filename)
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"id": "file-uuid"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c, err := New(Options{BaseURL: srv.URL, OAuthURL: srv.URL + "/oauth", BasicAuth: "x", UserAgent: "t"})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	id, err := c.UploadFile(context.Background(), "pic.png", "image/png", []byte{1, 2, 3})
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	if id != "file-uuid" {
		t.Fatalf("id = %q", id)
	}
}

func TestNewRejectsEmptyCAFile(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/empty.pem"
	if err := writeFile(path, "not a certificate"); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := New(Options{BaseURL: "http://x", CAFile: path}); err == nil {
		t.Fatalf("expected an error for a CA file without certificates")
	}
}
