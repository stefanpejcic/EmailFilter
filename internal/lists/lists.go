// SPDX-License-Identifier: MIT

// Package lists keeps the whitelist, blacklist, disposable domains and spam
// keywords in memory and writes every change back to its text file.
package lists

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/stefanpejcic/emailfilter/internal/email"
)

// List names, as used in the API.
const (
	Whitelist    = "whitelist"
	Blacklist    = "blacklist"
	Disposable   = "disposable"
	SpamKeywords = "spam_keywords"
)

// Names lists every list in a stable order.
var Names = []string{Whitelist, Blacklist, Disposable, SpamKeywords}

var files = map[string]string{
	Whitelist:    "whitelisted_domains.txt",
	Blacklist:    "blacklisted_domains.txt",
	Disposable:   "disposable_domains.txt",
	SpamKeywords: "spam_keywords.txt",
}

// Errors returned by Store methods.
var (
	ErrUnknownList = errors.New("list not found")
	ErrExists      = errors.New("already in list")
	ErrNotFound    = errors.New("not in list")
	ErrConflict    = errors.New("in the opposite list")
	ErrInvalid     = errors.New("invalid entry")
)

type list struct {
	path  string
	items map[string]struct{}
	mod   time.Time
	size  int64
}

// Store holds all lists. It is safe for concurrent use.
type Store struct {
	mu       sync.RWMutex
	lists    map[string]*list
	keywords []string
}

// Open loads every list from dir. A missing file is an empty list.
func Open(dir string) (*Store, error) {
	s := &Store{lists: make(map[string]*list, len(files))}
	for _, name := range Names {
		l, err := load(name, filepath.Join(dir, files[name]))
		if err != nil {
			return nil, err
		}
		s.lists[name] = l
	}
	s.rebuildKeywords()
	return s, nil
}

// NewMemory returns a store with the given entries that is never saved,
// for the browser demo. Changes stay in memory.
func NewMemory(entries map[string][]string) *Store {
	s := &Store{lists: make(map[string]*list, len(files))}
	for _, name := range Names {
		l := &list{items: map[string]struct{}{}}
		for _, it := range entries[name] {
			it = strings.TrimSpace(it)
			if it == "" || it[0] == '#' {
				continue
			}
			if v, err := normalize(name, it); err == nil {
				l.items[v] = struct{}{}
			}
		}
		s.lists[name] = l
	}
	s.rebuildKeywords()
	return s
}

func load(name, path string) (*list, error) {
	l := &list{path: path, items: map[string]struct{}{}}
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return l, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	l.mod, l.size = fi.ModTime(), fi.Size()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' {
			continue
		}
		if v, err := normalize(name, line); err == nil {
			l.items[v] = struct{}{}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return l, nil
}

func normalize(name, item string) (string, error) {
	if name == SpamKeywords {
		v := strings.ToLower(strings.TrimSpace(item))
		if v == "" {
			return "", fmt.Errorf("%w: empty keyword", ErrInvalid)
		}
		return v, nil
	}
	d, err := email.CanonicalDomain(item)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	return d, nil
}

func opposite(name string) string {
	switch name {
	case Whitelist:
		return Blacklist
	case Blacklist:
		return Whitelist
	}
	return ""
}

// Has reports whether domain or one of its parent domains is in the list,
// so an entry for mailinator.com also matches mx.mailinator.com.
func (s *Store) Has(name, domain string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	l := s.lists[name]
	if l == nil {
		return false
	}
	for d := domain; strings.Contains(d, "."); {
		if _, ok := l.items[d]; ok {
			return true
		}
		d = d[strings.IndexByte(d, '.')+1:]
	}
	return false
}

// ContainsKeyword reports whether the local part contains a spam keyword.
func (s *Store) ContainsKeyword(local string) bool {
	local = strings.ToLower(local)
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, k := range s.keywords {
		if strings.Contains(local, k) {
			return true
		}
	}
	return false
}

// Items returns the sorted entries of a list.
func (s *Store) Items(name string) ([]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	l := s.lists[name]
	if l == nil {
		return nil, ErrUnknownList
	}
	return l.sorted(), nil
}

// Len returns the number of entries in a list.
func (s *Store) Len(name string) int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if l := s.lists[name]; l != nil {
		return len(l.items)
	}
	return 0
}

// Add adds an entry and returns its normalized form. A domain that is on
// the opposite list (whitelist and blacklist) is refused with ErrConflict.
func (s *Store) Add(name, item string) (string, error) {
	v, err := normalize(name, item)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.lists[name]
	if l == nil {
		return "", ErrUnknownList
	}
	if _, ok := l.items[v]; ok {
		return v, ErrExists
	}
	if opp := opposite(name); opp != "" {
		if _, ok := s.lists[opp].items[v]; ok {
			return v, ErrConflict
		}
	}
	l.items[v] = struct{}{}
	if err := l.write(); err != nil {
		delete(l.items, v)
		return v, err
	}
	s.changed(name)
	return v, nil
}

// Remove removes an entry and returns its normalized form.
func (s *Store) Remove(name, item string) (string, error) {
	v, err := normalize(name, item)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.lists[name]
	if l == nil {
		return "", ErrUnknownList
	}
	if _, ok := l.items[v]; !ok {
		return v, ErrNotFound
	}
	delete(l.items, v)
	if err := l.write(); err != nil {
		l.items[v] = struct{}{}
		return v, err
	}
	s.changed(name)
	return v, nil
}

// Clear removes every entry from a list.
func (s *Store) Clear(name string) error {
	_, err := s.Replace(name, nil)
	return err
}

// Replace sets the entries of a list, skipping invalid ones, and returns
// how many were kept.
func (s *Store) Replace(name string, items []string) (int, error) {
	next := make(map[string]struct{}, len(items))
	for _, it := range items {
		it = strings.TrimSpace(it)
		if it == "" || it[0] == '#' {
			continue
		}
		if v, err := normalize(name, it); err == nil {
			next[v] = struct{}{}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.lists[name]
	if l == nil {
		return 0, ErrUnknownList
	}
	old := l.items
	l.items = next
	if err := l.write(); err != nil {
		l.items = old
		return 0, err
	}
	s.changed(name)
	return len(next), nil
}

// ReloadChanged reloads lists whose files were changed by something else,
// such as git pull or a cron job, and returns their names.
func (s *Store) ReloadChanged() ([]string, error) {
	type pending struct{ name, path string }
	var todo []pending
	s.mu.RLock()
	for _, name := range Names {
		l := s.lists[name]
		if l.path == "" {
			continue
		}
		fi, err := os.Stat(l.path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if !l.mod.IsZero() {
				todo = append(todo, pending{name, l.path})
			}
		case err != nil:
		case !fi.ModTime().Equal(l.mod) || fi.Size() != l.size:
			todo = append(todo, pending{name, l.path})
		}
	}
	s.mu.RUnlock()

	var reloaded []string
	for _, p := range todo {
		l, err := load(p.name, p.path)
		if err != nil {
			return reloaded, err
		}
		s.mu.Lock()
		s.lists[p.name] = l
		s.changed(p.name)
		s.mu.Unlock()
		reloaded = append(reloaded, p.name)
	}
	return reloaded, nil
}

// changed is called with s.mu held for writing.
func (s *Store) changed(name string) {
	if name == SpamKeywords {
		s.rebuildKeywords()
	}
}

func (s *Store) rebuildKeywords() {
	s.keywords = s.lists[SpamKeywords].sorted()
}

func (l *list) sorted() []string {
	out := make([]string, 0, len(l.items))
	for k := range l.items {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// write replaces the file atomically, so readers never see half a list.
// A list without a file (NewMemory) is not saved.
func (l *list) write() error {
	if l.path == "" {
		return nil
	}
	dir := filepath.Dir(l.path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(l.path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	w := bufio.NewWriter(tmp)
	for _, k := range l.sorted() {
		// write errors are reported by Flush below
		_, _ = w.WriteString(k)
		_ = w.WriteByte('\n')
	}
	if err := errors.Join(w.Flush(), tmp.Chmod(0o644), tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), l.path); err != nil {
		return err
	}
	fi, err := os.Stat(l.path)
	if err != nil {
		return err
	}
	l.mod, l.size = fi.ModTime(), fi.Size()
	return nil
}
