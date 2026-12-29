package server

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"strings"

	"nazr/api/internal/config"
	"nazr/api/internal/conn"
	"nazr/api/internal/httpfp"
)

// edgeConfig is everything the edge check needs, parsed once when the server
// is built.
type edgeConfig struct {
	proxied bool // NAZR_TLS_MODE=proxied

	// checkPeer is true when a peer list is configured, also one of which no
	// entry parses: such a list matches no peer.
	checkPeer bool
	peers     []netip.Prefix // the socket peer must be inside one of these
	walk      []netip.Prefix // skipped by the client-IP walk

	secretHeader string              // "" when none is configured
	secrets      [][sha256.Size]byte // digests of the accepted values

	clientIPHeader string

	// The edge input headers; "" disables one.
	ja4Header        string
	ja3Header        string
	clientAddrHeader string
	edgeTLSHeader    string

	// legacy is true when every setting that came with the edge check has its
	// default. Such a deployment keeps the JA4 read it always had: the first
	// field line, where any other setup drops a repeated header.
	legacy bool

	strip stripSet // names that never reach the header order
}

func newEdgeConfig(cfg config.Config) *edgeConfig {
	prefixes := parsePrefixes(cfg.TrustedProxies)
	ec := &edgeConfig{
		proxied:          cfg.TLSMode == "proxied",
		checkPeer:        len(cfg.TrustedProxies) > 0,
		peers:            prefixes,
		walk:             prefixes,
		secretHeader:     cfg.ProxySecretHeader,
		clientIPHeader:   cfg.ClientIPHeader,
		ja4Header:        cfg.JA4Header,
		ja3Header:        cfg.JA3Header,
		clientAddrHeader: cfg.ClientAddrHeader,
		edgeTLSHeader:    cfg.EdgeTLSHeader,
		legacy: cfg.ProxySecretHeader == "" && len(cfg.ProxySecret) == 0 && cfg.JA3Header == "" &&
			cfg.HeaderOrderHeader == "" && cfg.HeaderCountHeader == "" && cfg.ClientAddrHeader == "" &&
			cfg.EdgeTLSHeader == "" && len(cfg.ProxyStripHeaders) == 0 && cfg.ProxyHashTLS && cfg.ProxyPreset == "",
		strip: newStripSet([]string{cfg.ProxySecretHeader}),
	}
	for _, v := range cfg.ProxySecret {
		ec.secrets = append(ec.secrets, sha256.Sum256([]byte(v)))
	}
	return ec
}

// edgeResult is the edge decision for one request and the edge inputs that
// decision allows.
type edgeResult struct {
	proxied bool           // NAZR_TLS_MODE=proxied
	checked bool           // proxied, and a peer list or a secret is configured
	trusted bool           // the configured checks passed; false when !checked
	peer    netip.AddrPort // the socket peer, unmapped, no zone; zero when unknown
	order   httpfp.Order   // the effective header order

	// The validated edge inputs. Each is zero when its header is absent,
	// disabled, invalid or not usable.
	ja4     string         // lowercase
	ja3     string         // lowercase
	edgeTLS string         // as the edge sent it
	client  netip.AddrPort // from the client-address header, unmapped

	addrInvalid bool     // the client-address header was present and failed validation
	errs        []string // parse-error kinds of the inputs that failed, each at most once
}

// usable reports whether edge inputs may be read.
func (er *edgeResult) usable() bool { return er.proxied && (!er.checked || er.trusted) }

// untrusted reports whether a configured check failed.
func (er *edgeResult) untrusted() bool { return er.checked && !er.trusted }

// trustedPtr is the value of the edge_trusted columns: nil when no check applied.
func (er *edgeResult) trustedPtr() *bool {
	if !er.checked {
		return nil
	}
	t := er.trusted
	return &t
}

// label is the request's value of the metric label trusted.
func (er *edgeResult) label() string {
	switch {
	case !er.checked:
		return "unchecked"
	case er.trusted:
		return "true"
	default:
		return "false"
	}
}

// evaluate decides trust for one request and reads its edge inputs. It deletes
// the secret header from r.Header, so a second call on the same request finds
// none. sniffed is what requestOrder(r) returned; it is not modified. Outside
// proxied mode nothing is checked, read or deleted.
func (ec *edgeConfig) evaluate(r *http.Request, h *conn.Holder, sniffed []string) *edgeResult {
	if !ec.proxied {
		return &edgeResult{order: httpfp.Order{Names: sniffed}}
	}
	er := &edgeResult{proxied: true, checked: ec.checkPeer || len(ec.secrets) > 0, peer: socketPeer(r, h)}
	peerOK := !ec.checkPeer || (er.peer.IsValid() && inPrefixes(er.peer.Addr(), ec.peers))
	secretOK := len(ec.secrets) == 0 || ec.secretMatches(r)
	er.trusted = er.checked && peerOK && secretOK
	if ec.secretHeader != "" {
		r.Header.Del(ec.secretHeader)
	}
	if er.usable() {
		ec.readInputs(r, er)
	}
	er.order = ec.order(r, sniffed)
	return er
}

// readInputs reads and validates the edge inputs into er.
func (ec *edgeConfig) readInputs(r *http.Request, er *edgeResult) {
	ja4 := headerLines(r, ec.ja4Header)
	if ec.legacy && len(ja4) > 1 {
		ja4 = ja4[:1]
	}
	er.ja4, _ = edgeInput(er, "edge_ja4", ja4, validJA4)
	er.ja3, _ = edgeInput(er, "edge_ja3", headerLines(r, ec.ja3Header), validJA3)
	var ok bool
	er.client, ok = edgeInput(er, "edge_addr", headerLines(r, ec.clientAddrHeader), parseClientAddr)
	er.addrInvalid = !ok
	er.edgeTLS, _ = edgeInput(er, "edge_tls", headerLines(r, ec.edgeTLSHeader), validEdgeTLS)
}

// headerLines returns the field lines of the named header, nil when name is "".
func headerLines(r *http.Request, name string) []string {
	if name == "" {
		return nil
	}
	return r.Header.Values(name)
}

// edgeInput returns the value of an edge input from its field lines. No line,
// or a single blank one, is an absent input: the zero value and true. Anything
// that fails valid gives the zero value and false, and adds kind to er.errs.
// So does a repeated header: the first line is the one a viewer can supply, so
// no line of it is used.
func edgeInput[T any](er *edgeResult, kind string, lines []string, valid func(string) (T, bool)) (T, bool) {
	var zero T
	if len(lines) == 0 || (len(lines) == 1 && strings.TrimSpace(lines[0]) == "") {
		return zero, true
	}
	if len(lines) == 1 {
		if v, ok := valid(lines[0]); ok {
			return v, true
		}
	}
	er.errs = append(er.errs, kind)
	return zero, false
}

var ja4Form = regexp.MustCompile(`^[tqd][0-9a-z]{2}[di][0-9]{4}[0-9a-z]{2}_[0-9a-f]{12}_[0-9a-f]{12}$`)

// validJA4 returns v trimmed and lowercased, and whether that is a JA4.
func validJA4(v string) (string, bool) {
	v = strings.ToLower(strings.TrimSpace(v))
	if !ja4Form.MatchString(v) {
		return "", false
	}
	return v, true
}

// validJA3 returns v trimmed and lowercased, and whether that is a JA3 hash:
// 32 hex characters.
func validJA3(v string) (string, bool) {
	v = strings.ToLower(strings.TrimSpace(v))
	if len(v) != 32 || strings.Trim(v, "0123456789abcdef") != "" {
		return "", false
	}
	return v, true
}

// parseClientAddr parses "ip:port", "[ipv6]:port" or an unbracketed IPv6
// address followed by ":port". The port is required, from 1 to 65535. The
// address is unmapped; one with a zone is refused.
func parseClientAddr(v string) (netip.AddrPort, bool) {
	v = strings.TrimSpace(v)
	i := strings.LastIndexByte(v, ':')
	if i < 0 {
		return netip.AddrPort{}, false
	}
	host, digits := v[:i], v[i+1:]
	// ParseUint takes ASCII digits only in base 10: no sign, no underscore.
	port, err := strconv.ParseUint(digits, 10, 16)
	if err != nil || port == 0 || len(digits) > 5 {
		return netip.AddrPort{}, false
	}
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	addr, err := netip.ParseAddr(host)
	if err != nil || addr.Zone() != "" {
		return netip.AddrPort{}, false
	}
	return netip.AddrPortFrom(addr.Unmap(), uint16(port)), true
}

// validEdgeTLS returns v unchanged, and whether it is 1 to 128 bytes of
// printable ASCII.
func validEdgeTLS(v string) (string, bool) {
	if len(v) < 1 || len(v) > 128 {
		return "", false
	}
	for i := 0; i < len(v); i++ {
		if v[i] < 0x20 || v[i] > 0x7e {
			return "", false
		}
	}
	return v, true
}

// socketPeer is the TCP peer of the request's connection, unmapped and without
// a zone. It never consults Holder.RemoteAddr, which a PROXY protocol header
// can set: that address is a claim by the peer.
func socketPeer(r *http.Request, h *conn.Holder) netip.AddrPort {
	var peer netip.AddrPort
	if h != nil {
		peer = h.Snapshot().PeerAddr
	}
	if !peer.IsValid() {
		peer = netip.AddrPortFrom(parseHostAddr(r.RemoteAddr), 0)
	}
	if !peer.IsValid() {
		return netip.AddrPort{}
	}
	return netip.AddrPortFrom(peer.Addr().Unmap().WithZone(""), peer.Port())
}

// secretMatches reports whether the request carries exactly one value of the
// secret header and it is an accepted one. Digests are compared in constant
// time and every accepted value is compared, so neither the length nor the
// matching position leaks.
func (ec *edgeConfig) secretMatches(r *http.Request) bool {
	vals := r.Header.Values(ec.secretHeader)
	if len(vals) != 1 {
		return false
	}
	got := sha256.Sum256([]byte(vals[0]))
	match := 0
	for i := range ec.secrets {
		match |= subtle.ConstantTimeCompare(got[:], ec.secrets[i][:])
	}
	return match == 1
}

// order is the sniffed order, or the sorted header names when nothing was
// sniffed, without the names of the strip set.
func (ec *edgeConfig) order(r *http.Request, sniffed []string) httpfp.Order {
	if len(sniffed) == 0 {
		return httpfp.Order{Names: httpfp.SortedNames(r, ec.strip.has), Exact: true}
	}
	names := make([]string, 0, len(sniffed))
	for _, n := range sniffed {
		if !ec.strip.has(n) {
			names = append(names, n)
		}
	}
	return httpfp.Order{Names: names, Exact: true}
}

// stripSet is a set of header names and name prefixes, all lowercase.
type stripSet struct {
	names    map[string]bool
	prefixes []string
}

// newStripSet builds a set from header names. An entry ending in * is a
// prefix match. Empty entries are ignored.
func newStripSet(entries []string) stripSet {
	s := stripSet{names: map[string]bool{}}
	for _, e := range entries {
		e = strings.ToLower(strings.TrimSpace(e))
		if p, ok := strings.CutSuffix(e, "*"); ok {
			s.prefixes = append(s.prefixes, p)
		} else if e != "" {
			s.names[e] = true
		}
	}
	return s
}

// has reports whether name is in the set, ignoring case.
func (s stripSet) has(name string) bool {
	name = strings.ToLower(name)
	if s.names[name] {
		return true
	}
	for _, p := range s.prefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

type edgeKey struct{}

// edge evaluates the edge check once per request, counts it in proxied mode
// and hands the result to the handlers. No request is rejected here.
func (s *server) edge(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		er := s.edgeCfg.evaluate(r, holderFromContext(r.Context()), requestOrder(r))
		if er.proxied {
			edgeRequestsTotal.WithLabelValues(er.label()).Inc()
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), edgeKey{}, er)))
	})
}

// edgeFor returns the result of the edge middleware, or evaluates now, without
// counting, when the request did not pass through route. Call it once per
// request: an evaluation deletes the secret header.
func (s *server) edgeFor(r *http.Request) *edgeResult {
	if er, ok := r.Context().Value(edgeKey{}).(*edgeResult); ok {
		return er
	}
	return s.edgeCfg.evaluate(r, holderFromContext(r.Context()), requestOrder(r))
}

// countEdge counts the edge inputs of a request that failed validation. It
// logs nothing: a caller can force these at will, and an edge header value
// must not reach a log.
func (s *server) countEdge(er *edgeResult) {
	for _, kind := range er.errs {
		parseErrorsTotal.WithLabelValues(kind).Inc()
	}
}
