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
)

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

const (
	smtpTTL      = time.Hour
	maxSMTPHosts = 2
)

// SMTP asks the domain's mail servers, in order, whether they accept mail
// for addr, without sending any mail. Hosts that cannot be reached, answer
// with a temporary error or refuse for policy reasons are skipped.
func (c *Checker) SMTP(ctx context.Context, hosts []string, addr string) SMTPResult {
	if r, ok := c.smtp.Get(addr); ok {
		return r
	}
	select {
	case c.smtpSem <- struct{}{}:
		defer func() { <-c.smtpSem }()
	case <-ctx.Done():
		return SMTPResult{}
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
	return SMTPResult{}
}

// probe returns ok=false when the host gave no definite answer.
func (c *Checker) probe(ctx context.Context, host, addr string) (SMTPResult, bool) {
	ctx, cancel := context.WithTimeout(ctx, c.cfg.SMTPTimeout)
	defer cancel()
	conn, err := c.dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, c.cfg.SMTPPort))
	if err != nil {
		return SMTPResult{}, false
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	cl, err := smtp.NewClient(conn, host)
	if err != nil {
		return SMTPResult{}, false
	}
	defer cl.Close()
	if err := cl.Hello(c.cfg.HeloName); err != nil {
		return SMTPResult{}, false
	}
	if err := cl.Mail(c.cfg.MailFrom); err != nil {
		return SMTPResult{}, false
	}
	if err := cl.Rcpt(addr); err != nil {
		if mailboxRejected(err) {
			_ = cl.Quit()
			return SMTPResult{Checked: true}, true
		}
		return SMTPResult{}, false
	}
	// A server that accepts a random mailbox accepts everything.
	catchAll := cl.Rcpt(randomLocal()+"@"+addr[strings.LastIndexByte(addr, '@')+1:]) == nil
	_ = cl.Quit()
	return SMTPResult{Checked: true, Valid: !catchAll, CatchAll: catchAll}, true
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
