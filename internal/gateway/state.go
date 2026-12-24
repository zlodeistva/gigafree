package gateway

import (
	"os"
	"path/filepath"
	"strings"
)

// state reads and writes the small identity files shared by runs. Everything
// lives under one directory with mode 0700; the token file is 0600.
func (c *Client) statePath(name string) string {
	if c.stateDir == "" {
		return ""
	}
	return filepath.Join(c.stateDir, name)
}

func (c *Client) readState(name string) string {
	p := c.statePath(name)
	if p == "" {
		return ""
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func (c *Client) writeState(name, value string) {
	p := c.statePath(name)
	if p == "" || value == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	_ = os.WriteFile(p, []byte(value+"\n"), 0o600)
}

func (c *Client) clearState(name string) {
	if p := c.statePath(name); p != "" {
		_ = os.Remove(p)
	}
}

func (c *Client) deviceID() string {
	if id := c.readState("device_id"); id != "" {
		return id
	}
	id := newUUID()
	c.writeState("device_id", id)
	return id
}
