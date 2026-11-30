// SPDX-License-Identifier: MIT

package checks

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/textproto"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stefanpejcic/emailfilter/internal/filter"
)

func TestPublicAddr(t *testing.T) {
	for s, want := range map[string]bool{
		"8.8.8.8": true, "2a00:1450:4001::1": true,
		"127.0.0.1": false, "10.1.2.3": false, "192.168.1.1": false, "172.16.0.1": false,
		"169.254.169.254": false, "100.64.0.1": false, "0.0.0.0": false, "::1": false,
		"fd00::1": false, "fe80::1": false, "::ffff:127.0.0.1": false, "224.0.0.1": false,
	} {
		if got := PublicAddr(netip.MustParseAddr(s)); got != want {
			t.Errorf("PublicAddr(%s) = %v, want %v", s, got, want)
		}
	}
}

func TestMailboxRejected(t *testing.T) {
	for _, tc := range []struct {
		code int
		msg  string
		want bool
	}{
		{550, "5.1.1 User unknown", true},
		{550, "No such user", true},
		{554, "5.7.1 Client host blocked using Spamhaus", false},
		{550, "5.7.1 Service unavailable; client blocked", false},
		{450, "4.2.0 Greylisted", false},
	} {
		if got := mailboxRejected(&textproto.Error{Code: tc.code, Msg: tc.msg}); got != tc.want {
			t.Errorf("%d %s: got %v", tc.code, tc.msg, got)
		}
	}
}

// fakeSMTP answers RCPT with rcpt(address) and returns its port.
func fakeSMTP(t *testing.T, rcpt func(addr string) string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				r := bufio.NewReader(conn)
				fmt.Fprint(conn, "220 fake ESMTP\r\n")
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					cmd := strings.ToUpper(line)
					switch {
					case strings.HasPrefix(cmd, "EHLO"):
						fmt.Fprint(conn, "250-fake\r\n250 OK\r\n")
					case strings.HasPrefix(cmd, "MAIL FROM:<>"):
						fmt.Fprint(conn, "250 OK\r\n")
					case strings.HasPrefix(cmd, "RCPT TO:"):
						addr := strings.Trim(strings.TrimSpace(line[8:]), "<>")
						fmt.Fprint(conn, rcpt(addr)+"\r\n")
					case strings.HasPrefix(cmd, "QUIT"):
						fmt.Fprint(conn, "221 bye\r\n")
						return
					default:
						fmt.Fprint(conn, "500 unknown\r\n")
					}
				}
			}()
		}
	}()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	return port
}

func TestSMTP(t *testing.T) {
	port := fakeSMTP(t, func(addr string) string {
		switch {
		case strings.HasPrefix(addr, "real@"):
			return "250 OK"
		case strings.HasSuffix(addr, "@catchall.test"):
			return "250 OK"
		case strings.HasPrefix(addr, "blocked@"):
			return "554 5.7.1 Client host blocked"
		}
		return "550 5.1.1 No such user"
	})
	c := New(Config{AllowPrivate: true, SMTPPort: port, SMTPTimeout: 2 * time.Second})
	ctx := context.Background()
	hosts := []string{"127.0.0.1"}

	if r := c.SMTP(ctx, hosts, "real@example.test"); r != (filter.SMTPResult{Checked: true, Valid: true}) {
		t.Errorf("existing mailbox: %+v", r)
	}
	if r := c.SMTP(ctx, hosts, "ghost@example.test"); r != (filter.SMTPResult{Checked: true}) {
		t.Errorf("missing mailbox: %+v", r)
	}
	if r := c.SMTP(ctx, hosts, "anyone@catchall.test"); r != (filter.SMTPResult{Checked: true, CatchAll: true}) {
		t.Errorf("catch-all: %+v", r)
	}
	if r := c.SMTP(ctx, hosts, "blocked@example.test"); r.Checked {
		t.Errorf("a policy block was taken as an answer: %+v", r)
	}
}

// A server that never answers is asked once, not on every check.
func TestSMTPRemembersNoAnswer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var conns atomic.Int32
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			conns.Add(1)
			defer conn.Close() // silent: no greeting
		}
	}()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	c := New(Config{AllowPrivate: true, SMTPPort: port, SMTPTimeout: 200 * time.Millisecond})
	for range 3 {
		if r := c.SMTP(context.Background(), []string{"127.0.0.1"}, "a@silent.test"); r.Checked {
			t.Fatalf("a silent server gave an answer: %+v", r)
		}
	}
	if n := conns.Load(); n != 1 {
		t.Fatalf("the silent server was asked %d times", n)
	}
}

func TestSMTPRefusesPrivateAddresses(t *testing.T) {
	port := fakeSMTP(t, func(string) string { return "250 OK" })
	c := New(Config{SMTPPort: port, SMTPTimeout: time.Second})
	if r := c.SMTP(context.Background(), []string{"127.0.0.1"}, "real@example.test"); r.Checked {
		t.Fatalf("connected to loopback: %+v", r)
	}
	_, err := c.dialer.Dial("tcp", "127.0.0.1:"+port)
	if !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("dial error = %v", err)
	}
}

func TestRDAP(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/bootstrap":
			fmt.Fprintf(w, `{"services":[[["com","net"],["%s/rdap/"]]]}`, srv.URL)
		case "/rdap/domain/example.com":
			fmt.Fprint(w, `{"events":[{"eventAction":"last changed","eventDate":"2024-01-01T00:00:00Z"},{"eventAction":"registration","eventDate":"1995-08-14T04:00:00Z"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(Config{AllowPrivate: true, RDAPBootstrapURL: srv.URL + "/bootstrap", WhoisRoot: "127.0.0.1", WhoisPort: "1"})
	created, ok := c.DomainAge(context.Background(), "mail.example.com")
	if !ok || created.Year() != 1995 {
		t.Fatalf("DomainAge = %v, %v", created, ok)
	}
	if _, ok := c.DomainAge(context.Background(), "unregistered.com"); ok {
		t.Fatal("unregistered domain has an age")
	}
}

func TestWhoisFallback(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			q, _ := bufio.NewReader(conn).ReadString('\n')
			switch strings.TrimSpace(q) {
			case "rs":
				fmt.Fprint(conn, "domain: RS\nwhois:        127.0.0.1\n")
			case "example.rs":
				fmt.Fprint(conn, "Domain name: example.rs\nRegistration date: 21.03.2008 13:46:44\n")
			}
			conn.Close()
		}
	}()
	_, port, _ := net.SplitHostPort(ln.Addr().String())

	rdap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"services":[[["com"],["https://rdap.example/"]]]}`)
	}))
	defer rdap.Close()

	c := New(Config{AllowPrivate: true, RDAPBootstrapURL: rdap.URL, WhoisRoot: "127.0.0.1", WhoisPort: port})
	created, ok := c.DomainAge(context.Background(), "example.rs")
	if !ok || created.Format("2006-01-02") != "2008-03-21" {
		t.Fatalf("DomainAge = %v, %v", created, ok)
	}
}

func TestParseWhoisCreated(t *testing.T) {
	for text, want := range map[string]string{
		"Creation Date: 1997-09-15T04:00:00Z":                  "1997-09-15",
		"created:      2001-02-03":                             "2001-02-03",
		"Registered on: 14-Jan-2004":                           "2004-01-14",
		"Registration date: 21.03.2008 13:46:44":               "2008-03-21",
		"   Domain record activated:    05-Dec-1986":           "1986-12-05",
		"Updated Date: 2020-01-01\nCreated On: 2010.05.06 1:2": "2010-05-06",
	} {
		got, ok := ParseWhoisCreated(text)
		if !ok || got.Format("2006-01-02") != want {
			t.Errorf("ParseWhoisCreated(%q) = %v, %v; want %s", text, got, ok, want)
		}
	}
	if _, ok := ParseWhoisCreated("No match for domain"); ok {
		t.Error("found a date in a not-found response")
	}
}
