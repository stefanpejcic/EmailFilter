// SPDX-License-Identifier: MIT

// Package email parses email addresses and normalizes domain names.
package email

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/idna"
)

// ErrInvalid is wrapped by every error Parse and NormalizeDomain return.
var ErrInvalid = errors.New("invalid email address")

// Address is a parsed email address.
type Address struct {
	// Local is the part before the @, exactly as given.
	Local string
	// Domain is the lowercase ASCII form of the domain (punycode for IDNs).
	Domain string
}

func (a Address) String() string { return a.Local + "@" + a.Domain }

// reservedTLDs are special-use names (RFC 2606, RFC 6761, RFC 6762 and
// common private suffixes) that never receive mail from the internet.
var reservedTLDs = map[string]bool{
	"localhost": true, "local": true, "localdomain": true, "invalid": true,
	"test": true, "example": true, "internal": true, "onion": true,
	"arpa": true, "lan": true, "home": true, "corp": true,
}

const atextSpecials = "!#$%&'*+-/=?^_`{|}~"

// Parse validates s as an address of the form local@domain.
// Quoted local parts and IP-literal domains are not accepted.
func Parse(s string) (Address, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Address{}, fmt.Errorf("%w: empty", ErrInvalid)
	}
	if len(s) > 320 || !utf8.ValidString(s) {
		return Address{}, fmt.Errorf("%w: too long or not UTF-8", ErrInvalid)
	}
	at := strings.LastIndexByte(s, '@')
	if at <= 0 || at == len(s)-1 {
		return Address{}, fmt.Errorf("%w: missing local part or domain", ErrInvalid)
	}
	local := s[:at]
	if err := checkLocal(local); err != nil {
		return Address{}, err
	}
	domain, err := NormalizeDomain(s[at+1:])
	if err != nil {
		return Address{}, err
	}
	if len(local)+1+len(domain) > 254 {
		return Address{}, fmt.Errorf("%w: longer than 254 characters", ErrInvalid)
	}
	return Address{Local: local, Domain: domain}, nil
}

func checkLocal(l string) error {
	if len(l) > 64 {
		return fmt.Errorf("%w: local part longer than 64 characters", ErrInvalid)
	}
	if l[0] == '.' || l[len(l)-1] == '.' || strings.Contains(l, "..") {
		return fmt.Errorf("%w: misplaced dot in local part", ErrInvalid)
	}
	for _, r := range l {
		switch {
		case r == '.':
		case r < utf8.RuneSelf:
			if !isAtext(byte(r)) { //nolint:gosec // r is ASCII here
				return fmt.Errorf("%w: character %q not allowed in local part", ErrInvalid, r)
			}
		case !unicode.IsPrint(r) || unicode.IsSpace(r):
			return fmt.Errorf("%w: character %q not allowed in local part", ErrInvalid, r)
		}
	}
	return nil
}

// NormalizeDomain returns the lowercase ASCII form of a domain that can
// receive internet mail: at least two labels and no special-use TLD.
func NormalizeDomain(s string) (string, error) {
	d, err := CanonicalDomain(s)
	if err != nil {
		return "", err
	}
	tld := d[strings.LastIndexByte(d, '.')+1:]
	if reservedTLDs[tld] {
		return "", fmt.Errorf("%w: %q is a special-use domain", ErrInvalid, d)
	}
	return d, nil
}

// CanonicalDomain returns the lowercase ASCII form of a syntactically valid
// domain with at least two labels. It does not reject special-use names.
func CanonicalDomain(s string) (string, error) {
	s = strings.TrimSuffix(strings.TrimSpace(s), ".")
	if s == "" {
		return "", fmt.Errorf("%w: empty domain", ErrInvalid)
	}
	if s[0] == '[' {
		return "", fmt.Errorf("%w: IP address literals are not accepted", ErrInvalid)
	}
	d := strings.ToLower(s)
	if !isASCII(d) {
		var err error
		if d, err = idna.Lookup.ToASCII(d); err != nil {
			return "", fmt.Errorf("%w: domain %q: %w", ErrInvalid, s, err)
		}
	}
	if len(d) > 253 {
		return "", fmt.Errorf("%w: domain longer than 253 characters", ErrInvalid)
	}
	labels := strings.Split(d, ".")
	if len(labels) < 2 {
		return "", fmt.Errorf("%w: domain %q has no dot", ErrInvalid, d)
	}
	for _, l := range labels {
		if !validLabel(l) {
			return "", fmt.Errorf("%w: domain %q", ErrInvalid, d)
		}
	}
	if allDigits(labels[len(labels)-1]) {
		return "", fmt.Errorf("%w: domain %q has a numeric top-level label", ErrInvalid, d)
	}
	return d, nil
}

func isAtext(c byte) bool {
	return isAlnum(c) || c >= 'A' && c <= 'Z' || strings.IndexByte(atextSpecials, c) >= 0
}

func isAlnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
}

func validLabel(l string) bool {
	if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
		return false
	}
	for i := 0; i < len(l); i++ {
		if c := l[i]; !isAlnum(c) && c != '-' {
			return false
		}
	}
	return true
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
