package gateway

import (
	"crypto/rand"
	"encoding/hex"
)

// newUUID returns a random RFC 4122 version 4 UUID.
func newUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("gateway: no entropy: " + err.Error())
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return hex.EncodeToString(b[0:4]) + "-" +
		hex.EncodeToString(b[4:6]) + "-" +
		hex.EncodeToString(b[6:8]) + "-" +
		hex.EncodeToString(b[8:10]) + "-" +
		hex.EncodeToString(b[10:16])
}

// randomHash returns 32 random bytes as hex — the synthetic machine hash the
// app mints when the OS machine id is unreadable.
func randomHash() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("gateway: no entropy: " + err.Error())
	}
	return hex.EncodeToString(b[:])
}
