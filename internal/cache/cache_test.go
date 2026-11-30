// SPDX-License-Identifier: MIT

package cache

import (
	"testing"
	"time"
)

func TestTTL(t *testing.T) {
	now := time.Unix(0, 0)
	c := New[string, int](8)
	c.now = func() time.Time { return now }

	c.Set("a", 1, time.Minute)
	if v, ok := c.Get("a"); !ok || v != 1 {
		t.Fatal("fresh entry missing")
	}
	now = now.Add(2 * time.Minute)
	if _, ok := c.Get("a"); ok {
		t.Fatal("expired entry returned")
	}

	for i := range 100 {
		c.Set(string(rune('a'+i)), i, time.Hour)
	}
	if c.Len() > 8 {
		t.Fatalf("cache grew to %d entries", c.Len())
	}
}
