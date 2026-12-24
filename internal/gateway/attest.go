package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"
)

// attestInterval mirrors the app's six-hour attestation cadence.
const attestInterval = 6 * time.Hour

// Attest proves possession of the install key bound into the token. The
// gateway records the proof. It is a no-op when the token is not key-bound
// or when a recent attempt is still fresh.
func (c *Client) Attest(ctx context.Context) error {
	c.mu.Lock()
	tok := c.token
	last, _ := strconv.ParseInt(c.readState("attest_at"), 10, 64)
	c.mu.Unlock()
	if tok == "" || time.Since(time.Unix(last, 0)) < attestInterval {
		return nil
	}
	kp, err := loadOrCreateKeypair(c.statePath("install_key.json"))
	if err != nil {
		return err
	}
	if fingerprint(kp) != tokenFingerprint(tok) {
		return nil
	}
	base := c.base()
	proof, err := kp.proof(http.MethodPost, base+"/install/attest", tok, time.Now())
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/install/attest", nil)
	if err != nil {
		return err
	}
	c.setCommonHeaders(req, true)
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("DPoP", proof)
	resp, err := c.reg.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("gateway: attest HTTP %d: %s", resp.StatusCode, truncate(string(body), 200))
	}
	c.writeState("attest_at", strconv.FormatInt(time.Now().Unix(), 10))
	return nil
}

func fingerprint(k *keypair) string {
	pub := k.priv.PublicKey
	raw := append([]byte{4}, pub.X.Bytes()...)
	raw = append(raw, pub.Y.Bytes()...)
	return b64(sha256Sum(raw))
}

func tokenFingerprint(token string) string {
	parts := splitToken(token)
	if len(parts) != 3 {
		return ""
	}
	payload, err := unb64(parts[1])
	if err != nil {
		return ""
	}
	var claims struct {
		Cnf struct {
			Jkt string `json:"jkt"`
		} `json:"cnf"`
	}
	if json.Unmarshal(payload, &claims) != nil {
		return ""
	}
	return claims.Cnf.Jkt
}
