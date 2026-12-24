package api

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gigafree/internal/config"
)

func testServer(keys ...string) *Server {
	cfg := &config.Config{
		Addr:         ":0",
		BaseURL:      "http://127.0.0.1:1",
		DefaultModel: "GigaChat-3.5-432B-A28B",
		APIKeys:      keys,
		MaxBodyBytes: 1 << 20,
	}
	return New(cfg, nil, log.New(io.Discard, "", 0))
}

func TestAuthRejectsMissingKey(t *testing.T) {
	s := testServer("secret")
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	s.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	var body struct {
		Error struct {
			Type string `json:"type"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Error.Type != "authentication_error" {
		t.Fatalf("unexpected error type %q", body.Error.Type)
	}
}

func TestAuthAcceptsBearerAndXAPIKey(t *testing.T) {
	s := testServer("secret")
	h := s.Handler()

	for _, tc := range []struct{ name, header, value string }{
		{"bearer", "Authorization", "Bearer secret"},
		{"raw", "Authorization", "secret"},
		{"x-api-key", "X-Api-Key", "secret"},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/v1/does-not-exist", nil)
		req.Header.Set(tc.header, tc.value)
		h.ServeHTTP(rec, req)
		if rec.Code == http.StatusUnauthorized {
			t.Fatalf("%s: valid key rejected", tc.name)
		}
	}
}

func TestUnsupportedEndpointsAreExplicit(t *testing.T) {
	s := testServer("secret")
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/embeddings", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer secret")
	s.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("status = %d, want 501", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "embeddings") {
		t.Fatalf("error must name the endpoint: %s", rec.Body.String())
	}
}

func TestChatValidatesBody(t *testing.T) {
	s := testServer("secret")
	h := s.Handler()

	cases := []struct {
		name string
		body string
		code int
	}{
		{"invalid json", `{`, http.StatusBadRequest},
		{"no messages", `{"model":"m"}`, http.StatusBadRequest},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(tc.body))
		req.Header.Set("Authorization", "Bearer secret")
		h.ServeHTTP(rec, req)
		if rec.Code != tc.code {
			t.Fatalf("%s: status = %d, want %d (%s)", tc.name, rec.Code, tc.code, rec.Body.String())
		}
	}
}

func TestReadSSEParsesEvents(t *testing.T) {
	in := "event: message\n" +
		"data: {\"a\":1}\n\n" +
		": keepalive\n\n" +
		"data: {\"b\":2}\n" +
		"data: {\"c\":3}\n\n" +
		"data: [DONE]\n\n" +
		"data: {\"after\":true}\n\n"

	var got []string
	err := readSSE(strings.NewReader(in), func(p []byte) error {
		got = append(got, string(p))
		return nil
	})
	if err != nil {
		t.Fatalf("readSSE: %v", err)
	}
	want := []string{`{"a":1}`, "{\"b\":2}\n{\"c\":3}"}
	if len(got) != len(want) {
		t.Fatalf("got %d events (%v), want %d", len(got), got, len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("event %d = %q, want %q", i, got[i], want[i])
		}
	}
}
