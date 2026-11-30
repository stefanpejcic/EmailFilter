// SPDX-License-Identifier: MIT

package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stefanpejcic/emailfilter/internal/checks"
	"github.com/stefanpejcic/emailfilter/internal/filter"
	"github.com/stefanpejcic/emailfilter/internal/lists"
	"github.com/stefanpejcic/emailfilter/internal/reputation"
	"github.com/stefanpejcic/emailfilter/internal/scores"
)

type fakeNet struct{}

func (fakeNet) MX(_ context.Context, d string) ([]string, error) {
	if d == "example.com" {
		return []string{"mx.example.com"}, nil
	}
	return nil, nil
}

func (fakeNet) SMTP(context.Context, []string, string) checks.SMTPResult {
	return checks.SMTPResult{Checked: true, Valid: true}
}

func (fakeNet) DomainAge(context.Context, string) (time.Time, bool) { return time.Time{}, false }

func newServer(t *testing.T, cfg Config) *Server {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "blacklisted_domains.txt"), []byte("spamdomain.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := lists.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := reputation.Open(filepath.Join(dir, "rep.json"), 0)
	s, _ := scores.Open(filepath.Join(dir, "scores.json"))
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg.Filter = filter.New(l, r, s, fakeNet{}, filter.Options{AcceptScore: 60, SMTPCheck: true, RecordChecks: true}, log)
	cfg.Lists, cfg.Reputation, cfg.Scores, cfg.Log, cfg.Version = l, r, s, log, "test"
	return New(cfg)
}

type call struct {
	method, path, body string
	header             map[string]string
}

func do(t *testing.T, h http.Handler, c call) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
	req.RemoteAddr = "192.0.2.10:1234"
	for k, v := range c.header {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s %s: %v: %s", c.method, c.path, err, rec.Body)
	}
	return rec.Code, out
}

func TestFilterEmail(t *testing.T) {
	s := newServer(t, Config{})
	code, out := do(t, s, call{method: "POST", path: "/filter-email", body: `{"email":"John@Example.com"}`})
	if code != 200 || out["verdict"] != "accepted" || out["score"] != 90.0 || out["domain"] != "example.com" {
		t.Fatalf("%d %v", code, out)
	}
	if v, ok := out["domain_age_in_days"]; !ok || v != nil {
		t.Fatalf("unknown age should be null: %v", out)
	}
	code, _ = do(t, s, call{method: "POST", path: "/filter-email", body: `{"email":"not-an-email"}`})
	if code != 422 {
		t.Fatalf("invalid email: %d", code)
	}
	code, _ = do(t, s, call{method: "POST", path: "/filter-email", body: `nope`})
	if code != 422 {
		t.Fatalf("invalid body: %d", code)
	}
}

// Whitelist and blacklist changes apply to the next check without a restart.
func TestListChangesApplyImmediately(t *testing.T) {
	s := newServer(t, Config{})
	code, out := do(t, s, call{method: "POST", path: "/whitelist?domain=Example.com"})
	if code != 200 || out["message"] != "example.com added to whitelist." {
		t.Fatalf("%d %v", code, out)
	}
	_, out = do(t, s, call{method: "POST", path: "/filter-email", body: `{"email":"a@example.com"}`})
	if out["whitelisted"] != true || out["score"] != 100.0 {
		t.Fatalf("whitelist not applied: %v", out)
	}
	code, out = do(t, s, call{method: "POST", path: "/whitelist?domain=spamdomain.com"})
	if code != 400 || out["detail"] != "Domain is blacklisted. Remove it before adding to whitelist." {
		t.Fatalf("%d %v", code, out)
	}
	code, _ = do(t, s, call{method: "POST", path: "/whitelist?domain=example.com"})
	if code != 400 {
		t.Fatalf("duplicate: %d", code)
	}
	code, _ = do(t, s, call{method: "DELETE", path: "/blacklist?domain=other.com"})
	if code != 404 {
		t.Fatalf("remove missing: %d", code)
	}
	code, _ = do(t, s, call{method: "POST", path: "/blacklist"})
	if code != 422 {
		t.Fatalf("missing domain: %d", code)
	}
}

func TestLists(t *testing.T) {
	s := newServer(t, Config{})
	code, out := do(t, s, call{method: "GET", path: "/lists/Blacklist"})
	if code != 200 || out["list"] != "blacklist" || len(out["items"].([]any)) != 1 {
		t.Fatalf("%d %v", code, out)
	}
	code, _ = do(t, s, call{method: "DELETE", path: "/lists/blacklist"})
	if code != 200 {
		t.Fatalf("clear: %d", code)
	}
	_, out = do(t, s, call{method: "GET", path: "/lists"})
	if items := out["blacklist"].([]any); len(items) != 0 {
		t.Fatalf("list not cleared: %v", out)
	}
	code, _ = do(t, s, call{method: "GET", path: "/lists/nope"})
	if code != 404 {
		t.Fatalf("unknown list: %d", code)
	}
}

func TestScores(t *testing.T) {
	s := newServer(t, Config{})
	code, out := do(t, s, call{method: "POST", path: "/scores", body: `{"bse": 10}`})
	if code != 400 || out["detail"] != "Invalid score key: bse" {
		t.Fatalf("%d %v", code, out)
	}
	code, _ = do(t, s, call{method: "POST", path: "/scores", body: `{"base": "ten"}`})
	if code != 422 {
		t.Fatalf("non-integer: %d", code)
	}
	code, _ = do(t, s, call{method: "POST", path: "/scores", body: `{"base": 0}`})
	if code != 200 {
		t.Fatalf("set: %d", code)
	}
	_, out = do(t, s, call{method: "POST", path: "/filter-email", body: `{"email":"a@example.com"}`})
	if out["score"] != 40.0 {
		t.Fatalf("new weights not applied: %v", out)
	}
}

func TestReputation(t *testing.T) {
	s := newServer(t, Config{})
	do(t, s, call{method: "POST", path: "/filter-email", body: `{"email":"a@example.com"}`})
	do(t, s, call{method: "POST", path: "/feedback/spam", body: `{"email":"b@example.com"}`})
	code, out := do(t, s, call{method: "GET", path: "/reputation/example.com"})
	if code != 200 || out["checks"] != 1.0 || out["spam_reports"] != 1.0 || out["penalty"] != -50.0 {
		t.Fatalf("%d %v", code, out)
	}
	code, _ = do(t, s, call{method: "DELETE", path: "/reputation/example.com"})
	if code != 200 {
		t.Fatalf("reset: %d", code)
	}
	code, _ = do(t, s, call{method: "DELETE", path: "/reputation/example.com"})
	if code != 404 {
		t.Fatalf("reset unknown: %d", code)
	}
}

func TestAPIKey(t *testing.T) {
	s := newServer(t, Config{APIKey: "0123456789abcdef"})
	if code, _ := do(t, s, call{method: "GET", path: "/lists"}); code != 401 {
		t.Fatalf("no key: %d", code)
	}
	if code, _ := do(t, s, call{method: "GET", path: "/lists", header: map[string]string{"X-API-Key": "wrong"}}); code != 401 {
		t.Fatalf("wrong key: %d", code)
	}
	if code, _ := do(t, s, call{method: "GET", path: "/lists", header: map[string]string{"X-API-Key": "0123456789abcdef"}}); code != 200 {
		t.Fatalf("X-API-Key: %d", code)
	}
	if code, _ := do(t, s, call{method: "GET", path: "/lists", header: map[string]string{"Authorization": "Bearer 0123456789abcdef"}}); code != 200 {
		t.Fatalf("bearer: %d", code)
	}
	if code, out := do(t, s, call{method: "GET", path: "/healthz"}); code != 200 || out["version"] != "test" {
		t.Fatalf("healthz: %d %v", code, out)
	}
}

func TestRateLimit(t *testing.T) {
	s := newServer(t, Config{RateLimit: 2})
	for i := range 2 {
		if code, _ := do(t, s, call{method: "GET", path: "/scores"}); code != 200 {
			t.Fatalf("request %d: %d", i, code)
		}
	}
	if code, _ := do(t, s, call{method: "GET", path: "/scores"}); code != 429 {
		t.Fatalf("over the limit: %d", code)
	}
	if code, _ := do(t, s, call{method: "GET", path: "/healthz"}); code != 200 {
		t.Fatalf("healthz is limited: %d", code)
	}
}

func TestClientIP(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	for _, tc := range []struct{ remote, xff, want string }{
		{"203.0.113.5:1", "1.2.3.4", "203.0.113.5"},
		{"10.0.0.2:1", "1.2.3.4", "1.2.3.4"},
		{"10.0.0.2:1", "6.6.6.6, 1.2.3.4, 10.0.0.9", "1.2.3.4"},
		{"10.0.0.2:1", "", "10.0.0.2"},
		{"[::ffff:10.0.0.2]:1", "1.2.3.4", "1.2.3.4"},
	} {
		req := httptest.NewRequest("GET", "/", nil)
		req.RemoteAddr = tc.remote
		if tc.xff != "" {
			req.Header.Set("X-Forwarded-For", tc.xff)
		}
		if got := clientIP(req, trusted).String(); got != tc.want {
			t.Errorf("%s via %q: got %s, want %s", tc.remote, tc.xff, got, tc.want)
		}
	}
}

func TestDiscovery(t *testing.T) {
	s := newServer(t, Config{})
	code, out := do(t, s, call{method: "GET", path: "/"})
	eps, _ := out["available_endpoints"].(map[string]any)
	if code != 200 || eps["/whitelist"] == nil {
		t.Fatalf("%d %v", code, out)
	}
	code, out = do(t, s, call{method: "GET", path: "/help/lists/{list_name}"})
	if code != 200 || len(out["methods"].([]any)) != 2 || out["path_params"].([]any)[0] != "list_name" {
		t.Fatalf("%d %v", code, out)
	}
	if code, _ := do(t, s, call{method: "GET", path: "/help/nope"}); code != 404 {
		t.Fatalf("unknown route: %d", code)
	}
}
