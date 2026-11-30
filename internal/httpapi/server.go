// SPDX-License-Identifier: MIT

// Package httpapi serves the EmailFilter HTTP API.
package httpapi

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/stefanpejcic/emailfilter/internal/email"
	"github.com/stefanpejcic/emailfilter/internal/filter"
	"github.com/stefanpejcic/emailfilter/internal/lists"
	"github.com/stefanpejcic/emailfilter/internal/reputation"
	"github.com/stefanpejcic/emailfilter/internal/scores"
)

// Config configures the API server.
type Config struct {
	Filter     *filter.Filter
	Lists      *lists.Store
	Reputation *reputation.Store
	Scores     *scores.Store
	Log        *slog.Logger
	Version    string
	// APIKey, when set, is required in X-API-Key or Authorization: Bearer
	// on every endpoint except /healthz.
	APIKey string
	// RateLimit is requests per minute per client IP; 0 disables it.
	RateLimit int
	// TrustProxy lists proxies allowed to set X-Forwarded-For.
	TrustProxy []netip.Prefix
}

type route struct {
	method, path, desc string
	query, body        []string
	public             bool
	h                  http.HandlerFunc
}

// Server is an http.Handler.
type Server struct {
	cfg     Config
	routes  []route
	mux     *http.ServeMux
	limiter *rateLimiter
}

// New returns the API handler.
func New(cfg Config) *Server {
	s := &Server{cfg: cfg, mux: http.NewServeMux()}
	if cfg.RateLimit > 0 {
		s.limiter = newRateLimiter(cfg.RateLimit, time.Minute)
	}
	s.routes = []route{
		{method: "POST", path: "/filter-email", body: []string{"email"}, h: s.filterEmail,
			desc: "Checks an email against multiple rules (disposable, blacklisted, MX/SMTP, gibberish, spam keywords, domain age, reputation) and returns a score and verdict."},
		{method: "POST", path: "/feedback/spam", body: []string{"email"}, h: s.reportSpam,
			desc: "Report the domain of an email address as spam. Lowers the domain's reputation."},
		{method: "POST", path: "/whitelist", query: []string{"domain"}, h: s.addTo(lists.Whitelist), desc: "Add a domain to the whitelist."},
		{method: "DELETE", path: "/whitelist", query: []string{"domain"}, h: s.removeFrom(lists.Whitelist), desc: "Remove a domain from the whitelist."},
		{method: "POST", path: "/blacklist", query: []string{"domain"}, h: s.addTo(lists.Blacklist), desc: "Add a domain to the blacklist."},
		{method: "DELETE", path: "/blacklist", query: []string{"domain"}, h: s.removeFrom(lists.Blacklist), desc: "Remove a domain from the blacklist."},
		{method: "GET", path: "/lists", h: s.allLists, desc: "Get all lists."},
		{method: "GET", path: "/lists/{list_name}", h: s.getList, desc: "Get the entries of one list: whitelist, blacklist, disposable or spam_keywords."},
		{method: "DELETE", path: "/lists/{list_name}", h: s.clearList, desc: "Delete all entries from a list."},
		{method: "GET", path: "/scores", h: s.getScores, desc: "Get the scoring weights in effect."},
		{method: "POST", path: "/scores", body: []string{"scores"}, h: s.setScores, desc: "Update scoring weights. Keys left out keep their default. Applies immediately."},
		{method: "POST", path: "/scores/default", h: s.resetScores, desc: "Restore the default scoring weights. Applies immediately."},
		{method: "GET", path: "/reputation/{domain}", h: s.getReputation, desc: "Get how often a domain was checked and reported as spam, and its current penalty."},
		{method: "DELETE", path: "/reputation/{domain}", h: s.resetReputation, desc: "Forget a domain's checks and spam reports."},
		{method: "GET", path: "/healthz", public: true, h: s.healthz, desc: "Health check. Reports the running version. Needs no API key."},
		{method: "GET", path: "/", h: s.root, desc: "Lists all available API endpoints with basic info."},
		{method: "GET", path: "/help/{route_path...}", h: s.help, desc: "Returns detailed help for a specific API route."},
	}
	for _, rt := range s.routes {
		pattern := rt.path
		if pattern == "/" {
			pattern = "/{$}"
		}
		h := rt.h
		if !rt.public && cfg.APIKey != "" {
			h = s.requireKey(h)
		}
		s.mux.HandleFunc(rt.method+" "+pattern, h)
	}
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	defer func() {
		if v := recover(); v != nil {
			if err, ok := v.(error); ok && errors.Is(err, http.ErrAbortHandler) {
				panic(v)
			}
			s.cfg.Log.Error("panic", "path", r.URL.Path, "panic", v)
			writeError(w, http.StatusInternalServerError, "Internal server error")
		}
	}()
	ip := clientIP(r, s.cfg.TrustProxy)
	if s.limiter != nil && r.URL.Path != "/healthz" {
		if ok, retry := s.limiter.allow(ip); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(int(retry.Seconds())+1))
			writeError(w, http.StatusTooManyRequests, "Too many requests.")
			return
		}
	}
	sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
	s.mux.ServeHTTP(sw, r)
	s.cfg.Log.Debug("request", "method", r.Method, "path", r.URL.Path, "status", sw.status, "ip", ip, "duration", time.Since(start))
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (s *Server) requireKey(next http.HandlerFunc) http.HandlerFunc {
	want := []byte(s.cfg.APIKey)
	return func(w http.ResponseWriter, r *http.Request) {
		got := r.Header.Get("X-API-Key")
		if got == "" {
			if v, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
				got = strings.TrimSpace(v)
			}
		}
		if subtle.ConstantTimeCompare([]byte(got), want) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="emailfilter"`)
			writeError(w, http.StatusUnauthorized, "Missing or invalid API key.")
			return
		}
		next(w, r)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func writeError(w http.ResponseWriter, status int, detail string) {
	writeJSON(w, status, map[string]string{"detail": detail})
}

func message(w http.ResponseWriter, format string, args ...any) {
	writeJSON(w, http.StatusOK, map[string]string{"message": fmt.Sprintf(format, args...)})
}

func decodeBody(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		return fmt.Errorf("request body must be a JSON object: %w", err)
	}
	return nil
}

func (s *Server) readEmail(w http.ResponseWriter, r *http.Request) (email.Address, bool) {
	var in struct {
		Email string `json:"email"`
	}
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return email.Address{}, false
	}
	a, err := email.Parse(in.Email)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return email.Address{}, false
	}
	return a, true
}

func (s *Server) filterEmail(w http.ResponseWriter, r *http.Request) {
	a, ok := s.readEmail(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.cfg.Filter.Check(r.Context(), a))
}

func (s *Server) reportSpam(w http.ResponseWriter, r *http.Request) {
	a, ok := s.readEmail(w, r)
	if !ok {
		return
	}
	s.cfg.Reputation.MarkSpam(a.Domain)
	s.cfg.Log.Info("domain reported as spam", "domain", a.Domain)
	message(w, "Domain %s marked as spam. Thank you for reporting!", a.Domain)
}

func (s *Server) addTo(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		domain := r.URL.Query().Get("domain")
		if domain == "" {
			writeError(w, http.StatusUnprocessableEntity, "Query parameter 'domain' is required.")
			return
		}
		v, err := s.cfg.Lists.Add(name, domain)
		switch {
		case errors.Is(err, lists.ErrInvalid):
			writeError(w, http.StatusUnprocessableEntity, err.Error())
		case errors.Is(err, lists.ErrExists):
			writeError(w, http.StatusBadRequest, fmt.Sprintf("Domain already %sed.", name))
		case errors.Is(err, lists.ErrConflict):
			writeError(w, http.StatusBadRequest, fmt.Sprintf("Domain is %sed. Remove it before adding to %s.", oppositeOf(name), name))
		case err != nil:
			s.cfg.Log.Error("list update failed", "list", name, "err", err)
			writeError(w, http.StatusInternalServerError, "Failed to save the list.")
		default:
			message(w, "%s added to %s.", v, name)
		}
	}
}

func (s *Server) removeFrom(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		domain := r.URL.Query().Get("domain")
		if domain == "" {
			writeError(w, http.StatusUnprocessableEntity, "Query parameter 'domain' is required.")
			return
		}
		v, err := s.cfg.Lists.Remove(name, domain)
		switch {
		case errors.Is(err, lists.ErrInvalid):
			writeError(w, http.StatusUnprocessableEntity, err.Error())
		case errors.Is(err, lists.ErrNotFound):
			writeError(w, http.StatusNotFound, fmt.Sprintf("Domain not in %s.", name))
		case err != nil:
			s.cfg.Log.Error("list update failed", "list", name, "err", err)
			writeError(w, http.StatusInternalServerError, "Failed to save the list.")
		default:
			message(w, "%s removed from %s.", v, name)
		}
	}
}

func oppositeOf(name string) string {
	if name == lists.Whitelist {
		return lists.Blacklist
	}
	return lists.Whitelist
}

func (s *Server) allLists(w http.ResponseWriter, _ *http.Request) {
	out := make(map[string][]string, len(lists.Names))
	for _, n := range lists.Names {
		out[n], _ = s.cfg.Lists.Items(n)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getList(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(r.PathValue("list_name"))
	items, err := s.cfg.Lists.Items(name)
	if err != nil {
		writeError(w, http.StatusNotFound, "List not found.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"list": name, "items": items})
}

func (s *Server) clearList(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(r.PathValue("list_name"))
	err := s.cfg.Lists.Clear(name)
	switch {
	case errors.Is(err, lists.ErrUnknownList):
		writeError(w, http.StatusNotFound, "List not found.")
	case err != nil:
		s.cfg.Log.Error("list clear failed", "list", name, "err", err)
		writeError(w, http.StatusInternalServerError, "Failed to save the list.")
	default:
		s.cfg.Log.Info("list cleared", "list", name)
		message(w, "%s cleared.", name)
	}
}

func (s *Server) getScores(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"scores": s.cfg.Scores.Get(),
		"note":   "POST new values to /scores. Changes apply immediately.",
	})
}

func (s *Server) setScores(w http.ResponseWriter, r *http.Request) {
	var in map[string]int
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "Scores must be a JSON object of integer weights.")
		return
	}
	cur, err := s.cfg.Scores.Set(in)
	var unk *scores.UnknownKeyError
	switch {
	case errors.As(err, &unk):
		writeError(w, http.StatusBadRequest, unk.Error())
	case err != nil:
		s.cfg.Log.Error("saving scores failed", "err", err)
		writeError(w, http.StatusInternalServerError, "Failed to update scores.")
	default:
		writeJSON(w, http.StatusOK, map[string]any{"message": "Scores updated successfully.", "new_scores": cur})
	}
}

func (s *Server) resetScores(w http.ResponseWriter, _ *http.Request) {
	cur, err := s.cfg.Scores.Reset()
	if err != nil {
		s.cfg.Log.Error("saving scores failed", "err", err)
		writeError(w, http.StatusInternalServerError, "Failed to restore default scores.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"message": "Scores restored to default.", "default_scores": cur})
}

func (s *Server) getReputation(w http.ResponseWriter, r *http.Request) {
	d, err := email.CanonicalDomain(r.PathValue("domain"))
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	e := s.cfg.Reputation.Get(d)
	writeJSON(w, http.StatusOK, map[string]any{
		"domain":       d,
		"checks":       e.Checks,
		"spam_reports": e.Spam,
		"penalty":      int(float64(s.cfg.Scores.Get()["reputation"]) * e.Ratio()),
	})
}

func (s *Server) resetReputation(w http.ResponseWriter, r *http.Request) {
	d, err := email.CanonicalDomain(r.PathValue("domain"))
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if !s.cfg.Reputation.Reset(d) {
		writeError(w, http.StatusNotFound, "Domain has no reputation data.")
		return
	}
	message(w, "Reputation for %s reset.", d)
}

func (s *Server) healthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": s.cfg.Version})
}

func (s *Server) root(w http.ResponseWriter, _ *http.Request) {
	type info struct {
		Methods     []string `json:"methods"`
		Description string   `json:"description"`
		HelpURL     string   `json:"help_url"`
	}
	eps := map[string]*info{}
	for _, rt := range s.routes {
		if e, ok := eps[rt.path]; ok {
			e.Methods = append(e.Methods, rt.method)
			continue
		}
		eps[rt.path] = &info{Methods: []string{rt.method}, Description: rt.desc, HelpURL: "/help" + rt.path}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"message":             "Welcome to the EmailFilter API",
		"version":             s.cfg.Version,
		"available_endpoints": eps,
	})
}

var pathParam = regexp.MustCompile(`\{([a-z_]+)(?:\.\.\.)?\}`)

func (s *Server) help(w http.ResponseWriter, r *http.Request) {
	p := "/" + strings.Trim(r.PathValue("route_path"), "/")
	var methods, query, body []string
	desc := ""
	for _, rt := range s.routes {
		if rt.path != p {
			continue
		}
		methods = append(methods, rt.method)
		if desc == "" {
			desc = rt.desc
		}
		query = appendNew(query, rt.query...)
		body = appendNew(body, rt.body...)
	}
	if methods == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Route not found"})
		return
	}
	params := []string{}
	for _, m := range pathParam.FindAllStringSubmatch(p, -1) {
		params = append(params, m[1])
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":         p,
		"methods":      methods,
		"description":  desc,
		"path_params":  params,
		"query_params": nonNil(query),
		"body_params":  nonNil(body),
	})
}

func appendNew(dst []string, vals ...string) []string {
	for _, v := range vals {
		found := false
		for _, d := range dst {
			found = found || d == v
		}
		if !found {
			dst = append(dst, v)
		}
	}
	return dst
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
