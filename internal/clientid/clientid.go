// Package clientid generates the per-installation LUID that identifies a
// specific sensor/dashboard instance to the rendezvous server. It's
// generated once (by internal/config, the first time beacon.json's
// "client_id" field is found missing) and persisted directly in beacon.json
// from then on.
package clientid

import (
	"crypto/rand"
	"encoding/hex"
)

// Generate returns a new random LUID (32 hex characters).
func Generate() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}
