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

func TestLiveSyntheticMachine(t *testing.T) {
	if os.Getenv("LIVE") == "" {
		t.Skip("set LIVE=1")
	}
	dir := t.TempDir()
	c := New(Options{StateDir: dir, UserAgent: "opencode/local"})
	c.writeState("machine_hash", randomHash())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := c.Token(ctx, false); err != nil {
		t.Fatal(err)
	}
	if err := c.Attest(ctx); err != nil {
		t.Logf("attest: %v", err)
	}
	dl := []byte(`{"model":"GigaChat-3.5-Ultra-Reasoning","messages":[{"role":"user","content":"hi"}],"max_tokens":10}`)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, c.GigaChatBase()+"/chat/completions", bytes.NewReader(dl))
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	t.Logf("status=%d body=%s", resp.StatusCode, truncate(string(b), 150))
}
