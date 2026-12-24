package api

import (
	"bufio"
	"encoding/json"
	"fmt"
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

// fakeGigaChat implements the OAuth, /models and /chat/completions endpoints
// GigaProxy uses.
func fakeGigaChat(t *testing.T, streamBody string) *httptest.Server {
	return fakeGigaChatWith(t, streamBody, false)
}

func fakeGigaChatWith(t *testing.T, streamBody string, wantFunctions bool) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("oauth method = %s", r.Method)
		}
		if got := r.Header.Get("Authorization"); !strings.HasPrefix(got, "Basic ") {
			t.Errorf("oauth authorization = %q", got)
		}
		if got := r.Header.Get("RqUID"); got == "" {
			t.Errorf("oauth RqUID missing")
		}
		writeTestJSON(w, map[string]interface{}{
			"access_token": "tok-123",
			"expires_at":   time.Now().Add(time.Hour).UnixMilli(),
		})
	})
	mux.HandleFunc("/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer tok-123" {
			t.Errorf("chat authorization = %q", got)
		}
		var body map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode upstream body: %v", err)
		}
		if body["tools"] != nil {
			t.Errorf("tools must be translated away: %#v", body["tools"])
		}
		if wantFunctions && body["functions"] == nil {
			t.Errorf("functions missing: %#v", body)
		}
		if !wantFunctions {
			if _, has := body["functions"]; has {
				t.Errorf("functions must not be sent without tools: %#v", body["functions"])
			}
		}
		msgs := body["messages"].([]interface{})
		if msgs[0].(map[string]interface{})["role"] != "user" {
			t.Errorf("unexpected first message: %#v", msgs[0])
		}

		if stream, _ := body["stream"].(bool); stream {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			io.WriteString(w, streamBody)
			return
		}
		writeTestJSON(w, map[string]interface{}{
			"id":      "resp-1",
			"model":   "GigaChat-3.5-432B-A28B",
			"created": 1700000000,
			"choices": []interface{}{map[string]interface{}{
				"index": 0,
				"message": map[string]interface{}{
					"role":    "assistant",
					"content": "hello from GigaChat",
				},
				"finish_reason": "stop",
			}},
			"usage": map[string]interface{}{"prompt_tokens": 4, "completion_tokens": 3, "total_tokens": 7},
		})
	})
	mux.HandleFunc("/models", func(w http.ResponseWriter, r *http.Request) {
		writeTestJSON(w, map[string]interface{}{"data": []interface{}{
			map[string]interface{}{"id": "GigaChat-3.5-432B-A28B"},
			map[string]interface{}{"id": "GigaChat-2-Max"},
		}})
	})
	return httptest.NewServer(mux)
}

func writeTestJSON(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func newTestServer(t *testing.T, upstream string) http.Handler {
	t.Helper()
	client, err := gigachat.New(gigachat.Options{
		BaseURL:   upstream,
		OAuthURL:  upstream + "/oauth",
		BasicAuth: "aWQ6c2VjcmV0",
		UserAgent: "gigaproxy-test",
		Timeout:   10 * time.Second,
	})
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	cfg := &config.Config{
		Addr:         ":0",
		BaseURL:      upstream,
		DefaultModel: "gigachat-4",
		APIKeys:      []string{"secret"},
		MaxBodyBytes: 1 << 20,
	}
	return New(cfg, client, log.New(io.Discard, "", 0)).Handler()
}

func TestChatCompletionEndToEnd(t *testing.T) {
	upstream := fakeGigaChatWith(t, "", true)
	defer upstream.Close()
	h := newTestServer(t, upstream.URL)

	reqBody := `{
		"model":"gigachat-4",
		"messages":[{"role":"user","content":"hi"}],
		"tools":[{"type":"function","function":{"name":"ping","parameters":{"type":"object"}}}]
	}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(reqBody))
	req.Header.Set("Authorization", "Bearer secret")
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Object  string `json:"object"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Object != "chat.completion" {
		t.Fatalf("object = %q", resp.Object)
	}
	if len(resp.Choices) != 1 || resp.Choices[0].Message.Content != "hello from GigaChat" {
		t.Fatalf("unexpected response: %s", rec.Body.String())
	}
}

const sseFixture = "data: {\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"Hel\"}}]}\n\n" +
	"data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"lo\"}}]}\n\n" +
	"data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n" +
	"data: [DONE]\n\n"

func TestStreamingEndToEnd(t *testing.T) {
	upstream := fakeGigaChat(t, sseFixture)
	defer upstream.Close()
	h := newTestServer(t, upstream.URL)

	reqBody := `{"messages":[{"role":"user","content":"hi"}],"stream":true}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(reqBody))
	req.Header.Set("Authorization", "Bearer secret")
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/event-stream") {
		t.Fatalf("content-type = %q", got)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "data: [DONE]") {
		t.Fatalf("missing DONE marker: %s", body)
	}

	var contents []string
	var finish string
	sc := bufio.NewScanner(strings.NewReader(body))
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data: ") || strings.Contains(line, "[DONE]") {
			continue
		}
		var chunk struct {
			Object  string `json:"object"`
			Choices []struct {
				Delta struct {
					Role    string  `json:"role"`
					Content *string `json:"content"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &chunk); err != nil {
			t.Fatalf("bad chunk %q: %v", line, err)
		}
		if chunk.Object != "chat.completion.chunk" {
			t.Fatalf("object = %q", chunk.Object)
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		if chunk.Choices[0].Delta.Content != nil {
			contents = append(contents, *chunk.Choices[0].Delta.Content)
		}
		if chunk.Choices[0].FinishReason != nil {
			finish = *chunk.Choices[0].FinishReason
		}
	}
	if strings.Join(contents, "") != "Hello" {
		t.Fatalf("streamed content = %q", strings.Join(contents, ""))
	}
	if finish != "stop" {
		t.Fatalf("finish_reason = %q", finish)
	}
}

func TestModelsFallsBackToCatalog(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth" {
			writeTestJSON(w, map[string]interface{}{"access_token": "x", "expires_at": time.Now().Add(time.Hour).UnixMilli()})
			return
		}
		w.WriteHeader(http.StatusBadGateway)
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
	cfg := &config.Config{BaseURL: upstream.URL, DefaultModel: "m", APIKeys: []string{"k"}, MaxBodyBytes: 1 << 20}
	h := New(cfg, client, log.New(io.Discard, "", 0)).Handler()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	req.Header.Set("Authorization", "Bearer k")
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	var list struct {
		Object string `json:"object"`
		Data   []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if list.Object != "list" || len(list.Data) == 0 {
		t.Fatalf("unexpected model list: %s", rec.Body.String())
	}
}

func TestHealthReportsStatus(t *testing.T) {
	upstream := fakeGigaChat(t, "")
	defer upstream.Close()
	h := newTestServer(t, upstream.URL)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["status"] != "ok" {
		t.Fatalf("status field = %v", body["status"])
	}
	if fmt.Sprint(body["upstream"]) != upstream.URL {
		t.Fatalf("upstream = %v", body["upstream"])
	}
}
