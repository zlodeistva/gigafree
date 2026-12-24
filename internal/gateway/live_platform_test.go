package gateway

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"testing"
	"time"
)

func TestLivePlatformGigaChat(t *testing.T) {
	if os.Getenv("LIVE") == "" {
		t.Skip("set LIVE=1")
	}
	for _, platform := range []string{"win32", "darwin", "linux"} {
		dir := t.TempDir()
		c := New(Options{StateDir: dir, Platform: platform, UserAgent: "opencode/local ai-sdk/openai-compatible/1.0.0"})
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		tok, err := c.Token(ctx, false)
		if err != nil {
			t.Logf("%s register: %v", platform, err)
			cancel()
			continue
		}
		_ = c.Attest(ctx)
		body := []byte(`{"model":"GigaChat-3.5-Ultra-Reasoning","messages":[{"role":"user","content":"hi"}],"max_tokens":10}`)
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, c.GigaChatBase()+"/chat/completions", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := c.HTTP().Do(req)
		if err != nil {
			t.Logf("%s request: %v", platform, err)
			cancel()
			continue
		}
		buf := new(bytes.Buffer)
		buf.ReadFrom(resp.Body)
		resp.Body.Close()
		t.Logf("%s status=%d body=%s", platform, resp.StatusCode, truncate(buf.String(), 120))
		cancel()
	}
}
