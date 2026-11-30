// SPDX-License-Identifier: MIT

// Package scores holds the scoring weights. Changes apply immediately and
// are saved to a JSON file.
package scores

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"sync"
)

// Keys are the known weights, in display order.
var Keys = []string{
	"base", "mx_exists", "smtp_valid", "whitelisted", "new_domain",
	"disposable", "blacklisted", "gibberish", "spam_keywords", "reputation",
}

// Defaults returns the built-in weights. "reputation" is multiplied by the
// domain's spam ratio (0 to 1).
func Defaults() map[string]int {
	return map[string]int{
		"base":          50,
		"mx_exists":     20,
		"gibberish":     -5,
		"smtp_valid":    20,
		"whitelisted":   10,
		"new_domain":    -10,
		"disposable":    -60,
		"blacklisted":   -40,
		"spam_keywords": -20,
		"reputation":    -50,
	}
}

// UnknownKeyError reports a weight name that does not exist.
type UnknownKeyError struct{ Key string }

func (e *UnknownKeyError) Error() string { return "Invalid score key: " + e.Key }

// Store is safe for concurrent use.
type Store struct {
	path string
	mu   sync.RWMutex
	cur  map[string]int
}

// NewMemory returns a store with the default weights that is never saved.
func NewMemory() *Store {
	return &Store{cur: Defaults()}
}

// Open loads custom weights from path over the defaults.
func Open(path string) (*Store, error) {
	s := &Store{path: path, cur: Defaults()}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var custom map[string]int
	if err := json.Unmarshal(b, &custom); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if err := validate(custom); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	maps.Copy(s.cur, custom)
	return s, nil
}

func validate(m map[string]int) error {
	def := Defaults()
	for k := range m {
		if _, ok := def[k]; !ok {
			return &UnknownKeyError{Key: k}
		}
	}
	return nil
}

// Get returns a copy of the weights in effect.
func (s *Store) Get() map[string]int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return maps.Clone(s.cur)
}

// Set saves custom weights; keys left out keep their default value.
// It returns the weights now in effect.
func (s *Store) Set(custom map[string]int) (map[string]int, error) {
	if err := validate(custom); err != nil {
		return nil, err
	}
	return s.apply(custom)
}

// Reset saves and applies the default weights.
func (s *Store) Reset() (map[string]int, error) {
	return s.apply(Defaults())
}

func (s *Store) apply(custom map[string]int) (map[string]int, error) {
	b, err := json.MarshalIndent(custom, "", "    ")
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.path != "" {
		if err := s.save(b); err != nil {
			return nil, err
		}
	}
	next := Defaults()
	maps.Copy(next, custom)
	s.cur = next
	return maps.Clone(next), nil
}

func (s *Store) save(b []byte) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o750); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
