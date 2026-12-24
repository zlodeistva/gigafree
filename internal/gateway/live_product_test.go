package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"testing"
	"time"
)

func TestLiveProducts(t *testing.T) {
	if os.Getenv("LIVE") == "" {
		t.Skip("set LIVE=1")
	}
	for _, product := range []string{"opencode", "multitool-desktop", "sidecar", "desktop", "gigachat"} {
		dir := t.TempDir()
		c := New(Options{StateDir: dir, UserAgent: "opencode/local"})
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		kp, _ := loadOrCreateKeypair(dir + "/install_key.json")
		hash := c.machineHash()
		body, _ := json.Marshal(map[string]string{"deviceId": c.deviceID(), "machineHash": hash, "platform": "linux", "version": DefaultVersion, "product": product})
		resp, payload, err := c.sendRegister(ctx, "/register/v2", body, kp)
		if err != nil || resp.StatusCode != 200 {
			t.Logf("product=%s register err=%v", product, err)
			cancel()
			continue
		}
		var out struct {
			Token string `json:"token"`
		}
		json.Unmarshal(payload, &out)
		dl := []byte(`{"model":"GigaChat-3.5-Ultra-Reasoning","messages":[{"role":"user","content":"hi"}],"max_tokens":10}`)
		r, _ := http.NewRequestWithContext(ctx, http.MethodPost, c.GigaChatBase()+"/chat/completions", bytes.NewReader(dl))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+out.Token)
		r2, err := c.HTTP().Do(r)
		if err != nil {
			t.Logf("product=%s req err=%v", product, err)
			cancel()
			continue
		}
		b, _ := io.ReadAll(r2.Body)
		r2.Body.Close()
		t.Logf("product=%-18s status=%d body=%s", product, r2.StatusCode, truncate(string(b), 90))
		cancel()
	}
}
