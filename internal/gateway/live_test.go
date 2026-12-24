package gateway

import (
	"context"
	"log"
	"os"
	"testing"
	"time"
)

// TestLiveRegister hits the real vendor gateway. Run with LIVE=1.
func TestLiveRegister(t *testing.T) {
	if os.Getenv("LIVE") == "" {
		t.Skip("set LIVE=1")
	}
	dir := t.TempDir()
	c := New(Options{StateDir: dir, UserAgent: "GigaProxy-test", Debug: true, Logger: log.New(os.Stdout, "probe ", log.LstdFlags|log.Lmicroseconds)})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	t.Log("calling token")
	tok, err := c.Token(ctx, false)
	t.Logf("token=%q err=%v", truncate(tok, 40), err)
	if err != nil {
		t.Fatal(err)
	}
}
