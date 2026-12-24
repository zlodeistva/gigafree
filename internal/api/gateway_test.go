package api

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"gigafree/internal/config"
	"gigafree/internal/gateway"
	"gigafree/internal/gigachat"
)

// fakeGateway is a minimal gateway: registration, catalog and the
// GigaChat proxy route.
func fakeGateway(t *testing.T, seen *[]string, mu *sync.Mutex) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/register/v2":
			writeTestJSON(w, map[string]string{"token": "gw-token"})
		case "/me":
			writeTestJSON(w, map[string]interface{}{
				"models": map[string]interface{}{
					"catalog": map[string]interface{}{
						"version": 1,
						"providers": map[string]interface{}{
							"gigachat": map[string]interface{}{"models": map[string]interface{}{
								"GigaChat-3.5-Ultra-Reasoning": map[string]string{"name": "GigaChat 4 MoA"},
							}},
						},
					},
				},
			})
		case "/gigachat/chat/completions":
			body, _ := io.ReadAll(r.Body)
			mu.Lock()
			*seen = append(*seen, "gigachat:"+string(body))
			mu.Unlock()
			writeTestJSON(w, map[string]interface{}{
				"id": "gc-1", "object": "chat.completion", "model": "GigaChat-3.5-Ultra-Reasoning",
				"choices": []interface{}{map[string]interface{}{
					"index": 0, "message": map[string]string{"role": "assistant", "content": "from gigachat"},
					"finish_reason": "stop",
				}},
			})
		default:
			w.WriteHeader(404)
		}
	}))
}

func gatewayServer(t *testing.T, gwURL string, seen *[]string, mu *sync.Mutex) *Server {
	t.Helper()
	gw := gateway.New(gateway.Options{Bases: []string{gwURL}, StateDir: t.TempDir(), UserAgent: "test"})
	cfg := &config.Config{
		Addr:           ":0",
		BaseURL:        gwURL + "/gigachat",
		DefaultModel:   "gigachat-4",
		Mode:           "gateway",
		APIKeys:        []string{"secret"},
		MaxBodyBytes:   1 << 20,
		RequestTimeout: 10 * time.Second,
	}
	client, err := gigachat.New(gigachat.Options{BaseURL: cfg.BaseURL, HTTP: gw.HTTP(), TokenFunc: gw.Token, UserAgent: "test"})
	if err != nil {
		t.Fatal(err)
	}
	s := New(cfg, client, log.New(io.Discard, "", 0))
	s.EnableGateway(gw)
	return s
}

func newSeen() (*[]string, *sync.Mutex) { return new([]string), new(sync.Mutex) }

func TestGatewayModelsListOnlyIncludesGigaFreeSupportedModels(t *testing.T) {
	seen, mu := newSeen()
	gwSrv := fakeGateway(t, seen, mu)
	defer gwSrv.Close()
	s := gatewayServer(t, gwSrv.URL, seen, mu)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	req.Header.Set("Authorization", "Bearer secret")
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Data []struct{ ID string }
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Data) != 2 {
		t.Fatalf("expected 2 models, got %d: %#v", len(out.Data), out.Data)
	}
	ids := map[string]bool{}
	for _, m := range out.Data {
		ids[m.ID] = true
	}
	if !ids["gigachat-3.5-ultra"] || !ids["gigachat-4"] {
		t.Fatalf("expected only gigachat-3.5-ultra and gigachat-4, got: %v", ids)
	}
}

func TestChatRejectsUnsupportedModels(t *testing.T) {
	seen, mu := newSeen()
	gwSrv := fakeGateway(t, seen, mu)
	defer gwSrv.Close()
	s := gatewayServer(t, gwSrv.URL, seen, mu)

	for _, invalidModel := range []string{"deepseek", "gpt-4", "deepseek-v4.1-flash", "unknown"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
			strings.NewReader(`{"model":"`+invalidModel+`","messages":[{"role":"user","content":"hi"}]}`))
		req.Header.Set("Authorization", "Bearer secret")
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("model %q should be rejected with 404, got %d: %s", invalidModel, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "model_not_found") {
			t.Fatalf("expected model_not_found code, got: %s", rec.Body.String())
		}
	}
}

func TestChatAliasGigaChat4IsTranslated(t *testing.T) {
	seen, mu := newSeen()
	gwSrv := fakeGateway(t, seen, mu)
	defer gwSrv.Close()
	s := gatewayServer(t, gwSrv.URL, seen, mu)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
		strings.NewReader(`{"model":"gigachat-4","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer secret")
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Model != "gigachat-4" {
		t.Fatalf("response model must be canonical gigachat-4, got %q", resp.Model)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(*seen) != 1 || !strings.HasPrefix((*seen)[0], "gigachat:") {
		t.Fatalf("upstream calls = %#v", *seen)
	}
	if !strings.Contains((*seen)[0], `"model":"GigaChat-3.5-Ultra-Reasoning"`) {
		t.Fatalf("upstream wire model must be GigaChat-3.5-Ultra-Reasoning, got: %s", (*seen)[0])
	}
}

func TestChatAutoRotatesOnLimitError(t *testing.T) {
	var mu sync.Mutex
	var regCount int
	var calls int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/register/v2", "/register":
			mu.Lock()
			regCount++
			tok := fmt.Sprintf("token-%d", regCount)
			mu.Unlock()
			writeTestJSON(w, map[string]string{"token": tok, "deviceId": "dev-" + tok})
		case "/install/attest":
			w.WriteHeader(http.StatusOK)
		case "/gigachat/chat/completions":
			mu.Lock()
			calls++
			callNum := calls
			mu.Unlock()

			if callNum == 1 {
				// First request hit quota limit
				w.WriteHeader(http.StatusTooManyRequests)
				w.Write([]byte(`{"error": {"message": "request budget exhausted", "code": "rate_limit"}}`))
				return
			}
			// Rotated token answers
			writeTestJSON(w, map[string]interface{}{
				"id": "gc-rot", "object": "chat.completion", "model": "GigaChat-3.5-Ultra-Reasoning",
				"choices": []interface{}{map[string]interface{}{
					"index": 0, "message": map[string]string{"role": "assistant", "content": "from rotated token"},
					"finish_reason": "stop",
				}},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	gw := gateway.New(gateway.Options{Bases: []string{srv.URL}, StateDir: t.TempDir(), UserAgent: "test"})
	cfg := &config.Config{
		Addr:           ":0",
		BaseURL:        srv.URL + "/gigachat",
		DefaultModel:   "gigachat-4",
		Mode:           "gateway",
		APIKeys:        []string{"secret"},
		MaxBodyBytes:   1 << 20,
		RequestTimeout: 10 * time.Second,
	}
	client, err := gigachat.New(gigachat.Options{BaseURL: cfg.BaseURL, HTTP: gw.HTTP(), TokenFunc: gw.Token, UserAgent: "test"})
	if err != nil {
		t.Fatal(err)
	}
	s := New(cfg, client, log.New(io.Discard, "", 0))
	s.EnableGateway(gw)

	initialMachineID := gw.MachineID()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
		strings.NewReader(`{"model":"gigachat-4","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer secret")
	s.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "from rotated token") {
		t.Fatalf("expected answer from rotated token, got: %s", rec.Body.String())
	}

	mu.Lock()
	defer mu.Unlock()
	if regCount < 2 {
		t.Fatalf("expected at least 2 registrations, got %d", regCount)
	}
	newMachineID := gw.MachineID()
	if initialMachineID == newMachineID {
		t.Fatalf("machine ID must have rotated: %q == %q", initialMachineID, newMachineID)
	}
}

func TestChatStreamAutoRotatesOnLimitError(t *testing.T) {
	var mu sync.Mutex
	var regCount int
	var calls int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/register/v2", "/register":
			mu.Lock()
			regCount++
			tok := fmt.Sprintf("token-stream-%d", regCount)
			mu.Unlock()
			writeTestJSON(w, map[string]string{"token": tok, "deviceId": "dev-" + tok})
		case "/install/attest":
			w.WriteHeader(http.StatusOK)
		case "/gigachat/chat/completions":
			mu.Lock()
			calls++
			callNum := calls
			mu.Unlock()

			if callNum == 1 {
				w.WriteHeader(http.StatusTooManyRequests)
				w.Write([]byte(`{"error": {"message": "rate_limit", "code": "rate_limit"}}`))
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("data: {\"choices\": [{\"delta\": {\"content\": \"stream from rotated token\"}}]}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	gw := gateway.New(gateway.Options{Bases: []string{srv.URL}, StateDir: t.TempDir(), UserAgent: "test"})
	cfg := &config.Config{
		Addr:           ":0",
		BaseURL:        srv.URL + "/gigachat",
		DefaultModel:   "gigachat-4",
		Mode:           "gateway",
		APIKeys:        []string{"secret"},
		MaxBodyBytes:   1 << 20,
		RequestTimeout: 10 * time.Second,
	}
	client, err := gigachat.New(gigachat.Options{BaseURL: cfg.BaseURL, HTTP: gw.HTTP(), TokenFunc: gw.Token, UserAgent: "test"})
	if err != nil {
		t.Fatal(err)
	}
	s := New(cfg, client, log.New(io.Discard, "", 0))
	s.EnableGateway(gw)

	initialMachineID := gw.MachineID()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
		strings.NewReader(`{"model":"gigachat-4","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer secret")
	s.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "stream from rotated token") {
		t.Fatalf("expected stream answer from rotated token, got: %s", rec.Body.String())
	}

	mu.Lock()
	defer mu.Unlock()
	if regCount < 2 {
		t.Fatalf("expected at least 2 registrations, got %d", regCount)
	}
	newMachineID := gw.MachineID()
	if initialMachineID == newMachineID {
		t.Fatalf("machine ID must have rotated: %q == %q", initialMachineID, newMachineID)
	}
}
