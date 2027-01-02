package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"nazr/api/internal/auth"
	"nazr/api/internal/classify"
	"nazr/api/internal/config"
	"nazr/api/internal/conn"
	"nazr/api/internal/fingerprint"
	"nazr/api/internal/h2fp"
	"nazr/api/internal/httpfp"
	"nazr/api/internal/ipintel"
	"nazr/api/internal/store"
	"nazr/api/internal/visitor"
)

const (
	maxMetadataChars = 1000
	storeTimeout     = 5 * time.Second
)

// thumbmarkBody is the decoded /thumbmark request (spec section 4.1).
type thumbmarkBody struct {
	components  map[string]any
	options     map[string]any
	clientHash  string
	version     string
	path        string
	visitorID   string
	canvasProbe string // side signal only; never part of the thumbmark
	nonce       string // side signal only; never part of the thumbmark
	metadata    any    // nil when absent, null, or over the size cap
	metadataRaw json.RawMessage
}

type ipAddressInfo struct {
	IPAddress    string `json:"ip_address"`
	IPIdentifier string `json:"ip_identifier"`
	ASN          uint32 `json:"autonomous_system_number"`
	IPVersion    string `json:"ip_version"`
}

type classificationInfo struct {
	Tor          bool `json:"tor"`
	VPN          bool `json:"vpn"`
	Bot          bool `json:"bot"`
	Datacenter   bool `json:"datacenter"`
	PrivateRelay bool `json:"private_relay"`
	DangerLevel  int  `json:"danger_level"`
}

type uniquenessInfo struct {
	Score           float64 `json:"score"`
	VisitorsSharing int64   `json:"visitors_sharing"`
	VisitorsTotal   int64   `json:"visitors_total"`
}

type continentInfo struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

type countryInfo struct {
	ISOCode   string        `json:"iso_code"`
	Name      string        `json:"name"`
	Continent continentInfo `json:"continent"`
}

type visitorInfo struct {
	ID        string `json:"id"`
	IsNew     bool   `json:"isNew"`
	FirstSeen string `json:"firstSeen"`
	LastSeen  string `json:"lastSeen"`
}

type infoBlock struct {
	IPAddress      *ipAddressInfo     `json:"ip_address,omitempty"`
	Classification classificationInfo `json:"classification"`
	Uniqueness     uniquenessInfo     `json:"uniqueness"`
	Country        *countryInfo       `json:"country,omitempty"`
	Visitor        visitorInfo        `json:"visitor"`
	Signals        map[string]bool    `json:"signals"`
}

type collectDirective struct {
	JA4    string `json:"ja4"`
	Source string `json:"source"`
}

type thumbmarkResponse struct {
	Thumbmark  string            `json:"thumbmark"`
	Components map[string]any    `json:"components"`
	Info       infoBlock         `json:"info"`
	VisitorID  string            `json:"visitorId"`
	RequestID  string            `json:"requestId"`
	Version    string            `json:"version"`
	Metadata   any               `json:"metadata,omitempty"`
	Collect    *collectDirective `json:"collect,omitempty"`
}

// bodyLimit caps the request body at NAZR_BODY_LIMIT.
func (s *server) bodyLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, int64(s.Cfg.BodyLimit))
		next.ServeHTTP(w, r)
	})
}

// acceptableContentType allows application/json, text/plain (simple_request
// mode) and a missing Content-Type.
func acceptableContentType(ct string) bool {
	if strings.TrimSpace(ct) == "" {
		return true
	}
	mt, _, err := mime.ParseMediaType(ct)
	return err == nil && (mt == "application/json" || mt == "text/plain")
}

func isTooLarge(err error) bool {
	var mbe *http.MaxBytesError
	return errors.As(err, &mbe) || errors.Is(err, fingerprint.ErrTooLarge)
}

// validCanvasProbe reports whether s is 1..64 hex digits; anything else is
// treated as an absent probe.
func validCanvasProbe(s string) bool {
	if len(s) < 1 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

func parseThumbmarkBody(raw map[string]any) (thumbmarkBody, error) {
	var b thumbmarkBody
	comps, ok := raw["components"].(map[string]any)
	if !ok {
		return b, errors.New(`"components" must be an object`)
	}
	b.components = comps
	b.options, _ = raw["options"].(map[string]any)
	b.clientHash, _ = raw["clientHash"].(string)
	b.version, _ = raw["version"].(string)
	b.path, _ = raw["path"].(string)
	b.visitorID, _ = raw["visitorId"].(string)
	if cp, _ := raw["canvas_probe"].(string); validCanvasProbe(cp) {
		b.canvasProbe = cp
	}
	if n, _ := raw["nonce"].(string); validNonce(n) {
		b.nonce = n
	}
	if md, present := raw["metadata"]; present && md != nil {
		enc, err := marshalJSON(md)
		size := 0
		if str, isStr := md.(string); isStr {
			size = len(utf16.Encode([]rune(str)))
		} else if err == nil {
			size = len(utf16.Encode([]rune(string(enc))))
		}
		if err == nil && size <= maxMetadataChars {
			b.metadata, b.metadataRaw = md, enc
		}
	}
	return b, nil
}

// marshalJSON encodes like JSON.stringify (no HTML escaping, no newline).
func marshalJSON(v any) (json.RawMessage, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// serverComponents builds the server-observed components (unfiltered) and
// returns the JA4 in effect ("" when none). er supplies the edge's JA4 and the
// effective header order. The map is returned and stored as it is, and
// hashed after the stabilization filter. So before that filter a key is in all
// three or in none: with NAZR_PROXY_HASH_TLS=false an edge JA4 is only the
// second result. Every value is a type fingerprint.StableStringify accepts.
func serverComponents(r *http.Request, view conn.HolderView, er *edgeResult, cfg config.Config, addr netip.Addr, lookup ipintel.Lookup) (map[string]any, string) {
	sc := map[string]any{}
	ja4 := ""
	if tr := view.TLS; tr != nil {
		if tr.Hello != nil {
			sc["tls"] = tr.Component()
		} else {
			sc["tls"] = map[string]any{"ja4": tr.JA4}
		}
		ja4 = tr.JA4
	} else if er.ja4 != "" {
		if cfg.ProxyHashTLS {
			sc["tls"] = map[string]any{"ja4": er.ja4}
		}
		ja4 = er.ja4
	}
	if view.H2 != nil {
		sc["h2"] = view.H2.Component()
	}
	sc["header"] = httpfp.Component(r, er.order)
	if addr.IsValid() {
		sc["ip"] = ipintel.Component(addr, lookup)
	}
	return sc, ja4
}

// filterServer filters the server components with the client's rules. The
// stabilization rules depend on the browser, which only the client components
// carry (components.system.browser), so it is lent to Filter and removed
// again; this mirrors the client's filterThumbmarkData over the API
// components, where getBrowser() supplies the same browser.
func filterServer(server, client map[string]any, opts fingerprint.Options) map[string]any {
	sys, ok := client["system"]
	if !ok {
		return fingerprint.Filter(server, opts)
	}
	in := make(map[string]any, len(server)+1)
	for k, v := range server {
		in[k] = v
	}
	in["system"] = sys
	out := fingerprint.Filter(in, opts)
	delete(out, "system") // the server never emits a "system" component
	return out
}

func (s *server) ja4Families(ctx context.Context, ja4 string) []string {
	if ja4 == "" {
		return nil
	}
	var fams []string
	if s.Intel != nil {
		fams = append(fams, s.Intel.JA4Families(ja4)...)
	}
	local, err := s.Store.UAJA4Families(ctx, ja4, s.Cfg.UAJA4MinObservations)
	if err != nil {
		storeErrorsTotal.WithLabelValues(opUAJA4Families).Inc()
		s.Logger.Warn("server: ua/ja4 observations lookup failed", "err", err)
	}
	fams = append(fams, local...)
	slices.Sort(fams)
	return slices.Compact(fams)
}

func (s *server) handleThumbmark(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	key := auth.KeyFromContext(ctx)
	if key == nil {
		writeError(w, http.StatusForbidden, "unauthorized", "missing API key")
		return
	}
	if !acceptableContentType(r.Header.Get("Content-Type")) {
		writeError(w, http.StatusBadRequest, codeBadRequest, "Content-Type must be application/json or text/plain")
		return
	}
	raw, err := fingerprint.Decode(r.Body, int64(s.Cfg.BodyLimit))
	if err != nil {
		if isTooLarge(err) {
			writeError(w, http.StatusRequestEntityTooLarge, codePayloadTooLarge, "request body exceeds "+strconv.Itoa(s.Cfg.BodyLimit)+" bytes")
			return
		}
		writeError(w, http.StatusBadRequest, codeBadRequest, "body must be a JSON object")
		return
	}
	body, err := parseThumbmarkBody(raw)
	if err != nil {
		writeError(w, http.StatusBadRequest, codeBadRequest, err.Error())
		return
	}
	if err := s.Store.Ping(ctx); err != nil {
		s.Logger.Error("server: store ping failed", "err", err, "request_id", requestIDFrom(ctx))
		storeUnavailable(w, "store unavailable")
		return
	}

	er := s.edgeFor(r)
	addr, port, view := s.clientIP(r, er)
	s.countParseErrors(ctx, view)
	s.countEdge(er)
	var lookup ipintel.Lookup
	if s.Intel != nil && addr.IsValid() {
		lookup = s.Intel.Lookup(addr)
	}
	sc, ja4 := serverComponents(r, view, er, s.Cfg, addr, lookup)
	hasTLS := view.TLS != nil || ja4 != ""

	opts := fingerprint.OptionsFromRequest(body.options)
	merged := fingerprint.Merge(body.components, filterServer(sc, body.components, opts))
	thumbmark := fingerprint.Hash(merged)

	in, h2fpStr := s.classifyInput(r, view, body.components, lookup, ja4)
	braveFlag := false
	if sys, ok := body.components["system"].(map[string]any); ok {
		if br, ok := sys["browser"].(map[string]any); ok {
			name, _ := br["name"].(string)
			braveFlag = name == "Brave"
		}
	}
	cohort := classify.CohortKey(in.UserAgent, braveFlag, in.JA4Families)
	// A determination needs scoring on, a probe, and an established cohort;
	// without one the signal is left out of the response.
	scored := s.Cfg.CanvasProbeScoring && body.canvasProbe != ""
	if scored {
		dominant, established, err := s.Store.DominantCanvasProbe(ctx, key.ID, cohort,
			s.Now().Add(-store.ProbeWindowDays*24*time.Hour), store.ProbeNMin)
		if err != nil {
			storeErrorsTotal.WithLabelValues(opDominantCanvasProbe).Inc()
			s.Logger.Error("server: dominant canvas probe failed", "err", err, "request_id", requestIDFrom(ctx))
			established = false
		}
		in.CanvasProbeAnomaly = established && dominant != body.canvasProbe
		scored = established
	}
	cls := classify.Classify(in)
	if !scored {
		delete(cls.Signals, "canvas_probe_anomaly")
	}
	classificationTotal.WithLabelValues(strconv.FormatBool(cls.Tor), strconv.FormatBool(cls.VPN),
		strconv.FormatBool(cls.Bot), strconv.FormatBool(cls.Datacenter), strconv.FormatBool(cls.PrivateRelay)).Inc()

	vis, err := s.Resolver.Resolve(ctx, key.ID, body.visitorID, thumbmark)
	if err != nil {
		s.Logger.Error("server: visitor resolution failed", "err", err, "request_id", requestIDFrom(ctx))
		storeUnavailable(w, "store unavailable")
		return
	}

	rid := requestIDFrom(ctx)
	ipHash := ""
	resp := thumbmarkResponse{
		Thumbmark:  thumbmark,
		Components: sc,
		Info: infoBlock{
			Classification: classificationInfo{Tor: cls.Tor, VPN: cls.VPN, Bot: cls.Bot,
				Datacenter: cls.Datacenter, PrivateRelay: cls.PrivateRelay, DangerLevel: cls.DangerLevel},
			Uniqueness: uniquenessInfo{Score: visitor.Uniqueness(vis.Sharing, vis.Total),
				VisitorsSharing: vis.Sharing, VisitorsTotal: vis.Total},
			Visitor: visitorInfo{ID: vis.ID, IsNew: vis.IsNew,
				FirstSeen: vis.FirstSeen.UTC().Format(time.RFC3339), LastSeen: vis.LastSeen.UTC().Format(time.RFC3339)},
			Signals: cls.Signals,
		},
		VisitorID: vis.ID,
		RequestID: rid,
		Version:   s.Version,
		Metadata:  body.metadata,
	}
	if addr.IsValid() {
		ipHash = ipintel.Identifier(addr, s.Cfg.IPHashSalt)
		ver := "v6"
		if addr.Is4() {
			ver = "v4"
		}
		resp.Info.IPAddress = &ipAddressInfo{IPAddress: addr.String(), IPIdentifier: ipHash, ASN: lookup.ASN, IPVersion: ver}
	}
	if lookup.Country != "" {
		resp.Info.Country = &countryInfo{ISOCode: lookup.Country, Name: lookup.CountryName,
			Continent: continentInfo{Code: lookup.ContinentCode, Name: lookup.ContinentName}}
	}
	if !hasTLS && s.Rand() < s.Cfg.CollectSampleRate {
		// No JA4 was observed for this request (that is why it is sampled),
		// so there is nothing to report: source "none". "header" would name
		// the proxy header a JA4 came from, but then collect is not sent.
		resp.Collect = &collectDirective{JA4: "", Source: "none"}
	}

	ev := store.Event{
		CanvasProbe: body.canvasProbe,
		Nonce:       body.nonce,
		Cohort:      cohort,
		ID:          rid, APIKeyID: key.ID, VisitorID: vis.ID, Thumbmark: thumbmark, ClientHash: body.clientHash,
		IPHash: ipHash, JA4: ja4, H2FP: h2fpStr, UserAgent: in.UserAgent, Path: body.path,
		Metadata: body.metadataRaw, CreatedAt: s.Now().UTC(),
		EdgeTrusted: er.trustedPtr(), ClientPort: port, EdgeTLS: er.edgeTLS,
	}
	// JA3 is event-only (not a component): it hashes the extension wire
	// order, which Chromium permutes per connection.
	if view.TLS != nil {
		ev.JA3Hash = view.TLS.JA3Hash
	} else {
		ev.JA3Hash = er.ja3
	}
	ev.IP = s.storedIP(addr)
	ev.Classification, _ = marshalJSON(resp.Info.Classification)
	ev.Signals, _ = marshalJSON(cls.Signals)
	ev.Components = s.storedComponents(body.components, sc)
	ictx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	if err := s.Store.InsertEvent(ictx, ev); err != nil {
		storeErrorsTotal.WithLabelValues(opInsertEvent).Inc()
		s.Logger.Error("server: insert event failed", "err", err, "request_id", rid)
	}
	cancel()

	writeJSON(w, http.StatusOK, resp)
}

// storedIP is the raw address to store under NAZR_STORE_IP=raw, else nil.
func (s *server) storedIP(addr netip.Addr) *netip.Addr {
	if s.Cfg.StoreIP != "raw" || !addr.IsValid() {
		return nil
	}
	return &addr
}

// storedComponents is the merged client and unfiltered server components to
// store under NAZR_STORE_COMPONENTS, else nil.
func (s *server) storedComponents(client, server map[string]any) json.RawMessage {
	if !s.Cfg.StoreComponents {
		return nil
	}
	b, err := marshalJSON(fingerprint.Merge(client, server))
	if err != nil {
		return nil
	}
	return b
}

func (s *server) countParseErrors(ctx context.Context, view conn.HolderView) {
	if view.TLSError != nil {
		parseErrorsTotal.WithLabelValues("tls").Inc()
		s.Logger.Warn("server: tls fingerprint unavailable", "err", view.TLSError, "request_id", requestIDFrom(ctx))
	}
	if view.H2Error != nil {
		parseErrorsTotal.WithLabelValues("h2").Inc()
		s.Logger.Warn("server: h2 fingerprint unavailable", "err", view.H2Error, "request_id", requestIDFrom(ctx))
	}
}

// classifyInput builds the classifier input for a request from its connection
// view, client components, IP lookup and JA4, and returns the h2 fingerprint
// string ("" without HTTP/2).
func (s *server) classifyInput(r *http.Request, view conn.HolderView, comps map[string]any, lookup ipintel.Lookup, ja4 string) (classify.Input, string) {
	in := classify.Input{
		IP:                    lookup,
		HasTLS:                view.TLS != nil || ja4 != "", // same rule as handleThumbmark's hasTLS
		UserAgent:             r.Header.Get("User-Agent"),
		AcceptLanguagePresent: r.Header.Get("Accept-Language") != "",
		JA4Families:           s.ja4Families(r.Context(), ja4),
	}
	if loc, ok := comps["locales"].(map[string]any); ok {
		in.Timezone, _ = loc["timezone"].(string)
	}
	if priv, ok := comps["privacy"].(map[string]any); ok {
		in.Webdriver, _ = priv["webdriver"].(bool)
	}
	h2fpStr := ""
	if view.H2 != nil {
		h2fpStr = h2fp.Akamai(view.H2)
		in.H2Fingerprint = h2fpStr
	}
	return in, h2fpStr
}
