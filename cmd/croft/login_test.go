package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// A setup can keep a key while a person pastes another one.
func TestKeysAtTheSameTime(t *testing.T) {
	file := filepath.Join(t.TempDir(), "croft", "keys.json")
	var all sync.WaitGroup
	for i := range 20 {
		all.Go(func() {
			if err := addKey(file, fmt.Sprintf("app-%d", i), fmt.Sprintf("key-%d", i)); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	keys, err := loadKeys(file)
	if err != nil || len(keys) != 20 || keys["app-7"] != "key-7" {
		t.Errorf("got %d keys, %v", len(keys), err)
	}
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("others can read the keys: %v, %v", info, err)
	}
}
