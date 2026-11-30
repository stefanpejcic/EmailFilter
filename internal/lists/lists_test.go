// SPDX-License-Identifier: MIT

package lists

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestStore(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "disposable_domains.txt"), "# comment\nMailinator.com\n\nnot a domain\n")
	writeFile(t, filepath.Join(dir, "blacklisted_domains.txt"), "spamdomain.com\n")

	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Has(Disposable, "mailinator.com") || !s.Has(Disposable, "mx.eu.mailinator.com") {
		t.Fatal("disposable domain or its subdomain not matched")
	}
	if s.Has(Disposable, "notmailinator.com") || s.Has(Disposable, "com") {
		t.Fatal("unrelated domain matched")
	}
	if s.Len(Disposable) != 1 {
		t.Fatalf("invalid line was kept: %d entries", s.Len(Disposable))
	}

	if _, err := s.Add(Whitelist, "SpamDomain.com"); !errors.Is(err, ErrConflict) {
		t.Fatalf("whitelisting a blacklisted domain: %v", err)
	}
	if v, err := s.Add(Whitelist, "Example.COM"); err != nil || v != "example.com" {
		t.Fatalf("Add = %q, %v", v, err)
	}
	if _, err := s.Add(Whitelist, "example.com"); !errors.Is(err, ErrExists) {
		t.Fatalf("duplicate add: %v", err)
	}
	if !s.Has(Whitelist, "example.com") {
		t.Fatal("added domain not visible")
	}
	if _, err := s.Remove(Blacklist, "nope.com"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("remove missing: %v", err)
	}
	if _, err := s.Add(Whitelist, "bad domain"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid domain: %v", err)
	}

	got, _ := os.ReadFile(filepath.Join(dir, "whitelisted_domains.txt"))
	if string(got) != "example.com\n" {
		t.Fatalf("whitelist file = %q", got)
	}

	if err := s.Clear(Blacklist); err != nil {
		t.Fatal(err)
	}
	if s.Has(Blacklist, "spamdomain.com") {
		t.Fatal("cleared list still matches")
	}
	if _, err := s.Items("nope"); !errors.Is(err, ErrUnknownList) {
		t.Fatalf("unknown list: %v", err)
	}
}

func TestSpamKeywords(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.ContainsKeyword("anything") {
		t.Fatal("an empty keyword list matched")
	}
	if _, err := s.Add(SpamKeywords, "Lottery"); err != nil {
		t.Fatal(err)
	}
	if !s.ContainsKeyword("bigLOTTERYwinner") || s.ContainsKeyword("john") {
		t.Fatal("keyword matching is wrong")
	}
}

func TestReloadChanged(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "disposable_domains.txt")
	writeFile(t, path, "a.com\n")
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ReloadChanged(); len(got) != 0 {
		t.Fatalf("unchanged files reloaded: %v", got)
	}
	writeFile(t, path, "a.com\nb.com\n")
	future := time.Now().Add(time.Minute)
	if err := os.Chtimes(path, future, future); err != nil {
		t.Fatal(err)
	}
	got, err := s.ReloadChanged()
	if err != nil || !slices.Equal(got, []string{Disposable}) {
		t.Fatalf("ReloadChanged = %v, %v", got, err)
	}
	if !s.Has(Disposable, "b.com") {
		t.Fatal("reloaded entry missing")
	}
}
