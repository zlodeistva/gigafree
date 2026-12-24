package gateway

import (
	"bytes"
	"context"
	"os"
	"testing"
	"time"
)

func TestLiveRegisterBody(t *testing.T) {
	if os.Getenv("LIVE") == "" {
		t.Skip("set LIVE=1")
	}
	dir := t.TempDir()
	c := New(Options{StateDir: dir, UserAgent: "opencode/local"})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	kp, _ := loadOrCreateKeypair(dir + "/install_key.json")
	hash := c.machineHash()
	body := []byte(`{"deviceId":"` + c.deviceID() + `","machineHash":"` + hash + `","platform":"linux","version":"1.0.20261126","product":"multitool"}`)
	proof, _ := kp.proof("POST", DefaultBases[0]+"/register/v2", hash, time.Now())
	resp, payload, err := c.sendRegister(ctx, "/register/v2", body, kp)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("status=%d proofLen=%d body=%s", resp.StatusCode, len(proof), string(payload))
	_ = bytes.MinRead
}
