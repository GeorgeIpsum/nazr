package server

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"nazr/api/internal/auth"
	"nazr/api/internal/ipintel"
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
		listStaleCollector{},
		collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	// Every op is exported at zero from the start. A series that first appears
	// with the value 1 has no earlier sample, so increase() and rate() would
	// not see the first error of a process.
	for _, op := range storeErrorOps {
		storeErrorsTotal.WithLabelValues(op)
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
