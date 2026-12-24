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

func TestStreamUsesDefaultModelWhenRequestOmitsIt(t *testing.T) {
	upstream := fakeGigaChat(t, sseFixture)
	defer upstream.Close()
	h := newTestServer(t, upstream.URL)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
		strings.NewReader(`{"messages":[{"role":"user","content":"hi"}],"stream":true}`))
	req.Header.Set("Authorization", "Bearer secret")
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var first struct {
		Model string `json:"model"`
	}
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		if strings.HasPrefix(line, "data: ") && !strings.Contains(line, "[DONE]") {
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &first); err != nil {
				t.Fatalf("decode chunk: %v", err)
			}
			break
		}
	}
	if first.Model != "gigachat-4" {
		t.Fatalf("stream chunks must carry the default model, got %q", first.Model)
	}
}

func TestFunctionCallResponseBecomesToolCall(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth":
			writeTestJSON(w, map[string]interface{}{"access_token": "t", "expires_at": time.Now().Add(time.Hour).UnixMilli()})
		case "/chat/completions":
			var body map[string]interface{}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["function_call"] == nil {
				t.Errorf("function_call missing: %#v", body)
			}
			writeTestJSON(w, map[string]interface{}{
				"choices": []interface{}{map[string]interface{}{
					"index": 0,
					"message": map[string]interface{}{
						"role":          "assistant",
						"content":       "",
						"function_call": map[string]interface{}{"name": "get_weather", "arguments": map[string]interface{}{"city": "Paris"}},
					},
					"finish_reason": "function_call",
				}},
			})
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
	cfg := &config.Config{BaseURL: upstream.URL, DefaultModel: "gigachat-4", APIKeys: []string{"k"}, MaxBodyBytes: 1 << 20}
	h := New(cfg, client, log.New(io.Discard, "", 0)).Handler()

	body := `{
		"messages":[{"role":"user","content":"weather?"}],
		"tools":[{"type":"function","function":{"name":"get_weather","parameters":{"type":"object"}}}]
	}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer k")
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				ToolCalls []struct {
					ID       string `json:"id"`
					Type     string `json:"type"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(resp.Choices) != 1 || resp.Choices[0].FinishReason != "tool_calls" {
		t.Fatalf("finish_reason must be tool_calls: %s", rec.Body.String())
	}
	calls := resp.Choices[0].Message.ToolCalls
	if len(calls) != 1 || calls[0].Function.Name != "get_weather" || calls[0].Type != "function" {
		t.Fatalf("unexpected tool calls: %#v", calls)
	}
	if calls[0].ID == "" || !strings.HasPrefix(calls[0].ID, "call_") {
		t.Fatalf("tool call needs a generated id, got %q", calls[0].ID)
	}
	if calls[0].Function.Arguments != `{"city":"Paris"}` {
		t.Fatalf("arguments must be a JSON string, got %q", calls[0].Function.Arguments)
	}
}
