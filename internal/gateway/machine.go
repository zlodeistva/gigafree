package gateway

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
)

// machineHashSalt is the prefix the app hashes with the machine id.
const machineHashSalt = "gigatool-register-v2|"

// MachineID returns the current fake machine ID.
func (c *Client) MachineID() string {
	return c.fakeMachineID()
}

// fakeMachineID returns a generated fake machine id (32 lowercase hex characters).
// It never touches real OS identifiers (/etc/machine-id, Windows registry, ioreg).
// If an override is provided in GIGAFREE_MACHINE_ID or GIGAPROXY_MACHINE_ID, that is used.
// Otherwise, a cryptographically random 32-hex ID is generated and saved to state.
func (c *Client) fakeMachineID() string {
	if id := c.machineIDOverride(); id != "" {
		return id
	}
	if id := c.readState("fake_machine_id"); id != "" {
		return id
	}
	// Also check legacy state name if present
	if id := c.readState("machine_id"); id != "" {
		return id
	}

	return c.generateNewFakeMachineID()
}

func (c *Client) machineIDOverride() string {
	c.mu.Lock()
	override := c.overrideMachineID
	c.mu.Unlock()
	if override != "" {
		return override
	}
	for _, name := range []string{"GIGAFREE_MACHINE_ID", "GIGAPROXY_MACHINE_ID"} {
		if env := strings.TrimSpace(os.Getenv(name)); env != "" {
			return strings.ToLower(env)
		}
	}
	return ""
}

// generateNewFakeMachineID creates a new random 32-hex machine id,
// records it in state, updates the machine hash, and returns it.
func (c *Client) generateNewFakeMachineID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("gateway: entropy failure: " + err.Error())
	}
	id := hex.EncodeToString(b[:])
	c.mu.Lock()
	c.overrideMachineID = id
	c.mu.Unlock()
	c.writeState("fake_machine_id", id)
	c.clearState("machine_id")
	h := hashMachineID(id)
	c.writeState("machine_hash", h)
	return id
}

// machineHash returns the stable registration machine hash:
// sha256("gigatool-register-v2|" + fakeMachineID).
func (c *Client) machineHash() string {
	if id := c.machineIDOverride(); id != "" {
		h := hashMachineID(id)
		if h != "" {
			c.writeState("machine_hash", h)
		}
		return h
	}
	if h := c.readState("machine_hash"); h != "" {
		return h
	}
	fakeID := c.fakeMachineID()
	h := hashMachineID(fakeID)
	if h == "" {
		h = randomHash()
	}
	c.writeState("machine_hash", h)
	return h
}

func hashMachineID(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(machineHashSalt + raw))
	return hex.EncodeToString(sum[:])
}
