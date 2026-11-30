// SPDX-License-Identifier: MIT

package checks

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"net/smtp"
	"net/textproto"
	"strings"
	"time"

	"github.com/stefanpejcic/emailfilter/internal/filter"
)

const (
	smtpTTL = time.Hour
	// a server that gave no answer (timeout, greylisting, a block of our
	// IP) is not asked again for a while, so it cannot slow every check
	smtpUnknownTTL = 10 * time.Minute
	maxSMTPHosts   = 2
)

// SMTP asks the domain's mail servers, in order, whether they accept mail
// for addr, without sending any mail. Hosts that cannot be reached, answer
// with a temporary error or refuse for policy reasons are skipped.
func (c *Checker) SMTP(ctx context.Context, hosts []string, addr string) filter.SMTPResult {
	if r, ok := c.smtp.Get(addr); ok {
		return r
	}
	select {
	case c.smtpSem <- struct{}{}:
		defer func() { <-c.smtpSem }()
	case <-ctx.Done():
		return filter.SMTPResult{}
	}
	for i, h := range hosts {
		if i >= maxSMTPHosts || ctx.Err() != nil {
			break
		}
		if r, ok := c.probe(ctx, h, addr); ok {
			c.smtp.Set(addr, r, smtpTTL)
			return r
		}
	}
	// no definite answer; remember that unless the caller gave up
	if !errors.Is(ctx.Err(), context.Canceled) {
		c.smtp.Set(addr, filter.SMTPResult{}, smtpUnknownTTL)
	}
	return filter.SMTPResult{}
}

// probe returns ok=false when the host gave no definite answer.
func (c *Checker) probe(ctx context.Context, host, addr string) (filter.SMTPResult, bool) {
	ctx, cancel := context.WithTimeout(ctx, c.cfg.SMTPTimeout)
	defer cancel()
	conn, err := c.dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, c.cfg.SMTPPort))
	if err != nil {
		return filter.SMTPResult{}, false
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	cl, err := smtp.NewClient(conn, host)
	if err != nil {
		return filter.SMTPResult{}, false
	}
	defer cl.Close()
	if err := cl.Hello(c.cfg.HeloName); err != nil {
		return filter.SMTPResult{}, false
	}
	if err := cl.Mail(c.cfg.MailFrom); err != nil {
		return filter.SMTPResult{}, false
	}
	if err := cl.Rcpt(addr); err != nil {
		if mailboxRejected(err) {
			_ = cl.Quit()
			return filter.SMTPResult{Checked: true}, true
		}
		return filter.SMTPResult{}, false
	}
	// A server that accepts a random mailbox accepts everything.
	catchAll := cl.Rcpt(randomLocal()+"@"+addr[strings.LastIndexByte(addr, '@')+1:]) == nil
	_ = cl.Quit()
	return filter.SMTPResult{Checked: true, Valid: !catchAll, CatchAll: catchAll}, true
}

// mailboxRejected reports whether a RCPT error says the mailbox does not
// exist, as opposed to a temporary failure or a policy block of our IP.
func mailboxRejected(err error) bool {
	var te *textproto.Error
	if !errors.As(err, &te) || te.Code < 500 || te.Code > 599 {
		return false
	}
	msg := strings.TrimSpace(te.Msg)
	if len(msg) >= 4 && msg[0] == '5' && msg[1] == '.' {
		// enhanced status code: 5.1.x is a bad address, 5.7.x is policy
		return strings.HasPrefix(msg, "5.1.")
	}
	return te.Code == 550 || te.Code == 551 || te.Code == 553
}

func randomLocal() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "emailfilter-" + hex.EncodeToString(b)
}
