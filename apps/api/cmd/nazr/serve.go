package main

import (
	"context"
	crand "crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/oklog/ulid/v2"

	"nazr/api/internal/auth"
	"nazr/api/internal/certs"
	"nazr/api/internal/config"
	"nazr/api/internal/conn"
	"nazr/api/internal/ipintel"
	"nazr/api/internal/server"
	"nazr/api/internal/store"
	"nazr/api/internal/version"
	"nazr/api/internal/visitor"
	"nazr/api/internal/widgetassets"
	"nazr/api/internal/widgettoken"
)

const (
	shutdownTimeout = 15 * time.Second
	pruneInterval   = time.Hour
	pruneBatch      = 10000
	// visitorSweepBudget bounds the page visitor sweep of one hourly run. A
	// pass that does not finish continues at this replica's next run.
	visitorSweepBudget = 30 * time.Minute
	h2FrameLimit       = 65536
)

func newLogger(cfg config.Config, w io.Writer) *slog.Logger {
	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(cfg.LogLevel)); err != nil {
		lvl = slog.LevelInfo
	}
	opts := &slog.HandlerOptions{Level: lvl}
	if cfg.LogFormat == "text" {
		return slog.New(slog.NewTextHandler(w, opts))
	}
	return slog.New(slog.NewJSONHandler(w, opts))
}

func newIntel(cfg config.Config, logger *slog.Logger) (*ipintel.Service, error) {
	return ipintel.New(ipintel.Config{
		DataDir:           cfg.DataDir,
		MaxMindAccountID:  cfg.MaxMindAccountID,
		MaxMindLicenseKey: cfg.MaxMindLicenseKey,
		MaxMindEditions:   cfg.MaxMindEditions,
		AppleRelayURL:     cfg.AppleRelayURL,
		TorExitURL:        cfg.TorExitURL,
		DatacenterURLs:    cfg.DatacenterURLs,
		VPNURLs:           cfg.VPNURLs,
		JA4DBURL:          cfg.JA4DBURL,
		JA4DBToken:        cfg.JA4DBToken,
		Disabled:          cfg.ListsDisable,
		HTTPClient:        &http.Client{Timeout: 5 * time.Minute}, // MaxMind City is ~70 MB
		Logger:            logger,
	})
}

func newULID() string {
	return strings.ToUpper(ulid.MustNew(ulid.Timestamp(time.Now()), crand.Reader).String())
}

func serve(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	printConfig := fs.Bool("print-config", false, "print the effective configuration (secrets redacted) and exit")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := config.Load(os.LookupEnv)
	if err != nil {
		fmt.Fprintln(stderr, "nazr:", err)
		return 1
	}
	if err := cfg.Validate(); err != nil {
		fmt.Fprintln(stderr, "nazr:", err)
		return 1
	}
	if *printConfig {
		red := cfg.Redacted()
		keys := make([]string, 0, len(red))
		for k := range red {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			fmt.Fprintf(stdout, "%s=%s\n", k, red[k])
		}
		return 0
	}
	if err := runServer(cfg, stderr); err != nil {
		fmt.Fprintln(stderr, "nazr:", err)
		return 1
	}
	return 0
}

// logProxyNotices logs what an operator should know about the proxied-mode
// settings at start. It prints no list entry and no secret.
func logProxyNotices(cfg config.Config, logger *slog.Logger) {
	if cfg.TLSMode != "proxied" {
		if cfg.ProxyPreset != "" {
			logger.Info("NAZR_PROXY_PRESET is ignored unless NAZR_TLS_MODE=proxied", "preset", cfg.ProxyPreset)
		}
		return
	}
	if len(cfg.TrustedProxies) == 0 && len(cfg.ProxySecret) == 0 {
		logger.Warn("proxied mode trusts edge headers from any peer; set NAZR_PROXY_SECRET or NAZR_TRUSTED_PROXIES")
	}
	if n := server.UnparsedPrefixes(cfg.TrustedProxies); n > 0 {
		logger.Warn("NAZR_TRUSTED_PROXIES has entries that are not an address or a prefix; they match no peer", "count", n)
	}
}

// logAccessLogNotices warns when the request log would hold what the database
// was told not to: whole client addresses beside NAZR_STORE_IP=hash. It does
// not refuse the combination.
func logAccessLogNotices(cfg config.Config, logger *slog.Logger) {
	if cfg.AccessLog == "off" || cfg.AccessLog == "" {
		return
	}
	if cfg.StoreIP == "hash" && cfg.AccessLogIP == "raw" {
		logger.Warn("NAZR_ACCESS_LOG_IP=raw writes whole client addresses to the request log while NAZR_STORE_IP=hash keeps them out of the database")
	}
}

func runServer(cfg config.Config, logw io.Writer) error {
	logger := newLogger(cfg, logw)
	logger.Debug("effective config", "config", cfg.Redacted())
	logProxyNotices(cfg, logger)
	logAccessLogNotices(cfg, logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if cfg.DatabaseURL == "" {
		return errors.New("NAZR_DATABASE_URL is required")
	}
	st, err := store.Open(ctx, cfg.DatabaseURL, cfg.RedisURL)
	if err != nil {
		return err
	}
	defer st.Close()
	if cfg.AutoMigrate {
		if err := st.Migrate(ctx); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
	}

	sk, err := st.EnsureSigningKey(ctx, func() (store.SigningKey, error) { return widgettoken.Generate(time.Now()) })
	if err != nil {
		return fmt.Errorf("signing key: %w", err)
	}
	ring := widgettoken.NewKeyring(func(ctx context.Context) ([]store.SigningKey, error) {
		return st.ListSigningKeys(ctx, time.Now().Add(-widgettoken.SigningKeyGrace))
	})
	if err := ring.Refresh(ctx); err != nil {
		return fmt.Errorf("signing keyring: %w", err)
	}
	go ring.Run(ctx, widgettoken.SigningKeyRefresh)
	if active, ok := ring.Active(time.Now()); ok {
		logger.Info("widget signing key ready", "kid", active.Kid)
	} else {
		logger.Warn("widget signing key ready, but no key is active yet", "kid", sk.Kid, "note", "kid is the ensured key, not an active signer")
	}

	intel, err := newIntel(cfg, logger)
	if err != nil {
		return err
	}
	// ctx cancellation stops the intel background loops; Wait below proves
	// they have exited.
	intel.Start(ctx)
	defer func() { stop(); intel.Wait() }()

	var limiter auth.Limiter
	if rdb := st.Redis(); rdb != nil {
		limiter = auth.NewRedisLimiter(rdb)
	} else {
		limiter = auth.NewMemoryLimiter(time.Now)
	}
	keyCache := auth.NewKeyCache(60*time.Second, st.Redis())
	resolver := &visitor.Resolver{Repo: st, Window: cfg.VisitorMatchWindow, Now: time.Now, NewID: newULID}

	widget, err := widgetassets.Open(cfg.WidgetDir)
	if err != nil {
		return fmt.Errorf("widget assets: %w", err)
	}
	if !widgetassets.Present(widget) {
		if cfg.WidgetDir != "" {
			logger.Warn("widget assets not found in NAZR_WIDGET_DIR; widget routes disabled", "widget_dir", cfg.WidgetDir)
		} else {
			logger.Info("widget assets not embedded; widget routes disabled")
		}
		widget = nil
	}

	handler := server.New(server.Deps{
		Cfg: cfg, Store: st, Intel: intel, Resolver: resolver, Limiter: limiter,
		KeyCache: keyCache, Logger: logger, Version: version.Version,
		Now: time.Now, Rand: rand.Float64, WidgetAssets: widget,
		Signing: ring,
	})

	tlsCfg, acme, err := certs.Setup(ctx, cfg, logger)
	if err != nil {
		return err
	}

	if !certs.UsesFileCerts(cfg) {
		// Only the file-based cert watcher handles SIGHUP; otherwise a stray
		// one would hit Go's default action and kill the server.
		signal.Ignore(syscall.SIGHUP)
		logger.Debug("SIGHUP is ignored")
	}

	ln, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		return err
	}
	ln = conn.Listen(ln, conn.Options{ProxyProtocol: cfg.ProxyProtocol, TLSConfig: tlsCfg, CaptureH2: tlsCfg != nil})

	// The timeouts are mandatory: conn does the TLS handshake and ClientHello
	// capture lazily on first read, so without ReadHeaderTimeout a client that
	// connects and goes silent (slowloris) would hold a goroutine and a file
	// descriptor forever. Header size is capped well above real browser
	// headers but far below net/http's 1 MiB default.
	pub := &http.Server{
		Handler:           handler,
		ConnContext:       conn.ConnContext,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	if tlsCfg != nil {
		if err := conn.ConfigureServer(pub, h2FrameLimit); err != nil {
			return err
		}
	}

	servers := []*http.Server{pub}
	var wg sync.WaitGroup
	errc := make(chan error, 4)
	run := func(srv *http.Server, l net.Listener, name string) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			logger.Info("listening", "server", name, "addr", l.Addr().String())
			if err := srv.Serve(l); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errc <- fmt.Errorf("%s server: %w", name, err)
			}
		}()
	}
	run(pub, ln, "public")

	switch {
	case cfg.HTTPAddr != "" && cfg.TLSMode == "terminate":
		hl, err := net.Listen("tcp", cfg.HTTPAddr)
		if err != nil {
			stop()
			shutdown(servers, logger)
			wg.Wait()
			return err
		}
		hs := &http.Server{
			Handler:           certs.HTTPHandler(acme, ""),
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       30 * time.Second,
			WriteTimeout:      30 * time.Second,
			IdleTimeout:       120 * time.Second,
			MaxHeaderBytes:    64 << 10,
		}
		servers = append(servers, hs)
		run(hs, hl, "http")
	case cfg.HTTPAddr != "":
		logger.Info("NAZR_HTTP_ADDR is ignored unless NAZR_TLS_MODE=terminate", "http_addr", cfg.HTTPAddr)
	}

	if cfg.MetricsAddr != "" {
		ml, err := net.Listen("tcp", cfg.MetricsAddr)
		if err != nil {
			stop()
			shutdown(servers, logger)
			wg.Wait()
			return err
		}
		mux := http.NewServeMux()
		mux.Handle("GET /metrics", server.NewMetricsHandler())
		ms := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second}
		servers = append(servers, ms)
		run(ms, ml, "metrics")
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		retention(ctx, st, cfg, logger)
	}()

	var runErr error
	select {
	case <-ctx.Done():
		logger.Info("shutting down")
	case runErr = <-errc:
		stop()
	}
	shutdown(servers, logger)
	wg.Wait()
	return runErr
}

// shutdown drains every server concurrently within shutdownTimeout.
func shutdown(servers []*http.Server, logger *slog.Logger) {
	sctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	var wg sync.WaitGroup
	for _, s := range servers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.Shutdown(sctx); err != nil {
				logger.Error("shutdown", "err", err)
				_ = s.Close()
			}
		}()
	}
	wg.Wait()
}

// pruneCutoffs returns the times before which retention deletes rows at now:
// events (and widget reports), client logs, frame visitors, and page visitors
// with their thumbmark rows. A zero time leaves that table alone, which is
// what a retention of zero or less gives for events, logs and page visitors.
// Frame visitors always follow the visitor match window.
func pruneCutoffs(cfg config.Config, now time.Time) (events, logs, widgetVisitors, visitors time.Time) {
	if cfg.EventRetention > 0 {
		events = now.Add(-cfg.EventRetention)
	}
	if cfg.LogRetention > 0 {
		logs = now.Add(-cfg.LogRetention)
	}
	if cfg.VisitorRetention > 0 {
		visitors = now.Add(-cfg.VisitorRetention)
	}
	return events, logs, now.Add(-cfg.VisitorMatchWindow), visitors
}

// retentionJob is the retention job of one process. It remembers where a page
// visitor pass that ran out of its time budget stopped, so that the next run
// continues there; a restart begins a new pass.
type retentionJob struct {
	st     *store.Store
	cfg    config.Config
	logger *slog.Logger
	cursor string
}

// run is one retention run at now: old events, widget reports and client
// logs, frame visitors past the match window, page visitors and thumbmark
// rows past NAZR_VISITOR_RETENTION, and signing keys retired for longer than
// the grace time. It runs under the retention lock, so one replica prunes at
// a time; when another holds the lock the run is skipped. sweepBudget bounds
// the page visitor sweep, and zero is no bound. The result is a
// server.Retention constant, and it is reported to the metrics.
func (j *retentionJob) run(ctx context.Context, now time.Time, sweepBudget time.Duration) (store.RetentionCounts, string, error) {
	start := time.Now()
	var deleted store.RetentionCounts
	release, ok, err := j.st.TryRetentionLock(ctx)
	if err != nil {
		server.ReportRetentionRun(server.RetentionError, deleted, time.Since(start))
		return deleted, server.RetentionError, fmt.Errorf("retention lock: %w", err)
	}
	if !ok {
		server.ReportRetentionRun(server.RetentionSkipped, deleted, time.Since(start))
		return deleted, server.RetentionSkipped, nil
	}
	defer release()

	events, logs, widgetVisitors, visitors := pruneCutoffs(j.cfg, now)
	var errs []error
	pruned, err := j.st.Prune(ctx, events, logs, widgetVisitors, pruneBatch)
	deleted.Events, deleted.WidgetReports = pruned.Events, pruned.WidgetReports
	deleted.ClientLogs, deleted.WidgetVisitors = pruned.ClientLogs, pruned.WidgetVisitors
	if err != nil {
		errs = append(errs, fmt.Errorf("prune: %w", err))
	}
	swept, err := j.st.PruneVisitorsWith(ctx, visitors, store.VisitorPruneOptions{
		Cursor: j.cursor, Budget: sweepBudget,
		Progress: func(r store.VisitorPruneResult) {
			j.logger.Info("retention is pruning visitors", "visitors", r.Visitors, "visitor_thumbmarks", r.VisitorThumbmarks)
		},
	})
	deleted.Visitors, deleted.VisitorThumbmarks = swept.Visitors, swept.VisitorThumbmarks
	if err != nil {
		errs = append(errs, fmt.Errorf("prune visitors: %w", err))
	}
	// An unfinished pass continues at the next run; a finished or failed one
	// starts again from the beginning, which only reads what is already gone.
	j.cursor = ""
	if err == nil && !swept.Done {
		j.cursor = swept.Cursor
	}
	if _, err := j.st.DeleteRetiredSigningKeys(ctx, now.Add(-widgettoken.SigningKeyGrace)); err != nil {
		errs = append(errs, fmt.Errorf("retired signing key cleanup: %w", err))
	}
	result := server.RetentionOK
	if len(errs) > 0 {
		result = server.RetentionError
	}
	server.ReportRetentionRun(result, deleted, time.Since(start))
	return deleted, result, errors.Join(errs...)
}

// retention runs the retention job once at start and then hourly, until ctx
// ends. A zero retention disables its tables. Frame visitors are pruned once
// they are past the visitor match window.
func retention(ctx context.Context, st *store.Store, cfg config.Config, logger *slog.Logger) {
	if cfg.VisitorRetention > 0 && cfg.EventRetention <= 0 {
		logger.Warn("NAZR_VISITOR_RETENTION is set and NAZR_EVENT_RETENTION is not: events keep the ids of pruned visitors for ever")
	}
	job := &retentionJob{st: st, cfg: cfg, logger: logger}
	prune := func() {
		deleted, result, err := job.run(ctx, time.Now(), visitorSweepBudget)
		switch {
		case err != nil && ctx.Err() == nil:
			logger.Error("retention prune failed", "err", err)
		case result == server.RetentionSkipped:
			logger.Debug("retention skipped: another replica holds the lock")
		}
		if n := deleted.Events + deleted.WidgetReports + deleted.ClientLogs + deleted.WidgetVisitors + deleted.Visitors + deleted.VisitorThumbmarks; n > 0 {
			logger.Info("retention pruned rows", "rows", n,
				"events", deleted.Events, "widget_reports", deleted.WidgetReports, "client_logs", deleted.ClientLogs,
				"widget_visitors", deleted.WidgetVisitors, "visitors", deleted.Visitors, "visitor_thumbmarks", deleted.VisitorThumbmarks)
		}
	}
	prune()
	t := time.NewTicker(pruneInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			prune()
		}
	}
}
