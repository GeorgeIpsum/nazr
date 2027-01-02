package server

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"nazr/api/internal/auth"
	"nazr/api/internal/ipintel"
	"nazr/api/internal/store"
)

// registry is dedicated to nazr so tests and embedders never touch the
// global default registry.
var registry = prometheus.NewRegistry()

var (
	requestsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "nazr_requests_total", Help: "HTTP requests by route and status.",
	}, []string{"route", "status"})
	requestDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name: "nazr_request_duration_seconds", Help: "HTTP request latency by route.",
		Buckets: prometheus.DefBuckets,
	}, []string{"route"})
	parseErrorsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "nazr_fingerprint_parse_errors_total", Help: "Fingerprint capture failures by kind (tls, h2, edge_ja4, edge_ja3, edge_order, edge_addr, edge_tls).",
	}, []string{"kind"})
	classificationTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "nazr_classification_total", Help: "Classifications emitted by /thumbmark.",
	}, []string{"tor", "vpn", "bot", "datacenter", "private_relay"})
	edgeRequestsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "nazr_edge_requests_total", Help: "Requests in proxied mode by edge trust (true, false, unchecked).",
	}, []string{"trusted"})
	edgeHeaderOrderTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "nazr_edge_header_order_total", Help: "Header order source of fingerprinted requests in proxied mode (edge, fallback, sniffed).",
	}, []string{"source"})
	rateLimiterErrorsTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "nazr_rate_limiter_errors_total", Help: "Rate limiter failures. The request is allowed (fail open), so a rising count means limits are not enforced.",
	})
	storeErrorsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "nazr_store_errors_total", Help: "Store failures that did not fail the request, by operation: the request was answered and the write or lookup was lost.",
	}, []string{"op"})
	retentionRunsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "nazr_retention_runs_total", Help: "Retention runs in this replica by result: ok, error, or skipped when another replica held the lock. A run that stopped at its time budget is ok.",
	}, []string{"result"})
	retentionDeletedRowsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "nazr_retention_deleted_rows_total", Help: "Rows deleted by retention, by table.",
	}, []string{"table"})
	retentionLastSuccess = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "nazr_retention_last_success_timestamp_seconds", Help: "Unix time of the last retention run that ended ok in this replica; 0 before the first.",
	})
	retentionLastDuration = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "nazr_retention_last_duration_seconds", Help: "Duration of the last retention run that ended ok in this replica.",
	})
	deletionRequestsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "nazr_deletion_requests_total", Help: "Admin deletion requests by selector kind and result (ok, dry_run, no_match, refused, incomplete, error).",
	}, []string{"kind", "result"})
	deletionDeletedRowsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "nazr_deletion_deleted_rows_total", Help: "Rows deleted by admin deletion requests, by table.",
	}, []string{"table"})
	listStaleDesc = prometheus.NewDesc("nazr_list_stale",
		"1 when an intelligence source is not loaded or its last refresh failed.", []string{"source"}, nil)
)

// statusFunc is the source-status provider of the most recently built server,
// read at scrape time by the nazr_list_stale collector.
var statusFunc atomic.Pointer[func() map[string]ipintel.SourceStatus]

type listStaleCollector struct{}

func (listStaleCollector) Describe(ch chan<- *prometheus.Desc) { ch <- listStaleDesc }

func (listStaleCollector) Collect(ch chan<- prometheus.Metric) {
	f := statusFunc.Load()
	if f == nil {
		return
	}
	for name, st := range (*f)() {
		v := 0.0
		if !st.Loaded || st.LastError != "" {
			v = 1
		}
		ch <- prometheus.MustNewConstMetric(listStaleDesc, prometheus.GaugeValue, v, name)
	}
}

func init() {
	registry.MustRegister(requestsTotal, requestDuration, parseErrorsTotal, classificationTotal, edgeRequestsTotal, edgeHeaderOrderTotal,
		rateLimiterErrorsTotal, storeErrorsTotal,
		retentionRunsTotal, retentionDeletedRowsTotal, retentionLastSuccess, retentionLastDuration,
		deletionRequestsTotal, deletionDeletedRowsTotal,
		listStaleCollector{},
		collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	// Every op is exported at zero from the start. A series that first appears
	// with the value 1 has no earlier sample, so increase() and rate() would
	// not see the first error of a process.
	for _, op := range storeErrorOps {
		storeErrorsTotal.WithLabelValues(op)
	}
	for _, r := range retentionResults {
		retentionRunsTotal.WithLabelValues(r)
	}
	for _, t := range retentionTables {
		retentionDeletedRowsTotal.WithLabelValues(t)
	}
	for _, k := range deletionKinds {
		for _, r := range deletionResults {
			deletionRequestsTotal.WithLabelValues(k, r)
		}
	}
	for _, t := range deletionTables {
		deletionDeletedRowsTotal.WithLabelValues(t)
	}
}

// The result label values of nazr_retention_runs_total.
const (
	RetentionOK      = "ok"
	RetentionError   = "error"
	RetentionSkipped = "skipped"
)

// The result label values of nazr_deletion_requests_total.
const (
	DeletionOK         = "ok"
	DeletionDryRun     = "dry_run"
	DeletionNoMatch    = "no_match"
	DeletionRefused    = "refused"
	DeletionIncomplete = "incomplete"
	DeletionError      = "error"
)

// Every label value of the retention and deletion metrics; init exports each
// series at zero. No label carries a key, an identifier or an address.
var (
	retentionResults = []string{RetentionOK, RetentionError, RetentionSkipped}
	retentionTables  = []string{"events", "widget_reports", "client_logs", "widget_visitors", "visitors", "visitor_thumbmarks"}
	deletionKinds    = []string{store.SelectorVisitor, store.SelectorThumbmark, store.SelectorFrameVisitor, store.SelectorDeviceHash}
	deletionResults  = []string{DeletionOK, DeletionDryRun, DeletionNoMatch, DeletionRefused, DeletionIncomplete, DeletionError}
	deletionTables   = []string{"visitors", "visitor_thumbmarks", "events", "widget_visitors", "widget_visitor_hashes", "widget_reports", "client_logs"}
)

// ReportRetentionRun records one run of the retention job in this replica:
// its result (a Retention constant), the rows it deleted per table, and how
// long it took. The retention loop lives in cmd/nazr, which is why this is
// exported. The rows count whatever the result is, because a run that failed
// part of the way has still deleted them; the success timestamp and the
// duration move only for RetentionOK.
func ReportRetentionRun(result string, deleted store.RetentionCounts, d time.Duration) {
	retentionRunsTotal.WithLabelValues(result).Inc()
	for table, n := range map[string]int64{
		"events": deleted.Events, "widget_reports": deleted.WidgetReports, "client_logs": deleted.ClientLogs,
		"widget_visitors": deleted.WidgetVisitors, "visitors": deleted.Visitors, "visitor_thumbmarks": deleted.VisitorThumbmarks,
	} {
		retentionDeletedRowsTotal.WithLabelValues(table).Add(float64(n))
	}
	if result == RetentionOK {
		retentionLastSuccess.SetToCurrentTime()
		retentionLastDuration.Set(d.Seconds())
	}
}

// ReportDeletion records one admin deletion request: its selector kind (a
// store.Selector constant), its result (a Deletion constant) and the rows it
// deleted. The rows of a dry run are not deleted and must not be passed. A
// kind that is not a selector kind is counted nowhere, so that a value from a
// request body can never become a label.
func ReportDeletion(kind, result string, deleted store.DeletionCounts) {
	if !slices.Contains(deletionKinds, kind) || !slices.Contains(deletionResults, result) {
		return
	}
	deletionRequestsTotal.WithLabelValues(kind, result).Inc()
	for table, n := range map[string]int64{
		"visitors": deleted.Visitors, "visitor_thumbmarks": deleted.VisitorThumbmarks, "events": deleted.Events,
		"widget_visitors": deleted.WidgetVisitors, "widget_visitor_hashes": deleted.WidgetVisitorHashes,
		"widget_reports": deleted.WidgetReports, "client_logs": deleted.ClientLogs,
	} {
		deletionDeletedRowsTotal.WithLabelValues(table).Add(float64(n))
	}
}

// countingLimiter counts the errors of the limiter it wraps in
// nazr_rate_limiter_errors_total and passes every result through, so each
// caller, the auth middleware included, is counted in one place.
type countingLimiter struct{ auth.Limiter }

func (c countingLimiter) Allow(ctx context.Context, key string, perMinute int) (bool, time.Duration, error) {
	ok, retry, err := c.Limiter.Allow(ctx, key, perMinute)
	if err != nil {
		rateLimiterErrorsTotal.Inc()
	}
	return ok, retry, err
}

// countLimiter wraps l in a countingLimiter; a nil limiter stays nil.
func countLimiter(l auth.Limiter) auth.Limiter {
	if l == nil {
		return nil
	}
	return countingLimiter{l}
}

// countingResolver is the key resolver handed to the auth middleware. It
// counts a failed key touch, which the middleware logs and ignores, in
// nazr_store_errors_total. A failed lookup is not counted: it is answered 503.
type countingResolver struct{ auth.KeyResolver }

func (c countingResolver) TouchKey(ctx context.Context, id string) error {
	err := c.KeyResolver.TouchKey(ctx, id)
	if err != nil {
		storeErrorsTotal.WithLabelValues(opTouchKey).Inc()
	}
	return err
}

// The op label values of nazr_store_errors_total.
const (
	opTouchKey             = "touch_key"
	opInsertEvent          = "insert_event"
	opDominantCanvasProbe  = "dominant_canvas_probe"
	opUAJA4Families        = "ua_ja4_families"
	opHasRecentEvent       = "has_recent_event"
	opRecordUAJA4          = "record_ua_ja4"
	opLogKeyLookup         = "log_key_lookup"
	opInsertClientLog      = "insert_client_log"
	opInsertWidgetReport   = "insert_widget_report"
	opResolveWidgetVisitor = "resolve_widget_visitor"
	opUpgradeWidgetReport  = "upgrade_widget_report"
	opWidgetCorrelation    = "widget_report_correlation"
)

// storeErrorOps lists every op value; init exports each one at zero.
var storeErrorOps = []string{
	opTouchKey, opInsertEvent, opDominantCanvasProbe, opUAJA4Families, opHasRecentEvent, opRecordUAJA4,
	opLogKeyLookup, opInsertClientLog, opInsertWidgetReport, opResolveWidgetVisitor, opUpgradeWidgetReport,
	opWidgetCorrelation,
}

// NewMetricsHandler serves the nazr Prometheus registry. Mount it on the
// metrics listener (NAZR_METRICS_ADDR), not the public one.
func NewMetricsHandler() http.Handler {
	return promhttp.HandlerFor(registry, promhttp.HandlerOpts{})
}

func setStatusSource(intel IntelAPI) {
	if intel == nil {
		return
	}
	f := intel.Status
	statusFunc.Store(&f)
}

// statusRecorder captures the response status for the metrics, the recover
// middleware and the request log.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// FlushError flushes the writer below. It stands beside Flush because
// http.ResponseController.Flush stops at the first writer that has either
// method: with Flush alone it would return nil when the flush below failed or
// is not supported.
//
// A flush sends the response header, as a 200 when the handler set no status,
// so it is recorded as the first status. Only a writer that cannot flush has
// sent nothing.
func (s *statusRecorder) FlushError() error {
	err := http.NewResponseController(s.ResponseWriter).Flush()
	if s.status == 0 && !errors.Is(err, http.ErrNotSupported) {
		s.status = http.StatusOK
	}
	return err
}

// Flush makes the recorder an http.Flusher through any number of wrappers.
func (s *statusRecorder) Flush() { _ = s.FlushError() }

// withMetrics records request count and latency under route. A panic passing
// through is counted as 500 and re-raised for the recover middleware.
func withMetrics(route string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		defer func() {
			p := recover()
			status := rec.status
			if p != nil {
				status = http.StatusInternalServerError
			} else if status == 0 {
				status = http.StatusOK
			}
			requestsTotal.WithLabelValues(route, strconv.Itoa(status)).Inc()
			requestDuration.WithLabelValues(route).Observe(time.Since(start).Seconds())
			if p != nil {
				panic(p)
			}
		}()
		next.ServeHTTP(rec, r)
	})
}
