// Package server wires the nazr HTTP API: /thumbmark (which composes every
// fingerprint, intelligence, classification and visitor package), /beacon,
// /log, health, admin key management, metrics and the static demo.
package server

import (
	"context"
	"encoding/json"
	"io/fs"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/netip"
	"time"

	"github.com/oklog/ulid/v2"

	"nazr/api/internal/auth"
	"nazr/api/internal/config"
	"nazr/api/internal/conn"
	"nazr/api/internal/ipintel"
	"nazr/api/internal/store"
	"nazr/api/internal/visitor"
	"nazr/api/internal/widgettoken"
)

// StoreAPI is the subset of *store.Store the server uses.
type StoreAPI interface {
	auth.KeyResolver
	Ping(ctx context.Context) error
	InsertEvent(ctx context.Context, e store.Event) error
	HasRecentEvent(ctx context.Context, ipHash, thumbmark string, since time.Time) (bool, error)
	RecordUAJA4(ctx context.Context, ja4, family string, now time.Time) error
	UAJA4Families(ctx context.Context, ja4 string, min int) ([]string, error)
	DominantCanvasProbe(ctx context.Context, keyID, cohort string, since time.Time, minSample int) (string, bool, error)
	CanvasProbeEntropy(ctx context.Context, keyID string, since time.Time) (visitors, distinct int64, err error)
	InsertWidgetReport(ctx context.Context, r store.WidgetReport) error
	WidgetSummary(ctx context.Context, keyID string, since time.Time, window time.Duration) (store.WidgetSummary, error)
	InsertClientLog(ctx context.Context, keyID *string, body json.RawMessage) error
	CreateKey(ctx context.Context, n store.NewKey) (store.APIKey, error)
	ListKeys(ctx context.Context) ([]store.APIKey, error)
	RevokeKey(ctx context.Context, id string) error
	FindKeyBySecretHash(ctx context.Context, hash string) (*store.APIKey, error)
	SetKeySecret(ctx context.Context, id, hash, prefix string) error
	MarkWidgetVerified(ctx context.Context, keyID, id string) (store.WidgetReport, error)
	UpgradeWidgetReport(ctx context.Context, keyID, id, verdict string, interaction json.RawMessage, issuedAt *time.Time) (store.WidgetReport, error)
	ResolveWidgetVisitor(ctx context.Context, in store.WidgetVisitorInput) (store.WidgetVisitor, error)
	WidgetReportCorrelation(ctx context.Context, keyID, id string, window time.Duration) (store.WidgetCorrelation, error)
	DeleteVisitorData(ctx context.Context, req store.DeleteRequest) (store.DeletionResult, error)
}

// IntelAPI is the subset of *ipintel.Service the server uses.
type IntelAPI interface {
	Lookup(addr netip.Addr) ipintel.Lookup
	JA4Families(ja4 string) []string
	Status() map[string]ipintel.SourceStatus
}

var (
	_ StoreAPI = (*store.Store)(nil)
	_ IntelAPI = (*ipintel.Service)(nil)
)

// Deps are the server's collaborators. Logger, Now and Rand default to
// slog.Default, time.Now and math/rand/v2.Float64. WidgetAssets is the built
// widget (widgetassets.Open); nil leaves the widget routes unregistered (404).
type Deps struct {
	Cfg      config.Config
	Store    StoreAPI
	Intel    IntelAPI
	Resolver *visitor.Resolver
	Limiter  auth.Limiter
	KeyCache *auth.KeyCache
	Logger   *slog.Logger
	Version  string
	Now      func() time.Time
	Rand     func() float64

	WidgetAssets fs.FS

	// Signing holds the widget token signing keys.
	Signing *widgettoken.Keyring
}

type server struct {
	Deps
	edgeCfg *edgeConfig
	ready   readyCache
}

// New returns the public HTTP handler. /metrics is served separately by
// NewMetricsHandler.
func New(d Deps) http.Handler {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Rand == nil {
		d.Rand = rand.Float64
	}
	// Every limiter call, the auth middleware's included, goes through the
	// counting wrapper.
	d.Limiter = countLimiter(d.Limiter)
	keys := countingResolver{d.Store}
	setStatusSource(d.Intel)
	s := &server{Deps: d, edgeCfg: newEdgeConfig(d.Cfg)}
	mux := http.NewServeMux()

	// The request log names a key for a request the middleware then refuses
	// (noteKey), and the middleware's own lines go through the server's logger.
	authMW := auth.MiddlewareOpts(keys, d.Limiter, d.Cfg.DefaultRateLimit, d.KeyCache, auth.MiddlewareOptions{OnKey: noteKey, Logger: d.Logger})
	thumb := s.globalCORS(s.bodyLimit(authMW(s.keyCORS(http.HandlerFunc(s.handleThumbmark)))))
	mux.Handle("POST /thumbmark", s.route("thumbmark", thumb))
	mux.Handle("OPTIONS /thumbmark", s.route("preflight", http.HandlerFunc(s.preflight)))
	// The widget frame runs on nazr's own origin, so origin scoping is skipped.
	reportMW := auth.MiddlewareOpts(keys, d.Limiter, d.Cfg.DefaultRateLimit, d.KeyCache, auth.MiddlewareOptions{SkipOrigin: true, OnKey: noteKey, Logger: d.Logger})
	mux.Handle("POST /widget/report", s.route("widget_report", s.bodyLimit(reportMW(http.HandlerFunc(s.handleWidgetReport)))))
	mux.Handle("POST /widget/interact", s.route("widget_interact", s.bodyLimit(reportMW(http.HandlerFunc(s.handleInteract)))))
	mux.Handle("POST /beacon", s.route("beacon", s.globalCORS(http.HandlerFunc(s.handleBeacon))))
	mux.Handle("OPTIONS /beacon", s.route("preflight", http.HandlerFunc(s.preflight)))
	mux.Handle("POST /log", s.route("log", s.globalCORS(http.HandlerFunc(s.handleLog))))
	mux.Handle("OPTIONS /log", s.route("preflight", http.HandlerFunc(s.preflight)))
	// Simple GETs: the global Allow-Origin is enough (no preflight), and it
	// lets a page on another origin, such as the demo banner, read them.
	mux.Handle("GET /healthz", s.route("healthz", s.globalCORS(http.HandlerFunc(s.handleHealthz))))
	mux.Handle("GET /readyz", s.route("readyz", s.globalCORS(http.HandlerFunc(s.handleReadyz))))

	admin := auth.AdminMiddleware(d.Cfg.AdminToken)
	mux.Handle("GET /admin/keys", s.route("admin", admin(http.HandlerFunc(s.handleListKeys))))
	mux.Handle("POST /admin/keys", s.route("admin", admin(http.HandlerFunc(s.handleCreateKey))))
	mux.Handle("DELETE /admin/keys/{id}", s.route("admin", admin(http.HandlerFunc(s.handleRevokeKey))))
	mux.Handle("GET /admin/keys/{id}/canvas-probe", s.route("admin", admin(http.HandlerFunc(s.handleCanvasProbeReport))))
	mux.Handle("GET /admin/keys/{id}/widget", s.route("admin", admin(http.HandlerFunc(s.handleWidgetSummary))))
	mux.Handle("POST /admin/keys/{id}/secret", s.route("admin", admin(http.HandlerFunc(s.handleRotateSecret))))
	// One visitor's data. A key purge has no route: it runs for as long as
	// the key has data (nazr keys purge).
	mux.Handle("POST /admin/keys/{id}/deletions", s.route("admin", admin(http.HandlerFunc(s.handleDeleteVisitorData))))

	if d.Signing != nil {
		mux.Handle("GET /widget/v1/jwks.json", s.route("widget_jwks", s.globalCORS(http.HandlerFunc(s.handleWidgetJWKS))))
		// Server-to-server: authenticated by the key's secret, so no CORS
		// and no x-api-key.
		mux.Handle("POST /widget/v1/siteverify", s.route("widget_siteverify", s.bodyLimit(http.HandlerFunc(s.handleSiteverify))))
	}
	if d.WidgetAssets != nil {
		if wa, err := newWidgetAssets(d.WidgetAssets); err != nil {
			d.Logger.Error("server: widget assets unusable; widget routes disabled", "err", err)
		} else {
			// The literal loader.js and frame patterns win over {bundle}.
			mux.Handle("GET /widget/v1/loader.js", s.route("widget", s.handleWidgetLoader(wa)))
			mux.Handle("GET /widget/v1/frame", s.route("widget", s.handleWidgetFrame(wa)))
			mux.Handle("GET /widget/v1/{bundle}", s.route("widget", s.handleWidgetBundle(wa)))
		}
	}
	if d.Cfg.DemoDir != "" {
		mux.Handle("GET /demo/", s.route("demo", demoHandler(d.Cfg.DemoDir)))
	}
	mux.Handle("GET /{$}", s.route("root", s.globalCORS(http.HandlerFunc(s.handleRoot))))
	mux.Handle("/", s.route("not_found", http.HandlerFunc(notFound)))
	// The request id and the request log wrap the mux and not each route: the
	// mux answers some requests itself (a redirect to a clean path, a request
	// target "*", a CONNECT), and those get an id and a line too.
	var h http.Handler = mux
	if accessLogOn(d.Cfg) {
		h = s.accessLog(h)
	}
	return s.requestID(h)
}

// accessLogOn reports whether the request log is installed. An empty value,
// which a zero Config has, is off.
func accessLogOn(cfg config.Config) bool {
	return cfg.AccessLog == "all" || cfg.AccessLog == "errors"
}

// route applies the per-request chain shared by every route:
// recover -> header order -> edge -> metrics, and gives the request log the
// route's name. The request ID is set outside the mux (New).
// The edge runs after the header order because OrderFor matches the queued
// capture against r.Header, and the edge deletes the secret header from it.
func (s *server) route(name string, h http.Handler) http.Handler {
	chain := s.recoverer(headerOrder(s.edge(withMetrics(name, h))))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		noteRoute(r, name)
		chain.ServeHTTP(w, r)
	})
}

type orderKey struct{}

// headerOrder claims the request's wire header order from the connection
// holder (conn.Holder.OrderFor) for every request, whichever route it hits,
// so a request that is rejected early or is not fingerprinted cannot leave
// its entry queued for a later request with the same header names.
func headerOrder(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		order := holderFromContext(r.Context()).OrderFor(r)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), orderKey{}, order)))
	})
}

// requestOrder returns the header order claimed by headerOrder, or claims it
// now when the request did not pass through route. nil means no capture.
func requestOrder(r *http.Request) []string {
	if o, ok := r.Context().Value(orderKey{}).([]string); ok {
		return o
	}
	return holderFromContext(r.Context()).OrderFor(r)
}

type requestIDKey struct{}

func requestIDFrom(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

func (s *server) requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := ulid.Make().String()
		w.Header().Set("X-Request-Id", id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestIDKey{}, id)))
	})
}

// recoverer turns a handler panic into 500 internal and logs it with the
// request ID. http.ErrAbortHandler is re-raised so net/http aborts the
// response as intended.
func (s *server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w}
		defer func() {
			p := recover()
			if p == nil {
				return
			}
			if p == http.ErrAbortHandler {
				panic(p)
			}
			notePanic(r)
			s.Logger.Error("server: handler panic", "panic", p,
				"request_id", w.Header().Get("X-Request-Id"), "method", r.Method, "path", r.URL.Path)
			if rec.status == 0 {
				writeError(w, http.StatusInternalServerError, codeInternal, "internal server error")
			}
		}()
		next.ServeHTTP(rec, r)
	})
}

type holderKey struct{}

// WithHolder attaches a connection holder to ctx. It takes precedence over
// the holder conn.ConnContext installed; tests use it to inject captures.
func WithHolder(ctx context.Context, h *conn.Holder) context.Context {
	return context.WithValue(ctx, holderKey{}, h)
}

func holderFromContext(ctx context.Context) *conn.Holder {
	if h, ok := ctx.Value(holderKey{}).(*conn.Holder); ok && h != nil {
		return h
	}
	return conn.FromContext(ctx)
}

// clientIP returns the client address and port (0 when unknown) under the
// edge decision er, and the connection's observations.
func (s *server) clientIP(r *http.Request, er *edgeResult) (netip.Addr, int, conn.HolderView) {
	h := holderFromContext(r.Context())
	var view conn.HolderView
	if h != nil {
		view = h.Snapshot()
	}
	addr, port := s.edgeCfg.client(r, h, er)
	return addr, port, view
}
