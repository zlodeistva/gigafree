package api

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"gigafree/internal/config"
	"gigafree/internal/gateway"
	"gigafree/internal/gigachat"
)

// TestLiveGatewayAdmission checks that a freshly registered synthetic install
// is admitted to the vendor gateway's model endpoint. Run with LIVE=1.
func TestLiveGatewayAdmission(t *testing.T) {
	if os.Getenv("LIVE") == "" {
		t.Skip("set LIVE=1")
	}
	gw := gateway.New(gateway.Options{
		StateDir:  t.TempDir(),
		UserAgent: gateway.ChatUserAgent,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	if _, err := gw.Token(ctx, false); err != nil {
		t.Fatal(err)
	}
	if err := gw.Attest(ctx); err != nil {
		t.Logf("attest: %v", err)
	}
	// A fresh install is provisioned for GigaChat-4-Reasoning by its first /me
	// call (main.go does this at startup); without it the model returns 404.
	if _, err := gw.FetchBudget(ctx); err != nil {
		t.Fatalf("budget: %v", err)
	}

	client, err := gigachat.New(gigachat.Options{
		BaseURL:   gateway.DefaultURL() + "/gigachat",
		UserAgent: gateway.ChatUserAgent,
	})
	if err != nil {
		t.Fatal(err)
	}
	client.SetGateway(gw.HTTP(), gw.Token)

	cfg := &config.Config{
		Addr:         ":0",
		BaseURL:      gateway.DefaultURL() + "/gigachat",
		DefaultModel: "gigachat-4",
		APIKeys:      []string{"test"},
		MaxBodyBytes: 1 << 20,
		Mode:         "gateway",
	}
	srv := New(cfg, client, log.New(io.Discard, "", 0))
	srv.EnableGateway(gw)

	body := `{"model":"gigachat-4","messages":[{"role":"user","content":"hi"}],"max_tokens":100}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer test")
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("gateway admission status = %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Choices []struct {
			Message struct {
				Role             string `json:"role"`
				Content          string `json:"content"`
				ReasoningContent string `json:"reasoning_content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Choices) != 1 || out.Choices[0].Message.Role != "assistant" {
		t.Fatalf("unexpected response: %s", rec.Body.String())
	}
}
