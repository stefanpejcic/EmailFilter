// SPDX-License-Identifier: MIT

package checks

import (
	"context"
	"errors"
	"net"
	"strings"
	"time"
)

const (
	mxTTL         = time.Hour
	mxNegativeTTL = 5 * time.Minute
)

// MX returns the domain's mail exchangers, most preferred first. A domain
// without MX records, or with a null MX (RFC 7505), returns no hosts and no
// error. Temporary DNS failures return an error and are not cached.
func (c *Checker) MX(ctx context.Context, domain string) ([]string, error) {
	if hosts, ok := c.mx.Get(domain); ok {
		return hosts, nil
	}
	recs, err := c.cfg.Resolver.LookupMX(ctx, domain)
	if err != nil {
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
			c.mx.Set(domain, nil, mxNegativeTTL)
			return nil, nil
		}
		if len(recs) == 0 {
			return nil, err
		}
		// some records had invalid names; use the valid ones
	}
	var hosts []string
	for _, r := range recs {
		if h := strings.TrimSuffix(strings.ToLower(r.Host), "."); h != "" {
			hosts = append(hosts, h)
		}
	}
	ttl := mxTTL
	if len(hosts) == 0 {
		ttl = mxNegativeTTL
	}
	c.mx.Set(domain, hosts, ttl)
	return hosts, nil
}
