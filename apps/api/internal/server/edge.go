package server

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"net/netip"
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
	ja4Header      string   // "" when disabled
	strip          stripSet // names that never reach the header order
}

func newEdgeConfig(cfg config.Config) *edgeConfig {
	prefixes := parsePrefixes(cfg.TrustedProxies)
	ec := &edgeConfig{
		proxied:        cfg.TLSMode == "proxied",
		checkPeer:      len(cfg.TrustedProxies) > 0,
		peers:          prefixes,
		walk:           prefixes,
		secretHeader:   cfg.ProxySecretHeader,
		clientIPHeader: cfg.ClientIPHeader,
		ja4Header:      cfg.JA4Header,
		strip:          newStripSet([]string{cfg.ProxySecretHeader}),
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
	ja4     string         // the edge JA4 in effect; "" when absent, disabled or not usable
	order   httpfp.Order   // the effective header order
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
	if er.usable() && ec.ja4Header != "" {
		er.ja4 = strings.TrimSpace(r.Header.Get(ec.ja4Header))
	}
	er.order = ec.order(r, sniffed)
	return er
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
