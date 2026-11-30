// SPDX-License-Identifier: MIT

package scores

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config", "scores.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.Get()["base"] != 50 {
		t.Fatal("defaults not loaded")
	}

	var unk *UnknownKeyError
	if _, err := s.Set(map[string]int{"nope": 1}); !errors.As(err, &unk) || unk.Key != "nope" {
		t.Fatalf("unknown key: %v", err)
	}

	cur, err := s.Set(map[string]int{"base": 40})
	if err != nil || cur["base"] != 40 || cur["mx_exists"] != 20 {
		t.Fatalf("Set = %v, %v", cur, err)
	}
	if s.Get()["base"] != 40 {
		t.Fatal("new weights not applied immediately")
	}

	s2, err := Open(path)
	if err != nil || s2.Get()["base"] != 40 {
		t.Fatalf("not persisted: %v", err)
	}

	if _, err := s.Reset(); err != nil || s.Get()["base"] != 50 {
		t.Fatalf("Reset: %v", err)
	}
}

func TestOpenRejectsBadFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scores.json")
	write := func(s string) {
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"base": "high"}`)
	if _, err := Open(path); err == nil {
		t.Fatal("a non-integer weight was accepted")
	}
	write(`{"bse": 10}`)
	if _, err := Open(path); err == nil {
		t.Fatal("an unknown weight was accepted")
	}
}
