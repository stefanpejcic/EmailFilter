// SPDX-License-Identifier: MIT

// Package checks does the network checks: MX lookup, the SMTP mailbox probe
// and the domain registration date (RDAP, with WHOIS as a fallback).
// Every outgoing connection refuses private and internal addresses.
package checks

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"sync"
	"syscall"
	"time"

	"github.com/stefanpejcic/emailfilter/internal/cache"
)

// ErrBlockedAddress is returned when a host resolves to a private,
// loopback or otherwise non-public address.
var ErrBlockedAddress = errors.New("refusing to connect to a non-public address")

// Config configures a Checker. Zero values get sensible defaults.
type Config struct {
	// HeloName is sent in the SMTP HELO/EHLO greeting.
	HeloName string
	// MailFrom is the envelope sender of the SMTP probe; empty is the null
	// sender <>, as used for verification callouts.
	MailFrom string
	// SMTPTimeout limits one SMTP conversation with one MX host.
	SMTPTimeout time.Duration
	// SMTPConcurrency limits SMTP probes running at the same time.
	SMTPConcurrency int
	// UserAgent is sent with RDAP requests.
	UserAgent string
	// RDAPBootstrapURL is the IANA RDAP bootstrap file for DNS.
	RDAPBootstrapURL string
	// WhoisRoot is asked which WHOIS server serves a TLD.
	WhoisRoot string

	// For tests.
	Resolver     *net.Resolver
	AllowPrivate bool
	SMTPPort     string
	WhoisPort    string
}

// Checker is safe for concurrent use.
type Checker struct {
	cfg    Config
	dialer *net.Dialer
	http   *http.Client

	mx      *cache.TTL[string, []string]
	smtp    *cache.TTL[string, SMTPResult]
	age     *cache.TTL[string, ageEntry]
	whois   *cache.TTL[string, string]
	smtpSem chan struct{}

	bootMu      sync.Mutex
	boot        map[string]string
	bootFetched time.Time
	bootErrAt   time.Time
	bootErr     error
}

// New returns a Checker.
func New(cfg Config) *Checker {
	if cfg.HeloName == "" {
		cfg.HeloName = "localhost"
	}
	if cfg.SMTPTimeout <= 0 {
		cfg.SMTPTimeout = 5 * time.Second
	}
	if cfg.SMTPConcurrency <= 0 {
		cfg.SMTPConcurrency = 32
	}
	if cfg.UserAgent == "" {
		cfg.UserAgent = "emailfilter"
	}
	if cfg.RDAPBootstrapURL == "" {
		cfg.RDAPBootstrapURL = "https://data.iana.org/rdap/dns.json"
	}
	if cfg.WhoisRoot == "" {
		cfg.WhoisRoot = "whois.iana.org"
	}
	if cfg.Resolver == nil {
		cfg.Resolver = net.DefaultResolver
	}
	if cfg.SMTPPort == "" {
		cfg.SMTPPort = "25"
	}
	if cfg.WhoisPort == "" {
		cfg.WhoisPort = "43"
	}
	c := &Checker{
		cfg:     cfg,
		mx:      cache.New[string, []string](50_000),
		smtp:    cache.New[string, SMTPResult](50_000),
		age:     cache.New[string, ageEntry](50_000),
		whois:   cache.New[string, string](2_000),
		smtpSem: make(chan struct{}, cfg.SMTPConcurrency),
	}
	c.dialer = &net.Dialer{
		Timeout:  cfg.SMTPTimeout,
		Resolver: cfg.Resolver,
		Control:  c.control,
	}
	c.http = &http.Client{
		Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           c.dialer.DialContext,
			TLSHandshakeTimeout:   5 * time.Second,
			ResponseHeaderTimeout: 10 * time.Second,
			MaxIdleConnsPerHost:   4,
			IdleConnTimeout:       90 * time.Second,
		},
		CheckRedirect: func(_ *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("too many redirects")
			}
			return nil
		},
	}
	return c
}

// control runs after DNS resolution, right before connecting, so a name
// that resolves to an internal address (DNS rebinding included) is refused.
func (c *Checker) control(_, address string, _ syscall.RawConn) error {
	if c.cfg.AllowPrivate {
		return nil
	}
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return err
	}
	if !PublicAddr(ap.Addr()) {
		return fmt.Errorf("%w: %s", ErrBlockedAddress, ap.Addr())
	}
	return nil
}

var blockedPrefixes = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24",
		"198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
		"100::/64", "2001::/32", "2001:db8::/32", "2002::/16", "64:ff9b:1::/48",
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// PublicAddr reports whether a is a globally routable unicast address.
func PublicAddr(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsValid() || a.IsLoopback() || a.IsPrivate() || a.IsUnspecified() ||
		a.IsLinkLocalUnicast() || a.IsMulticast() || a.IsInterfaceLocalMulticast() {
		return false
	}
	for _, p := range blockedPrefixes {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

var gibberishRe = regexp.MustCompile(`(?i)[bcdfghjklmnpqrstvwxyz]{5,}`)

// Gibberish reports whether the local part has five or more consonants in a row.
func Gibberish(local string) bool {
	return gibberishRe.MatchString(local)
}
