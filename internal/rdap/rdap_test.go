// SPDX-License-Identifier: MIT

package rdap

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestCandidates(t *testing.T) {
	got := Candidates("a.mail.example.co.uk")
	want := []string{"a.mail.example.co.uk", "mail.example.co.uk", "example.co.uk", "co.uk"}
	if !slices.Equal(got, want) {
		t.Fatalf("candidates = %v", got)
	}
	if got := Candidates("example.com"); !slices.Equal(got, []string{"example.com"}) {
		t.Fatalf("candidates = %v", got)
	}
}

func TestServers(t *testing.T) {
	var b Bootstrap
	if err := json.Unmarshal([]byte(`{"services":[[["COM","net"],["http://rdap.example/x","https://rdap.example/x"]]]}`), &b); err != nil {
		t.Fatal(err)
	}
	m, err := b.Servers()
	if err != nil || m["com"] != "https://rdap.example/x/" || m["net"] != m["com"] {
		t.Fatalf("Servers = %v, %v", m, err)
	}
	if _, err := (Bootstrap{}).Servers(); err == nil {
		t.Fatal("an empty bootstrap was accepted")
	}
}

func TestRegistered(t *testing.T) {
	var d Domain
	if err := json.Unmarshal([]byte(`{"events":[{"eventAction":"expiration","eventDate":"2030-01-01T00:00:00Z"},{"eventAction":"registration","eventDate":"1995-08-14T04:00:00Z"}]}`), &d); err != nil {
		t.Fatal(err)
	}
	if r, ok := d.Registered(); !ok || r.Year() != 1995 {
		t.Fatalf("Registered = %v, %v", r, ok)
	}
}
