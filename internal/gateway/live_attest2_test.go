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

func TestLiveAttestBody(t *testing.T) {
	if os.Getenv("LIVE") == "" {
		t.Skip("set LIVE=1")
	}
	dir := os.Getenv("LIVE_STATE")
	kp, err := loadOrCreateKeypair(dir + "/install_key.json")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(dir + "/install_token")
	tok := string(bytes.TrimSpace(raw))
	url := "https://gw.gigatool.app/install/attest"
	proof, _ := kp.proof(http.MethodPost, url, tok, time.Now())
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, url, nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("DPoP", proof)
	req.Header.Set("x-gigatool-version", "1.0.20261126")
	req.Header.Set("User-Agent", "opencode/local")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	t.Logf("status=%d headers=%v body=%s", resp.StatusCode, resp.Header, string(b))
}
