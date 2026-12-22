// Package approvaltest makes approvals quick for tests.
package approvaltest

import (
	"crypto/pbkdf2"
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// Save saves a password with one round instead of 600,000. Croft reads the
// number of rounds from the file, so checking the password is quick as well.
func Save(t *testing.T, file, password string) {
	t.Helper()
	salt := []byte("only for a test.")
	hash, err := pbkdf2.Key(sha256.New, password, salt, 1, sha256.Size)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(map[string]any{"salt": salt, "rounds": 1, "hash": hash})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
}
