// SPDX-License-Identifier: MIT

// Command emailfilter runs the EmailFilter email validation API.
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/stefanpejcic/emailfilter/internal/checks"
	"github.com/stefanpejcic/emailfilter/internal/config"
	"github.com/stefanpejcic/emailfilter/internal/filter"
	"github.com/stefanpejcic/emailfilter/internal/httpapi"
	"github.com/stefanpejcic/emailfilter/internal/lists"
	"github.com/stefanpejcic/emailfilter/internal/policy"
	"github.com/stefanpejcic/emailfilter/internal/reputation"
	"github.com/stefanpejcic/emailfilter/internal/scores"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "-version", "--version", "version":
			fmt.Println(version)
			return
		case "healthcheck":
			os.Exit(healthcheck())
		}
	}
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "emailfilter:", err)
		os.Exit(2)
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(log)
	if err := run(cfg, log); err != nil {
		log.Error("stopped", "err", err)
		os.Exit(1)
	}
}

func run(cfg config.Config, log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	ls, err := lists.Open(cfg.ListsDir)
	if err != nil {
		return err
	}
	sc, err := scores.Open(cfg.ScoresFile)
	if err != nil {
		return err
	}
	rep, err := reputation.Open(filepath.Join(cfg.DataDir, "reputation.json"), cfg.ReputationMax)
	if err != nil {
		return err
	}
	chk := checks.New(checks.Config{
		HeloName:    cfg.SMTPHelo,
		MailFrom:    cfg.SMTPFrom,
		SMTPTimeout: cfg.SMTPTimeout,
		UserAgent:   "emailfilter/" + version,
	})
	f := filter.New(ls, rep, sc, chk, filter.Options{
		AcceptScore:   cfg.AcceptScore,
		SMTPCheck:     cfg.SMTPCheck,
		AgeCheck:      cfg.AgeCheck,
		NewDomainDays: cfg.NewDomainDays,
		RecordChecks:  cfg.RecordChecks,
		Timeout:       cfg.CheckTimeout,
	}, log)
	api := httpapi.New(httpapi.Config{
		Filter: f, Lists: ls, Reputation: rep, Scores: sc, Log: log, Version: version,
		APIKey: cfg.APIKey, RateLimit: cfg.RateLimit, TrustProxy: cfg.TrustProxy,
	})

	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", cfg.Listen)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           api,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      cfg.CheckTimeout + 30*time.Second,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}

	var wg sync.WaitGroup
	if cfg.AgeCheck {
		wg.Go(func() {
			warmCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			chk.Warm(warmCtx)
		})
	}
	wg.Go(func() {
		rep.Run(ctx, 30*time.Second, func(err error) { log.Error("saving reputation failed", "err", err) })
	})
	wg.Go(func() { watchLists(ctx, ls, log) })
	if cfg.DisposableURL != "" {
		wg.Go(func() { refreshDisposable(ctx, ls, cfg.DisposableURL, cfg.DisposableRefresh, log) })
	}
	if cfg.PolicyListen != "" {
		pln, err := lc.Listen(ctx, "tcp", cfg.PolicyListen)
		if err != nil {
			_ = ln.Close()
			return fmt.Errorf("EMAILFILTER_POLICY_LISTEN: %w", err)
		}
		ps := &policy.Server{Filter: f, Log: log, Timeout: cfg.CheckTimeout}
		wg.Go(func() {
			if err := ps.Serve(ctx, pln); err != nil {
				log.Error("policy service stopped", "err", err)
			}
		})
		log.Info("postfix policy service listening", "addr", cfg.PolicyListen)
	}

	if cfg.APIKey == "" {
		log.Warn("EMAILFILTER_API_KEY is not set: anyone who can reach the port can change lists and scores")
	}
	if !cfg.SMTPCheck {
		log.Info("SMTP mailbox check is off")
	}
	log.Info("listening", "addr", cfg.Listen, "version", version,
		"disposable_domains", ls.Len(lists.Disposable), "tracked_domains", rep.Len())

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case <-ctx.Done():
	case err = <-errc:
	}
	stop()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Warn("shutdown", "err", err)
	}
	wg.Wait()
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	log.Info("stopped")
	return nil
}

// watchLists reloads list files changed outside EmailFilter, such as by
// git pull or the disposable domains update job.
func watchLists(ctx context.Context, ls *lists.Store, log *slog.Logger) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			names, err := ls.ReloadChanged()
			if err != nil {
				log.Error("reloading lists failed", "err", err)
			}
			for _, n := range names {
				log.Info("list reloaded", "list", n, "entries", ls.Len(n))
			}
		}
	}
}

// refreshDisposable downloads the disposable domains list now and then
// every interval. A download that looks wrong keeps the current list.
func refreshDisposable(ctx context.Context, ls *lists.Store, url string, every time.Duration, log *slog.Logger) {
	client := &http.Client{Timeout: time.Minute}
	for {
		if err := downloadDisposable(ctx, client, ls, url, log); err != nil {
			log.Error("disposable domains update failed", "url", url, "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

func downloadDisposable(ctx context.Context, client *http.Client, ls *lists.Store, url string, log *slog.Logger) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "emailfilter/"+version)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var items []string
	sc := bufio.NewScanner(io.LimitReader(resp.Body, 64<<20))
	for sc.Scan() {
		items = append(items, sc.Text())
	}
	if err := sc.Err(); err != nil {
		return err
	}
	if cur := ls.Len(lists.Disposable); len(items) < cur/2 {
		return fmt.Errorf("download has %d lines, the current list has %d entries; keeping the current list", len(items), cur)
	}
	n, err := ls.Replace(lists.Disposable, items)
	if err != nil {
		return err
	}
	log.Info("disposable domains updated", "entries", n)
	return nil
}

// healthcheck is for Docker HEALTHCHECK, as the image has no shell or curl.
func healthcheck() int {
	addr := os.Getenv("EMAILFILTER_LISTEN")
	if addr == "" {
		addr = ":8000"
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + net.JoinHostPort(host, port) + "/healthz") //nolint:gosec,noctx // our own address, from our own config
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintln(os.Stderr, "healthz:", resp.Status)
		return 1
	}
	return 0
}
