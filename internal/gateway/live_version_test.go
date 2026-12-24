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

func TestLiveRegisteredVersions(t *testing.T) {
	if os.Getenv("LIVE") == "" {
		t.Skip("set LIVE=1")
	}
	for _, v := range []string{"1.0.20261010", "1.0.20261009", "1.0.20261120", "1.0.20261126"} {
		dir := t.TempDir()
		c := New(Options{StateDir: dir, Version: v, UserAgent: "opencode/local"})
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		tok, err := c.Token(ctx, false)
		if err != nil {
			t.Logf("v=%s register: %v", v, err)
			cancel()
			continue
		}
		dl := []byte(`{"model":"GigaChat-3.5-Ultra-Reasoning","messages":[{"role":"user","content":"hi"}],"max_tokens":10}`)
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, c.GigaChatBase()+"/chat/completions", bytes.NewReader(dl))
		req.Header.Set("Content-Type", "application/json")
		resp, err := c.HTTP().Do(req)
		if err != nil {
			t.Logf("v=%s request: %v", v, err)
			cancel()
			continue
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		_ = tok
		t.Logf("v=%s status=%d body=%s", v, resp.StatusCode, truncate(string(b), 100))
		cancel()
	}
}
