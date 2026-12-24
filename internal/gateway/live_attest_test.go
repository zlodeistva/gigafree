package gateway

import (
	"context"
	"log"
	"os"
	"testing"
	"time"
)

func TestLiveAttest(t *testing.T) {
	if os.Getenv("LIVE") == "" {
		t.Skip("set LIVE=1")
	}
	dir := os.Getenv("LIVE_STATE")
	if dir == "" {
		t.Fatal("LIVE_STATE required")
	}
	c := New(Options{StateDir: dir, UserAgent: "opencode/1.0.20261126", Debug: true, Logger: log.New(os.Stdout, "attest ", log.LstdFlags|log.Lmicroseconds)})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := c.Token(ctx, false); err != nil {
		t.Fatal(err)
	}
	if err := c.Attest(ctx); err != nil {
		t.Fatalf("attest: %v", err)
	}
	t.Log("attested")
}
