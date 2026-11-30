// SPDX-License-Identifier: MIT

package reputation

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestRatioAndPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "reputation.json")
	s, err := Open(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	// reports before any check do not count until the domain is checked
	for range 20 {
		s.MarkSpam("bad.com")
	}
	if r := s.Get("bad.com").Ratio(); r != 0 {
		t.Fatalf("ratio without checks = %v", r)
	}
	if r := s.Check("bad.com", true); r != 1 {
		t.Fatalf("ratio is not capped at 1: %v", r)
	}
	s.Check("good.com", true)
	s.Check("good.com", true)
	s.MarkSpam("good.com")
	if r := s.Check("good.com", false); r != 0.5 {
		t.Fatalf("ratio = %v, want 0.5", r)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx, time.Hour, func(err error) { t.Error(err) }); close(done) }()
	cancel()
	<-done

	s2, err := Open(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := s2.Get("good.com"); got != (Entry{Checks: 2, Spam: 1}) {
		t.Fatalf("after reload: %+v", got)
	}
	if !s2.Reset("bad.com") || s2.Get("bad.com") != (Entry{}) {
		t.Fatal("Reset did not forget the domain")
	}
}

func TestLimit(t *testing.T) {
	s, _ := Open(filepath.Join(t.TempDir(), "r.json"), 2)
	s.Check("a.com", true)
	s.Check("b.com", true)
	s.Check("c.com", true)
	if s.Len() != 2 || s.Get("c.com").Checks != 0 {
		t.Fatal("checks beyond the limit were tracked")
	}
	s.MarkSpam("c.com")
	if s.Len() != 2 || s.Get("c.com").Spam != 1 {
		t.Fatal("a spam report did not make room")
	}
}
