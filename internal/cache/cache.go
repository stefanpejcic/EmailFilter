// SPDX-License-Identifier: MIT

// Package cache is a small size-bounded cache with per-entry expiry.
package cache

import (
	"sync"
	"time"
)

type entry[V any] struct {
	v   V
	exp time.Time
}

// TTL is safe for concurrent use.
type TTL[K comparable, V any] struct {
	mu  sync.Mutex
	max int
	m   map[K]entry[V]
	now func() time.Time
}

// New returns a cache that holds at most size entries.
func New[K comparable, V any](size int) *TTL[K, V] {
	return &TTL[K, V]{max: size, m: make(map[K]entry[V]), now: time.Now}
}

// Get returns the value for k if it has not expired.
func (c *TTL[K, V]) Get(k K) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[k]
	if !ok {
		var zero V
		return zero, false
	}
	if c.now().After(e.exp) {
		delete(c.m, k)
		var zero V
		return zero, false
	}
	return e.v, true
}

// Set stores v for k for the duration ttl.
func (c *TTL[K, V]) Set(k K, v V, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.m[k]; !ok && len(c.m) >= c.max {
		c.evict()
	}
	c.m[k] = entry[V]{v: v, exp: c.now().Add(ttl)}
}

// Len returns the number of entries, expired ones included.
func (c *TTL[K, V]) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.m)
}

// evict drops expired entries, then an eighth of the rest if still full.
func (c *TTL[K, V]) evict() {
	now := c.now()
	for k, e := range c.m {
		if now.After(e.exp) {
			delete(c.m, k)
		}
	}
	n := len(c.m) - c.max + 1 + c.max/8
	for k := range c.m {
		if n <= 0 {
			break
		}
		delete(c.m, k)
		n--
	}
}
