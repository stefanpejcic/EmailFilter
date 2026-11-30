// SPDX-License-Identifier: MIT

package checks

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"
)

type ageEntry struct {
	created time.Time
	ok      bool
}

const (
	ageTTL         = 24 * time.Hour
	ageUnknownTTL  = time.Hour
	bootstrapTTL   = 24 * time.Hour
	bootstrapRetry = 10 * time.Minute
	maxBody        = 1 << 20
)

var (
	errNoRDAP     = errors.New("no RDAP server for this TLD")
	errNotFound   = errors.New("domain not found")
	errNoDate     = errors.New("no registration date")
	errNoWhoisSrv = errors.New("no WHOIS server for this TLD")
)

// DomainAge returns when the domain was registered. ok is false when the
// date could not be found; that is not counted against the domain.
func (c *Checker) DomainAge(ctx context.Context, domain string) (created time.Time, ok bool) {
	if e, hit := c.age.Get(domain); hit {
		return e.created, e.ok
	}
	created, err := c.registrationDate(ctx, domain)
	if err != nil {
		if ctx.Err() == nil {
			c.age.Set(domain, ageEntry{}, ageUnknownTTL)
		}
		return time.Time{}, false
	}
	c.age.Set(domain, ageEntry{created: created, ok: true}, ageTTL)
	return created, true
}

func (c *Checker) registrationDate(ctx context.Context, domain string) (time.Time, error) {
	tld := domain[strings.LastIndexByte(domain, '.')+1:]
	base, err := c.rdapBase(ctx, tld)
	if err == nil {
		t, err := c.rdapDate(ctx, base, domain)
		if err == nil || errors.Is(err, errNotFound) || errors.Is(err, errNoDate) {
			return t, err
		}
		// the RDAP server failed; WHOIS may still answer
	}
	return c.whoisDate(ctx, tld, domain)
}

// candidates returns the domain and its parents down to two labels, since
// only the registered domain is known to the registry and there is no
// public suffix list here: mail.example.co.uk, example.co.uk.
func candidates(domain string) []string {
	out := []string{domain}
	for d := domain; strings.Count(d, ".") > 1 && len(out) < 4; {
		d = d[strings.IndexByte(d, '.')+1:]
		out = append(out, d)
	}
	return out
}

func (c *Checker) rdapBase(ctx context.Context, tld string) (string, error) {
	c.bootMu.Lock()
	defer c.bootMu.Unlock()
	if c.boot == nil || time.Since(c.bootFetched) > bootstrapTTL {
		if c.boot != nil || time.Since(c.bootErrAt) > bootstrapRetry {
			m, err := c.fetchBootstrap(ctx)
			switch {
			case err == nil:
				c.boot, c.bootFetched = m, time.Now()
			case c.boot == nil:
				c.bootErr, c.bootErrAt = err, time.Now()
			default:
				// keep the stale copy and try again later
				c.bootFetched = time.Now().Add(bootstrapRetry - bootstrapTTL)
			}
		}
		if c.boot == nil {
			return "", c.bootErr
		}
	}
	base, ok := c.boot[tld]
	if !ok {
		return "", errNoRDAP
	}
	return base, nil
}

func (c *Checker) fetchBootstrap(ctx context.Context) (map[string]string, error) {
	var doc struct {
		Services [][][]string `json:"services"`
	}
	if err := c.getJSON(ctx, c.cfg.RDAPBootstrapURL, &doc); err != nil {
		return nil, fmt.Errorf("RDAP bootstrap: %w", err)
	}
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

func (c *Checker) rdapDate(ctx context.Context, base, domain string) (time.Time, error) {
	for _, cand := range candidates(domain) {
		var doc struct {
			Events []struct {
				Action string `json:"eventAction"`
				Date   string `json:"eventDate"`
			} `json:"events"`
		}
		err := c.getJSON(ctx, base+"domain/"+cand, &doc)
		if errors.Is(err, errNotFound) {
			continue
		}
		if err != nil {
			return time.Time{}, err
		}
		for _, e := range doc.Events {
			if e.Action == "registration" {
				if t, err := time.Parse(time.RFC3339, e.Date); err == nil {
					return t, nil
				}
			}
		}
		return time.Time{}, errNoDate
	}
	return time.Time{}, errNotFound
}

func (c *Checker) getJSON(ctx context.Context, url string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/rdap+json, application/json")
	req.Header.Set("User-Agent", c.cfg.UserAgent)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return errNotFound
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("%s: HTTP %d", url, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(v)
}

func (c *Checker) whoisDate(ctx context.Context, tld, domain string) (time.Time, error) {
	srv, err := c.whoisServer(ctx, tld)
	if err != nil {
		return time.Time{}, err
	}
	for _, cand := range candidates(domain) {
		text, err := c.whoisQuery(ctx, srv, cand)
		if err != nil {
			return time.Time{}, err
		}
		if t, ok := ParseWhoisCreated(text); ok {
			return t, nil
		}
	}
	return time.Time{}, errNoDate
}

func (c *Checker) whoisServer(ctx context.Context, tld string) (string, error) {
	if s, ok := c.whois.Get(tld); ok {
		if s == "" {
			return "", errNoWhoisSrv
		}
		return s, nil
	}
	text, err := c.whoisQuery(ctx, c.cfg.WhoisRoot, tld)
	if err != nil {
		return "", err
	}
	srv := ""
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		if k, v, ok := strings.Cut(sc.Text(), ":"); ok && strings.EqualFold(strings.TrimSpace(k), "whois") {
			srv = strings.TrimSpace(v)
			break
		}
	}
	c.whois.Set(tld, srv, 24*time.Hour)
	if srv == "" {
		return "", errNoWhoisSrv
	}
	return srv, nil
}

func (c *Checker) whoisQuery(ctx context.Context, server, query string) (string, error) {
	conn, err := c.dialer.DialContext(ctx, "tcp", net.JoinHostPort(server, c.cfg.WhoisPort))
	if err != nil {
		return "", err
	}
	defer conn.Close()
	dl := time.Now().Add(10 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(dl) {
		dl = d
	}
	_ = conn.SetDeadline(dl)
	if _, err := io.WriteString(conn, query+"\r\n"); err != nil {
		return "", err
	}
	b, err := io.ReadAll(io.LimitReader(conn, 256<<10))
	if err != nil && len(b) == 0 {
		return "", err
	}
	return string(b), nil
}

var createdRe = regexp.MustCompile(`(?im)^[ \t]*(?:creation date|created on|created|registered on|registered date|registered|registration date|registration time|domain registration date|domain record activated|record created|activation date)[ \t.]*:[ \t]*(.+?)[ \t\r]*$`)

var whoisLayouts = []string{
	time.RFC3339,
	"2006-01-02T15:04:05Z",
	"2006-01-02T15:04:05",
	"2006-01-02 15:04:05Z07:00",
	"2006-01-02 15:04:05 MST",
	"2006-01-02 15:04:05",
	"2006-01-02",
	"02.01.2006 15:04:05",
	"02.01.2006",
	"2006.01.02 15:04:05",
	"2006.01.02",
	"2006/01/02",
	"02/01/2006",
	"02-Jan-2006",
	"2-Jan-2006",
	"02-January-2006",
	"January 2 2006",
	"Mon Jan 2 15:04:05 MST 2006",
	"Mon Jan 02 2006",
}

// ParseWhoisCreated finds the registration date in a WHOIS response.
func ParseWhoisCreated(text string) (time.Time, bool) {
	for _, m := range createdRe.FindAllStringSubmatch(text, -1) {
		v := m[1]
		tries := []string{v}
		if f := strings.Fields(v); len(f) > 1 {
			tries = append(tries, f[0], f[0]+" "+f[1])
		}
		for _, s := range tries {
			for _, layout := range whoisLayouts {
				t, err := time.Parse(layout, s)
				if err == nil && t.Year() >= 1985 && t.Before(time.Now().Add(24*time.Hour)) {
					return t, true
				}
			}
		}
	}
	return time.Time{}, false
}
