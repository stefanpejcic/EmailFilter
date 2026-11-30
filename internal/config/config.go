// SPDX-License-Identifier: MIT

// Package config reads the settings from environment variables. A wrong
// value stops startup with an error naming the variable.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/stefanpejcic/emailfilter/internal/email"
)

// Config is the server configuration.
type Config struct {
	Listen            string
	APIKey            string
	TrustProxy        []netip.Prefix
	RateLimit         int
	ListsDir          string
	ScoresFile        string
	DataDir           string
	AcceptScore       int
	CheckTimeout      time.Duration
	SMTPCheck         bool
	SMTPHelo          string
	SMTPFrom          string
	SMTPTimeout       time.Duration
	AgeCheck          bool
	NewDomainDays     int
	RecordChecks      bool
	ReputationMax     int
	DisposableURL     string
	DisposableRefresh time.Duration
	PolicyListen      string
	LogLevel          slog.Level
}

// Load reads the configuration with getenv, usually os.Getenv.
func Load(getenv func(string) string) (Config, error) {
	e := env{get: getenv}
	host, _ := os.Hostname()
	c := Config{
		Listen:            e.str("EMAILFILTER_LISTEN", ":8000"),
		APIKey:            e.str("EMAILFILTER_API_KEY", ""),
		TrustProxy:        e.prefixes("EMAILFILTER_TRUST_PROXY"),
		RateLimit:         e.integer("EMAILFILTER_RATE_LIMIT", 120, 0, 1_000_000),
		ListsDir:          e.str("EMAILFILTER_LISTS_DIR", "lists"),
		ScoresFile:        e.str("EMAILFILTER_SCORES_FILE", "config/scores.json"),
		DataDir:           e.str("EMAILFILTER_DATA_DIR", "data"),
		AcceptScore:       e.integer("EMAILFILTER_ACCEPT_SCORE", 60, 0, 100),
		CheckTimeout:      e.duration("EMAILFILTER_CHECK_TIMEOUT", 10*time.Second),
		SMTPCheck:         e.boolean("EMAILFILTER_SMTP_CHECK", true),
		SMTPHelo:          e.str("EMAILFILTER_SMTP_HELO", host),
		SMTPFrom:          e.str("EMAILFILTER_SMTP_FROM", ""),
		SMTPTimeout:       e.duration("EMAILFILTER_SMTP_TIMEOUT", 5*time.Second),
		AgeCheck:          e.boolean("EMAILFILTER_DOMAIN_AGE_CHECK", true),
		NewDomainDays:     e.integer("EMAILFILTER_NEW_DOMAIN_DAYS", 30, 0, 36500),
		RecordChecks:      e.boolean("EMAILFILTER_RECORD_CHECKS", true),
		ReputationMax:     e.integer("EMAILFILTER_REPUTATION_MAX", 100_000, 0, 100_000_000),
		DisposableURL:     e.str("EMAILFILTER_DISPOSABLE_URL", ""),
		DisposableRefresh: e.duration("EMAILFILTER_DISPOSABLE_REFRESH", 24*time.Hour),
		PolicyListen:      e.str("EMAILFILTER_POLICY_LISTEN", ""),
		LogLevel:          e.level("EMAILFILTER_LOG_LEVEL"),
	}
	if c.APIKey != "" && len(c.APIKey) < 16 {
		e.fail("EMAILFILTER_API_KEY", errors.New("must be at least 16 characters, create one with: openssl rand -hex 32"))
	}
	if c.SMTPFrom != "" {
		if _, err := email.Parse(c.SMTPFrom); err != nil {
			e.fail("EMAILFILTER_SMTP_FROM", err)
		}
	}
	if c.SMTPHelo == "" {
		c.SMTPHelo = "localhost"
	}
	if c.DisposableURL != "" && !strings.HasPrefix(c.DisposableURL, "https://") && !strings.HasPrefix(c.DisposableURL, "http://") {
		e.fail("EMAILFILTER_DISPOSABLE_URL", errors.New("must be an http:// or https:// URL"))
	}
	if c.DisposableRefresh < time.Hour {
		e.fail("EMAILFILTER_DISPOSABLE_REFRESH", errors.New("must be at least 1h"))
	}
	return c, e.err
}

type env struct {
	get func(string) string
	err error
}

func (e *env) fail(key string, err error) {
	if e.err == nil {
		e.err = fmt.Errorf("%s: %w", key, err)
	}
}

func (e *env) str(key, def string) string {
	if v := strings.TrimSpace(e.get(key)); v != "" {
		return v
	}
	return def
}

func (e *env) integer(key string, def, lo, hi int) int {
	v := strings.TrimSpace(e.get(key))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < lo || n > hi {
		e.fail(key, fmt.Errorf("%q is not a whole number from %d to %d", v, lo, hi))
		return def
	}
	return n
}

func (e *env) boolean(key string, def bool) bool {
	switch strings.ToLower(strings.TrimSpace(e.get(key))) {
	case "":
		return def
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		e.fail(key, errors.New("must be true or false"))
		return def
	}
}

func (e *env) duration(key string, def time.Duration) time.Duration {
	v := strings.TrimSpace(e.get(key))
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		e.fail(key, fmt.Errorf("%q is not a duration like 10s or 24h", v))
		return def
	}
	return d
}

func (e *env) prefixes(key string) []netip.Prefix {
	var out []netip.Prefix
	for _, f := range strings.Split(e.get(key), ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if p, err := netip.ParsePrefix(f); err == nil {
			out = append(out, p.Masked())
		} else if a, err := netip.ParseAddr(f); err == nil {
			out = append(out, netip.PrefixFrom(a, a.BitLen()))
		} else {
			e.fail(key, fmt.Errorf("%q is not an IP address or CIDR", f))
		}
	}
	return out
}

func (e *env) level(key string) slog.Level {
	switch v := strings.ToLower(strings.TrimSpace(e.get(key))); v {
	case "", "info":
		return slog.LevelInfo
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		e.fail(key, fmt.Errorf("%q is not debug, info, warn or error", v))
		return slog.LevelInfo
	}
}
