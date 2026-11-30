// SPDX-License-Identifier: MIT

package filter

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stefanpejcic/emailfilter/internal/email"
	"github.com/stefanpejcic/emailfilter/internal/lists"
	"github.com/stefanpejcic/emailfilter/internal/reputation"
	"github.com/stefanpejcic/emailfilter/internal/scores"
)

// FakeNetwork answers network checks from maps, keyed by domain or address.
type FakeNetwork struct {
	MXHosts map[string][]string
	Valid   map[string]bool
	Created map[string]time.Time
}

func (n FakeNetwork) MX(_ context.Context, d string) ([]string, error) { return n.MXHosts[d], nil }

func (n FakeNetwork) SMTP(_ context.Context, _ []string, addr string) SMTPResult {
	return SMTPResult{Checked: true, Valid: n.Valid[addr]}
}

func (n FakeNetwork) DomainAge(_ context.Context, d string) (time.Time, bool) {
	t, ok := n.Created[d]
	return t, ok
}

func newFilter(t *testing.T) (*Filter, *reputation.Store) {
	t.Helper()
	dir := t.TempDir()
	for name, content := range map[string]string{"disposable_domains.txt": "mailinator.com\n", "spam_keywords.txt": "lottery\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	l, err := lists.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := reputation.Open(filepath.Join(dir, "rep.json"), 0)
	s, _ := scores.Open(filepath.Join(dir, "scores.json"))
	n := FakeNetwork{
		MXHosts: map[string][]string{"example.com": {"mx.example.com"}, "mailinator.com": {"mx.mailinator.com"}, "fresh.com": {"mx.fresh.com"}},
		Valid:   map[string]bool{"john@example.com": true, "x@mailinator.com": true, "a@fresh.com": true},
		Created: map[string]time.Time{"example.com": time.Now().AddDate(-20, 0, 0), "fresh.com": time.Now().AddDate(0, 0, -3)},
	}
	f := New(l, r, s, n, Options{AcceptScore: 60, SMTPCheck: true, AgeCheck: true, NewDomainDays: 30, RecordChecks: true}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return f, r
}

func check(t *testing.T, f *Filter, addr string) Result {
	t.Helper()
	a, err := email.Parse(addr)
	if err != nil {
		t.Fatal(err)
	}
	return f.Check(context.Background(), a)
}

func TestGibberish(t *testing.T) {
	if !Gibberish("xkcdqwrt") || Gibberish("john.smith") {
		t.Fatal("gibberish detection is wrong")
	}
}

// slowAge never answers the domain age until the check gives up on it.
type slowAge struct{ FakeNetwork }

func (slowAge) DomainAge(ctx context.Context, _ string) (time.Time, bool) {
	<-ctx.Done()
	return time.Time{}, false
}

// Once the MX lookup shows a domain takes no mail, the domain age lookup
// is stopped instead of waited for.
func TestSkipsAgeWithoutMailServers(t *testing.T) {
	f, _ := newFilter(t)
	f.net = slowAge{f.net.(FakeNetwork)}
	f.opt.Timeout = 5 * time.Second
	start := time.Now()
	r := check(t, f, "a@nomx.com")
	if time.Since(start) > time.Second || !slices.Equal(r.Skipped, []string{"domain_age"}) || r.Verdict != Rejected {
		t.Fatalf("took %v: %+v", time.Since(start), r)
	}
	// a domain with mail servers still waits for its age
	if r := check(t, f, "john@example.com"); r.Skipped != nil {
		t.Fatalf("skipped checks of a good address: %+v", r)
	}
}

func TestScoring(t *testing.T) {
	f, rep := newFilter(t)

	r := check(t, f, "john@example.com")
	if r.Score != 90 || r.Verdict != Accepted || !r.MXExists || !r.SMTPValid || r.NewDomain || r.DomainAgeDays == nil {
		t.Fatalf("good address: %+v", r)
	}

	// a disposable domain cannot reach 60 even with every network check
	// passing (50 - 60 + 20 + 20), so none of them run
	r = check(t, f, "x@mailinator.com")
	if !r.Disposable || r.Score != 0 || r.Verdict != Rejected || r.MXExists || !slices.Equal(r.Skipped, []string{"mx", "smtp", "domain_age"}) {
		t.Fatalf("disposable: %+v", r)
	}

	r = check(t, f, "a@fresh.com")
	if !r.NewDomain || *r.DomainAgeDays != 3 || r.Score != 80 {
		t.Fatalf("new domain: %+v", r)
	}

	// no mail servers: 50 - 20, nothing left can lift it to 60
	r = check(t, f, "lottery@nomx.com")
	if r.MXExists || r.MXRecords != nil || !r.SpamKeywords || r.Score != 30 || r.Verdict != Rejected {
		t.Fatalf("no MX and spam keyword: %+v", r)
	}

	rep.MarkSpam("example.com")
	r = check(t, f, "john@example.com")
	// one report in two checks: half of the -50 reputation weight
	if r.ReputationPenalty != -25 || r.Score != 65 {
		t.Fatalf("reputation: %+v", r)
	}
}
