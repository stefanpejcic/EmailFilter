// SPDX-License-Identifier: MIT

package config

import (
	"strings"
	"testing"
	"time"
)

func load(vars map[string]string) (Config, error) {
	return Load(func(k string) string { return vars[k] })
}

func TestDefaults(t *testing.T) {
	c, err := load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != ":8000" || c.AcceptScore != 60 || !c.SMTPCheck || c.CheckTimeout != 10*time.Second || c.RateLimit != 120 {
		t.Fatalf("%+v", c)
	}
}

func TestValues(t *testing.T) {
	c, err := load(map[string]string{
		"EMAILFILTER_TRUST_PROXY": "10.0.0.0/8, 192.168.1.5",
		"EMAILFILTER_SMTP_CHECK":  "false",
		"EMAILFILTER_LOG_LEVEL":   "debug",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.TrustProxy) != 2 || c.TrustProxy[1].String() != "192.168.1.5/32" || c.SMTPCheck {
		t.Fatalf("%+v", c)
	}
}

func TestErrorsNameTheVariable(t *testing.T) {
	for k, v := range map[string]string{
		"EMAILFILTER_ACCEPT_SCORE":  "101",
		"EMAILFILTER_SMTP_CHECK":    "maybe",
		"EMAILFILTER_CHECK_TIMEOUT": "10",
		"EMAILFILTER_API_KEY":       "short",
		"EMAILFILTER_TRUST_PROXY":   "proxy.local",
		"EMAILFILTER_SMTP_FROM":     "nope",
		"EMAILFILTER_LOG_LEVEL":     "loud",
	} {
		_, err := load(map[string]string{k: v})
		if err == nil || !strings.HasPrefix(err.Error(), k+":") {
			t.Errorf("%s=%s: error %v", k, v, err)
		}
	}
}
