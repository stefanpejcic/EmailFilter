// SPDX-License-Identifier: MIT

package email

import (
	"errors"
	"testing"
)

func TestParse(t *testing.T) {
	valid := map[string]string{
		"user@example.com":         "user@example.com",
		"  User.Name@Example.COM ": "User.Name@example.com",
		"a+tag@mail.example.co.uk": "a+tag@mail.example.co.uk",
		"ime@pošta.rs":             "ime@xn--pota-h6a.rs",
		"ime.prezime@example.rs.":  "ime.prezime@example.rs",
		"o'brien@example.ie":       "o'brien@example.ie",
		"üser@example.de":          "üser@example.de",
	}
	for in, want := range valid {
		a, err := Parse(in)
		if err != nil {
			t.Errorf("Parse(%q): %v", in, err)
			continue
		}
		if a.String() != want {
			t.Errorf("Parse(%q) = %q, want %q", in, a, want)
		}
	}

	invalid := []string{
		"", "plain", "@example.com", "user@", "user@localhost", "user@host.local",
		"user@example.test", "user@[127.0.0.1]", "user@127.0.0.1", ".user@example.com",
		"us..er@example.com", "user.@example.com", "us er@example.com", "user@exa_mple.com",
		"user@-example.com", "\"quoted\"@example.com", "user@example..com",
	}
	for _, in := range invalid {
		if _, err := Parse(in); !errors.Is(err, ErrInvalid) {
			t.Errorf("Parse(%q) error = %v, want ErrInvalid", in, err)
		}
	}
}

func TestCanonicalDomain(t *testing.T) {
	d, err := CanonicalDomain("Mail.Example.TEST")
	if err != nil || d != "mail.example.test" {
		t.Fatalf("CanonicalDomain = %q, %v", d, err)
	}
	if _, err := NormalizeDomain("mail.example.test"); err == nil {
		t.Fatal("NormalizeDomain accepted a .test domain")
	}
}
