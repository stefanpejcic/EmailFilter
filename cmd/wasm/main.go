// SPDX-License-Identifier: MIT

//go:build js && wasm

// Command wasm is EmailFilter compiled to WebAssembly for the browser demo.
// It runs the same filter as the server, with MX records from
// DNS-over-HTTPS, the domain age from RDAP and no SMTP check.
//
// JavaScript API, all functions return promises of JSON-compatible objects:
//
//	emailfilter.init({lists: {disposable: "...", ...}, rdap: {...}, doh: "https://..."})
//	emailfilter.check("user@example.com")
//	emailfilter.list(name), emailfilter.add(name, item), emailfilter.remove(name, item)
//	emailfilter.reportSpam("user@example.com")
//	emailfilter.scores(), emailfilter.setScores({...}), emailfilter.resetScores()
package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"syscall/js"
	"time"

	"github.com/stefanpejcic/emailfilter/internal/email"
	"github.com/stefanpejcic/emailfilter/internal/filter"
	"github.com/stefanpejcic/emailfilter/internal/lists"
	"github.com/stefanpejcic/emailfilter/internal/rdap"
	"github.com/stefanpejcic/emailfilter/internal/reputation"
	"github.com/stefanpejcic/emailfilter/internal/scores"
	"github.com/stefanpejcic/emailfilter/internal/webnet"
)

var version = "dev"

type state struct {
	filter *filter.Filter
	lists  *lists.Store
	rep    *reputation.Store
	scores *scores.Store
}

var st *state

func main() {
	api := map[string]any{
		"version":     version,
		"init":        async(initialize),
		"check":       async(check),
		"list":        async(listItems),
		"add":         async(addItem),
		"remove":      async(removeItem),
		"reportSpam":  async(reportSpam),
		"reputation":  async(getReputation),
		"scores":      async(func([]js.Value) (any, error) { return need(func() (any, error) { return st.scores.Get(), nil }) }),
		"setScores":   async(setScores),
		"resetScores": async(func([]js.Value) (any, error) { return need(func() (any, error) { return st.scores.Reset() }) }),
	}
	js.Global().Set("emailfilter", js.ValueOf(api))
	select {}
}

// async wraps fn as a JavaScript function returning a promise. fn runs in
// its own goroutine, as blocking on fetch from the JS callback deadlocks.
func async(fn func(args []js.Value) (any, error)) js.Func {
	return js.FuncOf(func(_ js.Value, args []js.Value) any {
		return js.Global().Get("Promise").New(js.FuncOf(func(_ js.Value, p []js.Value) any {
			resolve, reject := p[0], p[1]
			go func() {
				v, err := fn(args)
				if err != nil {
					reject.Invoke(js.Global().Get("Error").New(err.Error()))
					return
				}
				out, err := toJS(v)
				if err != nil {
					reject.Invoke(js.Global().Get("Error").New(err.Error()))
					return
				}
				resolve.Invoke(out)
			}()
			return nil
		}))
	})
}

// toJS converts through JSON so struct tags decide the field names.
func toJS(v any) (js.Value, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return js.Undefined(), err
	}
	return js.Global().Get("JSON").Call("parse", string(b)), nil
}

func fromJS(v js.Value, out any) error {
	return json.Unmarshal([]byte(js.Global().Get("JSON").Call("stringify", v).String()), out)
}

func arg(args []js.Value, i int) string {
	if i < len(args) && args[i].Type() == js.TypeString {
		return args[i].String()
	}
	return ""
}

func need(fn func() (any, error)) (any, error) {
	if st == nil {
		return nil, errors.New("call emailfilter.init first")
	}
	return fn()
}

func initialize(args []js.Value) (any, error) {
	var opts struct {
		Lists map[string]string `json:"lists"`
		RDAP  rdap.Bootstrap    `json:"rdap"`
		DoH   string            `json:"doh"`
	}
	if len(args) == 0 {
		return nil, errors.New("init needs options")
	}
	if err := fromJS(args[0], &opts); err != nil {
		return nil, err
	}
	entries := map[string][]string{}
	for name, text := range opts.Lists {
		entries[name] = splitLines(text)
	}
	servers, _ := opts.RDAP.Servers()
	if opts.DoH == "" {
		opts.DoH = "https://cloudflare-dns.com/dns-query"
	}
	l := lists.NewMemory(entries)
	r := reputation.NewMemory(10_000)
	s := scores.NewMemory()
	n := &webnet.Net{DoH: opts.DoH, RDAP: servers, Get: fetch}
	f := filter.New(l, r, s, n, filter.Options{
		AcceptScore:   60,
		AgeCheck:      true,
		NewDomainDays: 30,
		RecordChecks:  true,
		Timeout:       10 * time.Second,
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	st = &state{filter: f, lists: l, rep: r, scores: s}
	return map[string]any{
		"version":            version,
		"disposable_domains": l.Len(lists.Disposable),
		"rdap_tlds":          len(servers),
	}, nil
}

// fetch does a GET with the browser's fetch, which net/http would also use,
// at a third of the binary size.
func fetch(ctx context.Context, url, accept string) (int, []byte, error) {
	ctrl := js.Global().Get("AbortController").New()
	stop := context.AfterFunc(ctx, func() { ctrl.Call("abort") })
	defer stop()
	opts := map[string]any{
		"headers": map[string]any{"Accept": accept},
		"signal":  ctrl.Get("signal"),
	}
	resp, err := await(js.Global().Call("fetch", url, opts))
	if err != nil {
		return 0, nil, err
	}
	status := resp.Get("status").Int()
	if status != 200 {
		return status, nil, nil
	}
	text, err := await(resp.Call("text"))
	if err != nil {
		return 0, nil, err
	}
	return status, []byte(text.String()), nil
}

func await(promise js.Value) (js.Value, error) {
	done := make(chan js.Value, 1)
	failed := make(chan js.Value, 1)
	then := js.FuncOf(func(_ js.Value, a []js.Value) any { done <- a[0]; return nil })
	catch := js.FuncOf(func(_ js.Value, a []js.Value) any { failed <- a[0]; return nil })
	defer then.Release()
	defer catch.Release()
	promise.Call("then", then, catch)
	select {
	case v := <-done:
		return v, nil
	case e := <-failed:
		return js.Undefined(), errors.New(e.Call("toString").String())
	}
}

func splitLines(s string) []string {
	var out []string
	for len(s) > 0 {
		i := 0
		for i < len(s) && s[i] != '\n' {
			i++
		}
		out = append(out, s[:i])
		if i < len(s) {
			i++
		}
		s = s[i:]
	}
	return out
}

func check(args []js.Value) (any, error) {
	return need(func() (any, error) {
		a, err := email.Parse(arg(args, 0))
		if err != nil {
			return nil, err
		}
		return st.filter.Check(context.Background(), a), nil
	})
}

func listItems(args []js.Value) (any, error) {
	return need(func() (any, error) { return st.lists.Items(arg(args, 0)) })
}

func addItem(args []js.Value) (any, error) {
	return need(func() (any, error) { return st.lists.Add(arg(args, 0), arg(args, 1)) })
}

func removeItem(args []js.Value) (any, error) {
	return need(func() (any, error) { return st.lists.Remove(arg(args, 0), arg(args, 1)) })
}

func reportSpam(args []js.Value) (any, error) {
	return need(func() (any, error) {
		a, err := email.Parse(arg(args, 0))
		if err != nil {
			return nil, err
		}
		st.rep.MarkSpam(a.Domain)
		return a.Domain, nil
	})
}

func getReputation(args []js.Value) (any, error) {
	return need(func() (any, error) {
		d, err := email.CanonicalDomain(arg(args, 0))
		if err != nil {
			return nil, err
		}
		e := st.rep.Get(d)
		return map[string]any{
			"domain":       d,
			"checks":       e.Checks,
			"spam_reports": e.Spam,
			"penalty":      int(float64(st.scores.Get()["reputation"]) * e.Ratio()),
		}, nil
	})
}

func setScores(args []js.Value) (any, error) {
	return need(func() (any, error) {
		var m map[string]int
		if len(args) == 0 {
			return nil, errors.New("setScores needs an object")
		}
		if err := fromJS(args[0], &m); err != nil {
			return nil, err
		}
		return st.scores.Set(m)
	})
}
