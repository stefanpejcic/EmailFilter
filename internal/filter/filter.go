// SPDX-License-Identifier: MIT

// Package filter scores an email address by combining the list checks,
// the network checks and the domain's reputation.
package filter

import (
	"context"
	"log/slog"
	"regexp"
	"sync"
	"time"

	"github.com/stefanpejcic/emailfilter/internal/email"
	"github.com/stefanpejcic/emailfilter/internal/lists"
	"github.com/stefanpejcic/emailfilter/internal/reputation"
	"github.com/stefanpejcic/emailfilter/internal/scores"
)

// Network does the checks that need the network: checks.Checker on the
// server, webnet.Net in the browser demo.
type Network interface {
	MX(ctx context.Context, domain string) ([]string, error)
	SMTP(ctx context.Context, hosts []string, addr string) SMTPResult
	DomainAge(ctx context.Context, domain string) (time.Time, bool)
}

// SMTPResult is the outcome of an SMTP mailbox probe.
type SMTPResult struct {
	// Checked is true when a mail server gave a definite answer.
	Checked bool
	// Valid is true when the server accepted the mailbox and is not a catch-all.
	Valid bool
	// CatchAll is true when the server also accepted a random mailbox, so
	// its answer says nothing about this one.
	CatchAll bool
}

var gibberishRe = regexp.MustCompile(`(?i)[bcdfghjklmnpqrstvwxyz]{5,}`)

// Gibberish reports whether the local part has five or more consonants in a row.
func Gibberish(local string) bool {
	return gibberishRe.MatchString(local)
}

// Options configures a Filter.
type Options struct {
	AcceptScore   int
	SMTPCheck     bool
	AgeCheck      bool
	NewDomainDays int
	RecordChecks  bool
	Timeout       time.Duration
}

// Filter is safe for concurrent use.
type Filter struct {
	lists  *lists.Store
	rep    *reputation.Store
	scores *scores.Store
	net    Network
	opt    Options
	log    *slog.Logger
}

// New returns a Filter.
func New(l *lists.Store, r *reputation.Store, s *scores.Store, n Network, opt Options, log *slog.Logger) *Filter {
	return &Filter{lists: l, rep: r, scores: s, net: n, opt: opt, log: log}
}

// Result is the JSON answer of /filter-email.
type Result struct {
	Email             string   `json:"email"`
	Domain            string   `json:"domain"`
	Disposable        bool     `json:"disposable"`
	Blacklisted       bool     `json:"blacklisted"`
	Whitelisted       bool     `json:"whitelisted"`
	MXExists          bool     `json:"mx_exists"`
	MXRecords         []string `json:"mx_records"`
	Gibberish         bool     `json:"gibberish"`
	SMTPValid         bool     `json:"smtp_valid"`
	CatchAll          bool     `json:"catch_all"`
	NewDomain         bool     `json:"new_domain"`
	DomainAgeDays     *int     `json:"domain_age_in_days"`
	SpamKeywords      bool     `json:"spam_keywords"`
	ReputationPenalty int      `json:"reputation_penalty"`
	Score             int      `json:"score"`
	Verdict           string   `json:"verdict"`
}

// Verdicts.
const (
	Accepted = "accepted"
	Rejected = "rejected"
)

// Check scores one address.
func (f *Filter) Check(ctx context.Context, a email.Address) Result {
	if f.opt.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, f.opt.Timeout)
		defer cancel()
	}
	d := a.Domain
	r := Result{
		Email:        a.String(),
		Domain:       d,
		Disposable:   f.lists.Has(lists.Disposable, d),
		Blacklisted:  f.lists.Has(lists.Blacklist, d),
		Whitelisted:  f.lists.Has(lists.Whitelist, d),
		SpamKeywords: f.lists.ContainsKeyword(a.Local),
		Gibberish:    Gibberish(a.Local),
	}

	var (
		wg      sync.WaitGroup
		hosts   []string
		smtp    SMTPResult
		created time.Time
		known   bool
	)
	wg.Go(func() {
		var err error
		hosts, err = f.net.MX(ctx, d)
		if err != nil {
			f.log.Debug("MX lookup failed", "domain", d, "err", err)
			return
		}
		if len(hosts) > 0 && f.opt.SMTPCheck {
			smtp = f.net.SMTP(ctx, hosts, a.String())
		}
	})
	if f.opt.AgeCheck {
		wg.Go(func() { created, known = f.net.DomainAge(ctx, d) })
	}
	wg.Wait()

	r.MXRecords = hosts
	r.MXExists = len(hosts) > 0
	r.SMTPValid = smtp.Valid
	r.CatchAll = smtp.CatchAll
	if known {
		days := max(0, int(time.Since(created)/(24*time.Hour)))
		r.DomainAgeDays = &days
		r.NewDomain = days < f.opt.NewDomainDays
	}

	w := f.scores.Get()
	r.ReputationPenalty = int(float64(w["reputation"]) * f.rep.Check(d, f.opt.RecordChecks))

	score := w["base"] + r.ReputationPenalty
	for _, c := range []struct {
		on  bool
		key string
	}{
		{r.Gibberish, "gibberish"},
		{r.MXExists, "mx_exists"},
		{r.SMTPValid, "smtp_valid"},
		{r.Whitelisted, "whitelisted"},
		{r.NewDomain, "new_domain"},
		{r.Disposable, "disposable"},
		{r.Blacklisted, "blacklisted"},
		{r.SpamKeywords, "spam_keywords"},
	} {
		if c.on {
			score += w[c.key]
		}
	}
	r.Score = max(0, min(100, score))
	r.Verdict = Rejected
	if r.Score >= f.opt.AcceptScore {
		r.Verdict = Accepted
	}
	f.log.Debug("checked", "domain", d, "score", r.Score, "verdict", r.Verdict)
	return r
}
