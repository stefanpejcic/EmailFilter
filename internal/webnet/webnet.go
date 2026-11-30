// SPDX-License-Identifier: MIT

// Package webnet does the network checks with plain HTTPS GET requests,
// for the browser demo, where no other connections are possible: MX
// records come from DNS-over-HTTPS and the registration date from RDAP.
// There is no SMTP check. It does not import net/http, which would make the
// WebAssembly build three times larger; the caller supplies Get.
package webnet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/stefanpejcic/emailfilter/internal/filter"
	"github.com/stefanpejcic/emailfilter/internal/rdap"
)

// Getter does an HTTP GET with the given Accept header and returns the
// status code and, for status 200, the body.
type Getter func(ctx context.Context, url, accept string) (status int, body []byte, err error)

// Net implements filter.Network.
type Net struct {
	// DoH is a DNS-over-HTTPS JSON endpoint, like
	// https://cloudflare-dns.com/dns-query.
	DoH string
	// RDAP maps TLDs to RDAP base URLs (see rdap.Bootstrap).
	RDAP map[string]string
	Get  Getter

	mu    sync.Mutex
	mx    map[string][]string
	dates map[string]dateEntry
}

type dateEntry struct {
	t  time.Time
	ok bool
}

var errNotFound = errors.New("not found")

// MX looks up the domain's mail exchangers, most preferred first.
func (n *Net) MX(ctx context.Context, domain string) ([]string, error) {
	n.mu.Lock()
	hosts, hit := n.mx[domain]
	n.mu.Unlock()
	if hit {
		return hosts, nil
	}
	var doc struct {
		Status int `json:"Status"`
		Answer []struct {
			Type int    `json:"type"`
			Data string `json:"data"`
		} `json:"Answer"`
	}
	err := n.get(ctx, n.DoH+"?type=MX&name="+domain, "application/dns-json", &doc)
	if err != nil {
		return nil, err
	}
	switch doc.Status {
	case 0, 3: // NOERROR, NXDOMAIN
	default:
		return nil, fmt.Errorf("DNS status %d", doc.Status)
	}
	type rec struct {
		pref int
		host string
	}
	var recs []rec
	for _, a := range doc.Answer {
		if a.Type != 15 {
			continue
		}
		pref, host, ok := strings.Cut(strings.TrimSpace(a.Data), " ")
		p, err := strconv.Atoi(pref)
		host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
		if !ok || err != nil || host == "" {
			continue // a null MX (RFC 7505) has the host "."
		}
		recs = append(recs, rec{p, host})
	}
	// insertion sort keeps equal preferences in answer order
	for i := 1; i < len(recs); i++ {
		for j := i; j > 0 && recs[j].pref < recs[j-1].pref; j-- {
			recs[j], recs[j-1] = recs[j-1], recs[j]
		}
	}
	hosts = nil
	for _, r := range recs {
		hosts = append(hosts, r.host)
	}
	n.mu.Lock()
	if n.mx == nil {
		n.mx = map[string][]string{}
	}
	n.mx[domain] = hosts
	n.mu.Unlock()
	return hosts, nil
}

// SMTP is not possible from a browser.
func (n *Net) SMTP(context.Context, []string, string) filter.SMTPResult {
	return filter.SMTPResult{}
}

// DomainAge returns the registration date from the registry's RDAP server.
func (n *Net) DomainAge(ctx context.Context, domain string) (time.Time, bool) {
	n.mu.Lock()
	e, hit := n.dates[domain]
	n.mu.Unlock()
	if hit {
		return e.t, e.ok
	}
	t, ok := n.registered(ctx, domain)
	if ctx.Err() == nil {
		n.mu.Lock()
		if n.dates == nil {
			n.dates = map[string]dateEntry{}
		}
		n.dates[domain] = dateEntry{t, ok}
		n.mu.Unlock()
	}
	return t, ok
}

func (n *Net) registered(ctx context.Context, domain string) (time.Time, bool) {
	base, ok := n.RDAP[domain[strings.LastIndexByte(domain, '.')+1:]]
	if !ok {
		return time.Time{}, false
	}
	for _, cand := range rdap.Candidates(domain) {
		var doc rdap.Domain
		err := n.get(ctx, base+"domain/"+cand, "application/rdap+json", &doc)
		if errors.Is(err, errNotFound) {
			continue
		}
		if err != nil {
			return time.Time{}, false
		}
		return doc.Registered()
	}
	return time.Time{}, false
}

func (n *Net) get(ctx context.Context, url, accept string, v any) error {
	status, body, err := n.Get(ctx, url, accept)
	switch {
	case err != nil:
		return err
	case status == 404:
		return errNotFound
	case status != 200:
		return fmt.Errorf("HTTP %d", status)
	}
	return json.Unmarshal(body, v)
}
