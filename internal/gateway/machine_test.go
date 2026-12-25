package gateway

import (
	"encoding/hex"
	"os"
	"testing"
)

func TestFakeMachineIDGeneration(t *testing.T) {
	c := New(Options{StateDir: t.TempDir()})
	id1 := c.fakeMachineID()
	if len(id1) != 32 {
		t.Fatalf("expected 32 hex chars, got %d (%q)", len(id1), id1)
	}
	if _, err := hex.DecodeString(id1); err != nil {
		t.Fatalf("invalid hex: %v", err)
	}

	// Should persist in state
	id2 := c.fakeMachineID()
	if id1 != id2 {
		t.Fatalf("fake machine ID must be stable in state: %q != %q", id1, id2)
	}

	hash1 := c.machineHash()
	if len(hash1) != 64 {
		t.Fatalf("expected 64 hex chars for sha256 hash, got %d (%q)", len(hash1), hash1)
	}
	hash2 := c.machineHash()
	if hash1 != hash2 {
		t.Fatalf("machine hash must be stable in state: %q != %q", hash1, hash2)
	}
}

func TestFakeMachineIDEnvOverride(t *testing.T) {
	const custom = "fedcba9876543210fedcba9876543210"
	os.Setenv("GIGAFREE_MACHINE_ID", custom)
	defer os.Unsetenv("GIGAFREE_MACHINE_ID")

	c := New(Options{StateDir: t.TempDir()})
	id := c.fakeMachineID()
	if id != custom {
		t.Fatalf("expected env override %q, got %q", custom, id)
	}
}

func TestFakeMachineIDEnvOverrideWinsOverPersistedState(t *testing.T) {
	dir := t.TempDir()
	c := New(Options{StateDir: dir})
	if persisted := c.fakeMachineID(); persisted == "" {
		t.Fatal("expected a persisted machine id")
	}
	const custom = "fedcba9876543210fedcba9876543210"
	t.Setenv("GIGAFREE_MACHINE_ID", custom)
	c2 := New(Options{StateDir: dir})
	if id := c2.fakeMachineID(); id != custom {
		t.Fatalf("expected env override %q, got %q", custom, id)
	}
	if got, want := c2.machineHash(), hashMachineID(custom); got != want {
		t.Fatalf("machine hash must follow env override: got %q, want %q", got, want)
	}
}

func TestGenerateNewFakeMachineIDRotates(t *testing.T) {
	dir := t.TempDir()
	c := New(Options{StateDir: dir})
	id1 := c.fakeMachineID()
	hash1 := c.machineHash()

	id2 := c.generateNewFakeMachineID()
	hash2 := c.machineHash()

	if id1 == id2 {
		t.Fatalf("new machine ID must differ from previous: %q == %q", id1, id2)
	}
	if hash1 == hash2 {
		t.Fatalf("new machine hash must differ: %q == %q", hash1, hash2)
	}
	if len(id2) != 32 {
		t.Fatalf("expected 32 hex chars, got %d", len(id2))
	}
	// After rotation, fakeMachineID must return the new ID
	if c.fakeMachineID() != id2 {
		t.Fatalf("fakeMachineID must return the rotated ID: got %q, want %q", c.fakeMachineID(), id2)
	}
}
