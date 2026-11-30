// SPDX-License-Identifier: MIT

package httpapi

import (
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// clientIP returns the address of the client. X-Forwarded-For is only
// believed when the connection comes from a trusted proxy, and then only up
// to the first hop that is not itself a trusted proxy.
func clientIP(r *http.Request, trusted []netip.Prefix) netip.Addr {
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	ip := ap.Addr().Unmap()
	if !isTrusted(ip, trusted) {
		return ip
	}
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		a, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			break
		}
		ip = a.Unmap()
		if !isTrusted(ip, trusted) {
			break
		}
	}
	return ip
}

func isTrusted(ip netip.Addr, trusted []netip.Prefix) bool {
	for _, p := range trusted {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// rateLimiter allows limit requests per window per client, in fixed windows.
type rateLimiter struct {
	mu     sync.Mutex
	limit  int
	window time.Duration
	m      map[netip.Addr]*bucket
	now    func() time.Time
}

type bucket struct {
	start time.Time
	n     int
}

func newRateLimiter(limit int, window time.Duration) *rateLimiter {
	return &rateLimiter{limit: limit, window: window, m: map[netip.Addr]*bucket{}, now: time.Now}
}

func (l *rateLimiter) allow(ip netip.Addr) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	b := l.m[ip]
	if b == nil || now.Sub(b.start) >= l.window {
		if len(l.m) >= 100_000 {
			for k, v := range l.m {
				if now.Sub(v.start) >= l.window {
					delete(l.m, k)
				}
			}
		}
		l.m[ip] = &bucket{start: now, n: 1}
		return true, 0
	}
	if b.n >= l.limit {
		return false, l.window - now.Sub(b.start)
	}
	b.n++
	return true, 0
}
