package config

import "crypto/subtle"

// subtleEqual compares two secrets without leaking length-independent timing.
func subtleEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
