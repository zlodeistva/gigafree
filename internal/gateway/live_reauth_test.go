package gateway

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"testing"
	"time"
)

func TestLiveReauthThenGigaChat(t *testing.T) {
	if os.Getenv("LIVE") == "" {
		t.Skip("set LIVE=1")
	}
	dir := os.Getenv("LIVE_STATE")
	c := New(Options{StateDir: dir, UserAgent: "opencode/local ai-sdk/openai-compatible/1.0.0"})
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	if err := c.Attest(ctx); err != nil {
		t.Logf("attest: %v", err)
	}
	tok, err := c.Token(ctx, true) // force a fresh token after attestation
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("fresh token len=%d", len(tok))
	body := []byte(`{"model":"GigaChat-3.5-Ultra-Reasoning","messages":[{"role":"user","content":"hi"}],"max_tokens":10}`)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, c.GigaChatBase()+"/chat/completions", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	t.Logf("status=%d body=%s", resp.StatusCode, truncate(string(b), 300))
}
