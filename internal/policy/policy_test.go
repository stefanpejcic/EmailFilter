// SPDX-License-Identifier: MIT

package policy

import (
	"bufio"
	"context"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stefanpejcic/emailfilter/internal/email"
	"github.com/stefanpejcic/emailfilter/internal/filter"
)

type fakeChecker struct{ calls atomic.Int32 }

func (f *fakeChecker) Check(_ context.Context, a email.Address) filter.Result {
	f.calls.Add(1)
	if a.Domain == "mailinator.com" {
		return filter.Result{Score: 20, Verdict: filter.Rejected}
	}
	return filter.Result{Score: 90, Verdict: filter.Accepted}
}

func TestPolicy(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	fc := &fakeChecker{}
	s := &Server{Filter: fc, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = s.Serve(ctx, ln) }()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	r := bufio.NewReader(conn)
	ask := func(attrs ...string) string {
		t.Helper()
		if _, err := io.WriteString(conn, strings.Join(attrs, "\n")+"\n\n"); err != nil {
			t.Fatal(err)
		}
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.ReadString('\n'); err != nil { // blank line
			t.Fatal(err)
		}
		return strings.TrimSpace(line)
	}

	if got := ask("request=smtpd_access_policy", "protocol_state=RCPT", "instance=1", "sender=x@mailinator.com"); got != "action=REJECT 5.7.1 Sender address rejected by EmailFilter (score 20)" {
		t.Fatalf("disposable sender: %q", got)
	}
	// second recipient of the same message is answered from memory
	if got := ask("request=smtpd_access_policy", "instance=1", "sender=x@mailinator.com"); !strings.HasPrefix(got, "action=REJECT") || fc.calls.Load() != 1 {
		t.Fatalf("same instance: %q, %d calls", got, fc.calls.Load())
	}
	if got := ask("request=smtpd_access_policy", "instance=2", "sender=john@example.com"); got != "action=DUNNO" {
		t.Fatalf("good sender: %q", got)
	}
	if got := ask("request=smtpd_access_policy", "instance=3", "sender="); got != "action=DUNNO" {
		t.Fatalf("null sender: %q", got)
	}
	if got := ask("request=smtpd_access_policy", "instance=4", "sender=not valid"); got != "action=DUNNO" {
		t.Fatalf("invalid sender: %q", got)
	}
}
