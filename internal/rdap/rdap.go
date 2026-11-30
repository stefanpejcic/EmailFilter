// SPDX-License-Identifier: MIT

// Package rdap reads RDAP bootstrap files and domain answers (RFC 9224,
// RFC 9083). It does no networking, so the browser demo can use it too.
package rdap

import (
	"errors"
	"strings"
	"time"
)

// Candidates returns the domain and its parents down to two labels, since
// only the registered domain is known to the registry and there is no
// public suffix list here: mail.example.co.uk, example.co.uk.
func Candidates(domain string) []string {
	out := []string{domain}
	for d := domain; strings.Count(d, ".") > 1 && len(out) < 4; {
		d = d[strings.IndexByte(d, '.')+1:]
		out = append(out, d)
	}
	return out
}

// Bootstrap is the IANA RDAP bootstrap file for DNS (RFC 9224).
type Bootstrap struct {
	Services [][][]string `json:"services"`
}

// Servers maps each TLD to the base URL of its RDAP server, ending in "/".
func (doc Bootstrap) Servers() (map[string]string, error) {
	m := map[string]string{}
	for _, svc := range doc.Services {
		if len(svc) < 2 || len(svc[1]) == 0 {
			continue
		}
		u := svc[1][0]
		for _, cand := range svc[1] {
			if strings.HasPrefix(cand, "https://") {
				u = cand
				break
			}
		}
		if !strings.HasSuffix(u, "/") {
			u += "/"
		}
		for _, t := range svc[0] {
			m[strings.ToLower(t)] = u
		}
	}
	if len(m) == 0 {
		return nil, errors.New("RDAP bootstrap: no services")
	}
	return m, nil
}

// Domain is the part of an RDAP domain answer EmailFilter reads.
type Domain struct {
	Events []struct {
		Action string `json:"eventAction"`
		Date   string `json:"eventDate"`
	} `json:"events"`
}

// Registered returns the registration date.
func (d Domain) Registered() (time.Time, bool) {
	for _, e := range d.Events {
		if e.Action == "registration" {
			if t, err := time.Parse(time.RFC3339, e.Date); err == nil {
				return t, true
			}
		}
	}
	return time.Time{}, false
}
