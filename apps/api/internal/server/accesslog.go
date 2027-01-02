package server

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"slices"
	"time"
	"unicode/utf8"

	"nazr/api/internal/config"
	"nazr/api/internal/ipintel"
	"nazr/api/internal/store"
	"nazr/api/internal/ua"
)

// The request log writes one line per request on the public listener, with
// the message accessMsg, when the handler returns. Its design is
// docs/superpowers/specs/2026-12-31-access-log-design.md.
//
// What it reads of a request: the method, the path, Host, Origin, by setting
// User-Agent, and the count of body bytes the handlers read. It never reads
// the query string, x-api-key, Authorization, Referer, an edge header or a
// body.
const accessMsg = "access"

// Byte limits of the client-chosen fields. A value is cut before the slog
// handler escapes it.
const (
	accessMaxMethod = 16
	accessMaxPath   = 256
	accessMaxHost   = 255
	accessMaxOrigin = 256
	accessMaxUA     = 512
)

// accessRecord is what the inner middleware and the handlers tell the request
// log about one request. Only the request's goroutine writes to it, so it has
// no lock.
type accessRecord struct {
	route    string      // set by route; empty when the mux answered itself
	keyID    string      // set once a key was resolved
	edge     *edgeResult // set by the edge middleware
	panicked bool        // set by recoverer
}

type accessKey struct{}

// accessFrom returns the request's record, or nil when the request log is off.
func accessFrom(ctx context.Context) *accessRecord {
	rec, _ := ctx.Value(accessKey{}).(*accessRecord)
	return rec
}

// The setters below do nothing without a record.

func noteRoute(r *http.Request, name string) {
	if rec := accessFrom(r.Context()); rec != nil {
		rec.route = name
	}
}

func noteEdge(r *http.Request, er *edgeResult) {
	if rec := accessFrom(r.Context()); rec != nil {
		rec.edge = er
	}
}

func notePanic(r *http.Request) {
	if rec := accessFrom(r.Context()); rec != nil {
		rec.panicked = true
	}
}

// noteKey names the key a request resolved. A handler calls it as soon as its
// lookup returned a key, before it checks revocation, so a refused request
// still names its key. A nil key is ignored.
func noteKey(r *http.Request, key *store.APIKey) {
	if key == nil {
		return
	}
	if rec := accessFrom(r.Context()); rec != nil {
		rec.keyID = key.ID
	}
}

// accessWriter is the outermost response writer of a logged request. It adds
// a byte count and the error code of auth.WriteError to statusRecorder, and
// like it reaches the server's own writer through Unwrap.
type accessWriter struct {
	statusRecorder
	bytes   int64
	errCode string
}

func (a *accessWriter) Write(b []byte) (int, error) {
	n, err := a.statusRecorder.Write(b)
	a.bytes += int64(n)
	return n, err
}

// NoteErrorCode keeps the first error code auth.WriteError reports.
func (a *accessWriter) NoteErrorCode(code string) {
	if a.errCode == "" {
		a.errCode = code
	}
}

// countingBody counts the request body bytes the handlers read.
type countingBody struct {
	io.ReadCloser
	n int64
}

func (c *countingBody) Read(p []byte) (int, error) {
	n, err := c.ReadCloser.Read(p)
	c.n += int64(n)
	return n, err
}

// accessLog writes the request log line. It sits outside the mux, so it also
// sees the answers the mux writes itself, and outside everything that can
// refuse a request. A panic passing through is logged and re-raised.
func (s *server) accessLog(next http.Handler) http.Handler {
	errorsOnly := s.Cfg.AccessLog == "errors"
	skip := slices.Clone(s.Cfg.AccessLogSkip)
	rate := s.Cfg.AccessLogSampleRate
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &accessRecord{}
		aw := &accessWriter{statusRecorder: statusRecorder{ResponseWriter: w}}
		r = r.WithContext(context.WithValue(r.Context(), accessKey{}, rec))
		var body *countingBody
		if r.Body != nil && r.Body != http.NoBody {
			body = &countingBody{ReadCloser: r.Body}
			r.Body = body
		}
		defer func() {
			p := recover()
			elapsed := time.Since(start)
			status := aw.status
			if status == 0 && p == nil {
				status = http.StatusOK
			}
			aborted := p != nil || r.Context().Err() != nil
			route := rec.route
			if route == "" {
				route = config.AccessLogUnrouted
			}
			failed := status >= 400 || aborted || rec.panicked
			sampled := false
			write := !slices.Contains(skip, route) && (failed || !errorsOnly)
			if write && !failed && rate < 1 {
				sampled = true
				write = rate > 0 && s.Rand() < rate
			}
			if write {
				var in int64
				if body != nil {
					in = body.n
				}
				s.writeAccess(r, rec, aw, route, status, in, elapsed, aborted, sampled)
			}
			if p != nil {
				panic(p)
			}
		}()
		next.ServeHTTP(aw, r)
	})
}

// writeAccess builds and writes one line. Nothing is built when the logger's
// level excludes it.
func (s *server) writeAccess(r *http.Request, rec *accessRecord, aw *accessWriter, route string, status int, bytesIn int64,
	elapsed time.Duration, aborted, sampled bool) {
	level := slog.LevelInfo
	if status >= 500 || rec.panicked {
		level = slog.LevelWarn
	}
	ctx := r.Context()
	if !s.Logger.Enabled(ctx, level) {
		return
	}
	attrs := make([]slog.Attr, 0, 20)
	attrs = append(attrs,
		slog.String("request_id", requestIDFrom(ctx)),
		slog.String("route", route),
		slog.String("method", cutUTF8(r.Method, accessMaxMethod)),
		slog.String("path", cutUTF8(r.URL.Path, accessMaxPath)),
		slog.Int("status", status))
	if aw.errCode != "" {
		attrs = append(attrs, slog.String("error", aw.errCode))
	}
	attrs = append(attrs,
		slog.Int64("bytes_in", bytesIn),
		slog.Int64("bytes_out", aw.bytes),
		slog.Float64("duration_ms", float64(elapsed.Microseconds())/1000),
		slog.String("proto", r.Proto))
	if r.Host != "" {
		attrs = append(attrs, slog.String("host", cutUTF8(r.Host, accessMaxHost)))
	}
	if origin, ok := r.Header["Origin"]; ok && len(origin) > 0 {
		attrs = append(attrs, slog.String("origin", cutUTF8(origin[0], accessMaxOrigin)))
	}
	if rec.keyID != "" {
		attrs = append(attrs, slog.String("key_id", rec.keyID))
	}
	ipForm := s.Cfg.AccessLogIP
	if s.edgeCfg.proxied || (ipForm != "" && ipForm != "none") {
		holder := holderFromContext(ctx)
		er := rec.edge
		if er == nil {
			// The mux answered this request itself, so no edge middleware
			// ran. A nil sniffed order consumes nothing from the order queue,
			// and nothing reads the request after this.
			er = s.edgeCfg.evaluate(r, holder, nil)
		}
		if er.proxied {
			attrs = append(attrs, slog.String("edge", er.label()))
		}
		addr, _ := s.edgeCfg.client(r, holder, er)
		if a, ok := accessAddr(ipForm, addr, s.Cfg.IPHashSalt); ok {
			attrs = append(attrs, a)
		}
	}
	switch s.Cfg.AccessLogUA {
	case "family":
		attrs = append(attrs, slog.String("ua_family", ua.Family(r.Header.Get("User-Agent"))))
	case "raw":
		if v := r.Header.Get("User-Agent"); v != "" {
			attrs = append(attrs, slog.String("user_agent", cutUTF8(v, accessMaxUA)))
		}
	}
	if aborted {
		attrs = append(attrs, slog.Bool("aborted", true))
	}
	if rec.panicked {
		attrs = append(attrs, slog.Bool("panic", true))
	}
	if sampled {
		attrs = append(attrs, slog.Float64("sample_rate", s.Cfg.AccessLogSampleRate))
	}
	s.Logger.LogAttrs(ctx, level, accessMsg, attrs...)
}

// accessAddr returns the address field in the given form. An invalid address,
// and the forms "none" and "", give none.
func accessAddr(form string, addr netip.Addr, salt string) (slog.Attr, bool) {
	if !addr.IsValid() {
		return slog.Attr{}, false
	}
	switch form {
	case "hash":
		return slog.String("client_ip_hash", ipintel.Identifier(addr, salt)), true
	case "truncated":
		bits := 24
		if addr.Is6() {
			bits = 48
		}
		p, err := addr.WithZone("").Prefix(bits)
		if err != nil {
			return slog.Attr{}, false
		}
		return slog.String("client_ip", p.Addr().String()), true
	case "raw":
		return slog.String("client_ip", addr.String()), true
	}
	return slog.Attr{}, false
}

// cutUTF8 returns s cut to at most limit bytes, at a UTF-8 boundary when the
// cut would fall inside a character. Nothing is appended. A value that is not
// valid UTF-8 is cut at the limit; the slog handler escapes what remains.
func cutUTF8(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for i := limit; i > limit-utf8.UTFMax && i > 0; i-- {
		if utf8.RuneStart(s[i]) {
			return s[:i]
		}
	}
	return s[:limit]
}
