// SPDX-License-Identifier: MIT

// Package policy is a Postfix policy delegation server (check_policy_service)
// that rejects senders EmailFilter scores as rejected. It also works with
// Proxmox Mail Gateway, which is built on Postfix.
//
// Every error, timeout or unparsable request answers DUNNO, so a problem in
// EmailFilter never stops mail.
package policy

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"time"

	"github.com/stefanpejcic/emailfilter/internal/email"
	"github.com/stefanpejcic/emailfilter/internal/filter"
)

// Checker scores an address.
type Checker interface {
	Check(ctx context.Context, a email.Address) filter.Result
}

// Server answers policy requests.
type Server struct {
	Filter  Checker
	Log     *slog.Logger
	Timeout time.Duration
}

const (
	maxLine       = 8 << 10
	maxAttributes = 100
	idleTimeout   = 5 * time.Minute
)

// Serve accepts connections until ctx is done.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	stop := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer stop()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			s.Log.Warn("policy accept failed", "err", err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		go s.handle(ctx, conn)
	}
}

func (s *Server) handle(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	br := bufio.NewReaderSize(conn, maxLine)
	var lastInstance, lastAction string
	for {
		_ = conn.SetReadDeadline(time.Now().Add(idleTimeout))
		attrs, err := readRequest(br)
		if err != nil {
			return
		}
		// Postfix asks once per recipient; one answer per message is enough.
		action := lastAction
		if inst := attrs["instance"]; inst == "" || inst != lastInstance {
			action = s.decide(ctx, attrs)
			lastInstance, lastAction = inst, action
		}
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if _, err := fmt.Fprintf(conn, "action=%s\n\n", action); err != nil {
			return
		}
	}
}

func readRequest(br *bufio.Reader) (map[string]string, error) {
	attrs := map[string]string{}
	for {
		line, err := br.ReadSlice('\n')
		if err != nil {
			return nil, err
		}
		l := strings.TrimRight(string(line), "\r\n")
		if l == "" {
			if len(attrs) == 0 {
				continue
			}
			return attrs, nil
		}
		if len(attrs) >= maxAttributes {
			return nil, errors.New("too many attributes")
		}
		if k, v, ok := strings.Cut(l, "="); ok {
			attrs[k] = v
		}
	}
}

func (s *Server) decide(ctx context.Context, attrs map[string]string) string {
	if attrs["request"] != "smtpd_access_policy" {
		return "DUNNO"
	}
	sender := attrs["sender"]
	if sender == "" {
		return "DUNNO" // bounces have the null sender
	}
	a, err := email.Parse(sender)
	if err != nil {
		return "DUNNO"
	}
	if s.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, s.Timeout)
		defer cancel()
	}
	r := s.Filter.Check(ctx, a)
	if r.Verdict != filter.Rejected {
		return "DUNNO"
	}
	s.Log.Info("sender rejected", "domain", a.Domain, "score", r.Score, "client", attrs["client_address"])
	return fmt.Sprintf("REJECT 5.7.1 Sender address rejected by EmailFilter (score %d)", r.Score)
}
