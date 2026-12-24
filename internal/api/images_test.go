package api

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gigafree/internal/config"
	"gigafree/internal/gigachat"
)

func TestGeneratedImageIsInlinedAsDataURL(t *testing.T) {
	png := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/oauth":
			writeTestJSON(w, map[string]interface{}{
				"access_token": "t",
				"expires_at":   time.Now().Add(time.Hour).UnixMilli(),
			})
		case r.URL.Path == "/chat/completions":
			writeTestJSON(w, map[string]interface{}{
				"choices": []interface{}{map[string]interface{}{
					"index": 0,
					"message": map[string]interface{}{
						"role":    "assistant",
						"content": `Вот картинка: <img src="0b9d2f4e-1111-2222-3333-444455556666" fuse="true"/> готово`,
					},
					"finish_reason": "stop",
				}},
			})
		case strings.HasPrefix(r.URL.Path, "/files/"):
			if !strings.HasSuffix(r.URL.Path, "/content") {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(png)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()

	client, err := gigachat.New(gigachat.Options{
		BaseURL:   upstream.URL,
		OAuthURL:  upstream.URL + "/oauth",
		BasicAuth: "aWQ6c2VjcmV0",
		UserAgent: "test",
	})
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	cfg := &config.Config{
		BaseURL:      upstream.URL,
		DefaultModel: "gigachat-4",
		APIKeys:      []string{"k"},
		MaxBodyBytes: 1 << 20,
		InlineImages: true,
	}
	h := New(cfg, client, log.New(io.Discard, "", 0)).Handler()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
		strings.NewReader(`{"messages":[{"role":"user","content":"нарисуй"}]}`))
	req.Header.Set("Authorization", "Bearer k")
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	content := resp.Choices[0].Message.Content
	if strings.Contains(content, "<img") {
		t.Fatalf("image tag must be replaced: %q", content)
	}
	if !strings.Contains(content, "data:image/png;base64,") {
		t.Fatalf("image must be inlined as a data URL: %q", content)
	}
	if !strings.HasPrefix(content, "Вот картинка:") || !strings.Contains(content, "готово") {
		t.Fatalf("surrounding text must be preserved: %q", content)
	}
}

func TestInlineImagesCanBeDisabled(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth" {
			writeTestJSON(w, map[string]interface{}{"access_token": "t", "expires_at": time.Now().Add(time.Hour).UnixMilli()})
			return
		}
		writeTestJSON(w, map[string]interface{}{
			"choices": []interface{}{map[string]interface{}{
				"index": 0,
				"message": map[string]interface{}{
					"role":    "assistant",
					"content": `<img src="abc" fuse="true"/>`,
				},
				"finish_reason": "stop",
			}},
		})
	}))
	defer upstream.Close()

	client, err := gigachat.New(gigachat.Options{BaseURL: upstream.URL, OAuthURL: upstream.URL + "/oauth", BasicAuth: "x", UserAgent: "t"})
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	cfg := &config.Config{BaseURL: upstream.URL, DefaultModel: "gigachat-4", APIKeys: []string{"k"}, MaxBodyBytes: 1 << 20, InlineImages: false}
	h := New(cfg, client, log.New(io.Discard, "", 0)).Handler()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
		strings.NewReader(`{"messages":[{"role":"user","content":"x"}]}`))
	req.Header.Set("Authorization", "Bearer k")
	h.ServeHTTP(rec, req)

	var resp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	// Go escapes "<" as \u003c on the wire; compare decoded content.
	if !strings.Contains(resp.Choices[0].Message.Content, "<img") {
		t.Fatalf("tag must be left untouched when inlining is off: %q", resp.Choices[0].Message.Content)
	}
}

func TestHealthIsDegradedWhenTokenFails(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid_client"}`))
	}))
	defer upstream.Close()

	client, err := gigachat.New(gigachat.Options{BaseURL: upstream.URL, OAuthURL: upstream.URL, BasicAuth: "x", UserAgent: "t"})
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	cfg := &config.Config{BaseURL: upstream.URL, DefaultModel: "m", APIKeys: []string{"k"}, MaxBodyBytes: 1 << 20}
	h := New(cfg, client, log.New(io.Discard, "", 0)).Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	var body struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Status != "degraded" {
		t.Fatalf("status field = %q", body.Status)
	}
}
