// SPDX-License-Identifier: MIT

// Command load sends email checks to an email validation API and reports
// throughput and latency, or records every answer for the accuracy table.
//
//	load -url http://127.0.0.1:18100/filter-email -body '{"email":"{email}"}' -emails addrs.txt -n 2000 -c 10
//	load -url 'http://127.0.0.1:18102/?email={email}' -method GET -emails labeled.txt -record answers.jsonl
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type headers []string

func (h *headers) String() string     { return strings.Join(*h, ", ") }
func (h *headers) Set(v string) error { *h = append(*h, v); return nil }

func main() {
	target := flag.String("url", "", "URL; {email} is replaced, URL-escaped")
	method := flag.String("method", "POST", "HTTP method")
	body := flag.String("body", "", "request body; {email} is replaced, JSON-escaped")
	file := flag.String("emails", "", "file with one address per line")
	n := flag.Int("n", 0, "requests to send, cycling through the addresses (default: each address once)")
	c := flag.Int("c", 1, "concurrent requests")
	timeout := flag.Duration("timeout", 60*time.Second, "per request")
	record := flag.String("record", "", "write every answer to this JSON lines file")
	var hdrs headers
	flag.Var(&hdrs, "H", "header, like 'Content-Type: application/json' (repeatable)")
	flag.Parse()

	emails, err := readLines(*file)
	if err != nil || len(emails) == 0 || *target == "" {
		fmt.Fprintln(os.Stderr, "need -url and -emails with at least one address:", err)
		os.Exit(2)
	}
	total := *n
	if total == 0 {
		total = len(emails)
	}

	client := &http.Client{Timeout: *timeout, Transport: &http.Transport{MaxIdleConnsPerHost: *c, MaxConnsPerHost: *c}}
	var (
		next     atomic.Int64
		failed   atomic.Int64
		mu       sync.Mutex
		lat      = make([]time.Duration, 0, total)
		answers  []map[string]any
		wg       sync.WaitGroup
		statuses = map[int]int{}
	)
	start := time.Now()
	for range *c {
		wg.Go(func() {
			for {
				i := int(next.Add(1)) - 1
				if i >= total {
					return
				}
				email := emails[i%len(emails)]
				u := strings.ReplaceAll(*target, "{email}", url.QueryEscape(email))
				esc, _ := json.Marshal(email)
				b := strings.ReplaceAll(*body, "{email}", string(esc[1:len(esc)-1]))
				req, _ := http.NewRequestWithContext(context.Background(), *method, u, strings.NewReader(b))
				for _, h := range hdrs {
					k, v, _ := strings.Cut(h, ":")
					req.Header.Set(strings.TrimSpace(k), strings.TrimSpace(v))
				}
				t := time.Now()
				resp, err := client.Do(req)
				var out []byte
				status := 0
				if err == nil {
					out, _ = io.ReadAll(resp.Body)
					_ = resp.Body.Close()
					status = resp.StatusCode
				}
				d := time.Since(t)
				if err != nil || status >= 500 || status == 429 {
					failed.Add(1)
				}
				mu.Lock()
				lat = append(lat, d)
				statuses[status]++
				if *record != "" {
					a := map[string]any{"email": email, "status": status, "ms": d.Milliseconds()}
					if err != nil {
						a["error"] = err.Error()
					}
					var parsed any
					if json.Unmarshal(out, &parsed) == nil {
						a["body"] = parsed
					} else {
						a["raw"] = string(out)
					}
					answers = append(answers, a)
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	elapsed := time.Since(start)
	slices.Sort(lat)
	pct := func(p float64) time.Duration { return lat[min(len(lat)-1, int(float64(len(lat))*p))] }
	ms := func(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
	report := map[string]any{
		"requests": total, "concurrency": *c, "failed": failed.Load(), "statuses": statuses,
		"seconds": elapsed.Seconds(), "req_per_s": float64(total) / elapsed.Seconds(),
		"p50_ms": ms(pct(.50)), "p95_ms": ms(pct(.95)), "p99_ms": ms(pct(.99)), "max_ms": ms(lat[len(lat)-1]),
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(report)
	if *record != "" {
		f, err := os.Create(*record)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		w := bufio.NewWriter(f)
		for _, a := range answers {
			b, _ := json.Marshal(a)
			_, _ = w.Write(append(b, '\n'))
		}
		if err := errors.Join(w.Flush(), f.Close()); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
}

func readLines(path string) ([]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			out = append(out, strings.Fields(l)[0])
		}
	}
	return out, nil
}
