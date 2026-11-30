// SPDX-License-Identifier: MIT

// Package reputation counts checks and spam reports per domain. Counters
// live in memory and are saved to a JSON file periodically and on shutdown.
package reputation

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Entry is the reputation of one domain.
type Entry struct {
	Checks int64 `json:"checks"`
	Spam   int64 `json:"spam"`
}

// Ratio is spam reports per check, capped at 1.
func (e Entry) Ratio() float64 {
	if e.Checks <= 0 || e.Spam <= 0 {
		return 0
	}
	return min(1, float64(e.Spam)/float64(e.Checks))
}

// Store is safe for concurrent use.
type Store struct {
	path  string
	max   int
	mu    sync.Mutex
	m     map[string]*Entry
	dirty bool
}

// NewMemory returns a store that is never saved.
func NewMemory(limit int) *Store {
	return &Store{max: limit, m: map[string]*Entry{}}
}

// Open loads the store from path. A missing file is an empty store.
// limit caps how many domains are tracked; 0 means no limit.
func Open(path string, limit int) (*Store, error) {
	s := &Store{path: path, max: limit, m: map[string]*Entry{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if len(b) > 0 {
		if err := json.Unmarshal(b, &s.m); err != nil {
			return nil, &os.PathError{Op: "parse", Path: path, Err: err}
		}
	}
	for k, v := range s.m {
		if v == nil {
			delete(s.m, k)
		}
	}
	return s, nil
}

// Check records a check of domain when record is true and returns the
// domain's spam ratio after it.
func (s *Store) Check(domain string, record bool) float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.m[domain]
	if record {
		if e == nil && !s.full() {
			e = &Entry{}
			s.m[domain] = e
		}
		if e != nil {
			e.Checks++
			s.dirty = true
		}
	}
	if e == nil {
		return 0
	}
	return e.Ratio()
}

// MarkSpam records a spam report for domain.
func (s *Store) MarkSpam(domain string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.m[domain]
	if e == nil {
		if s.full() && !s.evictClean() {
			return
		}
		e = &Entry{}
		s.m[domain] = e
	}
	e.Spam++
	s.dirty = true
}

// Get returns the entry for domain.
func (s *Store) Get(domain string) Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.m[domain]; e != nil {
		return *e
	}
	return Entry{}
}

// Reset forgets a domain, for example after false spam reports.
func (s *Store) Reset(domain string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.m[domain]; !ok {
		return false
	}
	delete(s.m, domain)
	s.dirty = true
	return true
}

// Len returns the number of tracked domains.
func (s *Store) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.m)
}

func (s *Store) full() bool { return s.max > 0 && len(s.m) >= s.max }

// evictClean drops one domain without spam reports to make room.
func (s *Store) evictClean() bool {
	for k, e := range s.m {
		if e.Spam == 0 {
			delete(s.m, k)
			return true
		}
	}
	return false
}

// Save writes the store if it changed since the last save.
func (s *Store) Save() error {
	s.mu.Lock()
	if !s.dirty || s.path == "" {
		s.mu.Unlock()
		return nil
	}
	b, err := json.Marshal(s.m)
	s.dirty = false
	s.mu.Unlock()
	if err == nil {
		err = writeAtomic(s.path, b)
	}
	if err != nil {
		s.mu.Lock()
		s.dirty = true
		s.mu.Unlock()
	}
	return err
}

// Run saves every interval until ctx is done, then saves one last time.
func (s *Store) Run(ctx context.Context, interval time.Duration, onError func(error)) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			if err := s.Save(); err != nil {
				onError(err)
			}
		case <-ctx.Done():
			if err := s.Save(); err != nil {
				onError(err)
			}
			return
		}
	}
}

func writeAtomic(path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(b)
	if err := errors.Join(err, tmp.Chmod(0o600), tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
