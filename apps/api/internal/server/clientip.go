package server

import (
	"net"
	"net/http"
	"net/netip"
	"strings"

	"nazr/api/internal/config"
	"nazr/api/internal/conn"
)

// ClientIP returns the client address for r, in one of three states. Outside
// proxied mode it is the connection's address (from PROXY protocol when
// enabled, via the holder) or r.RemoteAddr. In proxied mode, for a request
// that fails a configured edge check, it is the socket peer: neither the
// client-IP header nor a PROXY protocol address is consulted. For any other
// request in proxied mode a valid cfg.ClientAddrHeader wins, and an invalid one
// gives the connection address. Without one the values of cfg.ClientIPHeader
// are walked right to left, skipping addresses inside cfg.TrustedProxies; the
// first untrusted address wins. When every entry is trusted the leftmost is
// used; an unparseable entry stops the walk and the connection address is used.
// The result is unmapped (IPv4-in-IPv6 becomes IPv4) and may be the zero Addr
// when nothing parses. In proxied mode the call removes the secret header from
// r.Header when one is configured.
func ClientIP(r *http.Request, holder *conn.Holder, cfg config.Config) netip.Addr {
	ec := newEdgeConfig(cfg)
	// No sniffed order: it has no part in the address, and requestOrder would
	// consume a queued capture.
	addr, _ := ec.client(r, holder, ec.evaluate(r, holder, nil))
	return addr
}

// client returns the client's address and port under the edge decision er; see
// ClientIP for the address. The port is 0 when it is not known.
func (ec *edgeConfig) client(r *http.Request, h *conn.Holder, er *edgeResult) (netip.Addr, int) {
	if er.untrusted() {
		return er.peer.Addr(), int(er.peer.Port())
	}
	var peer netip.Addr
	port := 0
	if h != nil {
		if ap := h.Snapshot().RemoteAddr; ap.IsValid() {
			peer, port = ap.Addr().Unmap(), int(ap.Port())
		}
	}
	if !peer.IsValid() {
		peer = parseHostAddr(r.RemoteAddr)
	}
	if !er.proxied {
		return peer, port
	}
	if er.client.IsValid() {
		return er.client.Addr(), int(er.client.Port())
	}
	// The socket's port belongs to the proxy, so none is reported from here on.
	if er.addrInvalid {
		return peer, 0
	}
	return ec.walkClientIP(r, peer), 0
}

// walkClientIP walks the client-IP header right to left over the walk list and
// falls back to peer.
func (ec *edgeConfig) walkClientIP(r *http.Request, peer netip.Addr) netip.Addr {
	if ec.clientIPHeader == "" {
		return peer
	}
	var entries []string
	for _, line := range r.Header.Values(ec.clientIPHeader) {
		for _, e := range strings.Split(line, ",") {
			if e = strings.TrimSpace(e); e != "" {
				entries = append(entries, e)
			}
		}
	}
	if len(entries) == 0 {
		return peer
	}
	var last netip.Addr
	for i := len(entries) - 1; i >= 0; i-- {
		a := parseHostAddr(entries[i])
		if !a.IsValid() {
			return peer
		}
		if !inPrefixes(a, ec.walk) {
			return a
		}
		last = a
	}
	return last
}

// parseHostAddr parses "ip", "ip:port" or "[ipv6]:port".
func parseHostAddr(s string) netip.Addr {
	s = strings.TrimSpace(s)
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return ap.Addr().Unmap()
	}
	if host, _, err := net.SplitHostPort(s); err == nil {
		s = host
	}
	s = strings.TrimSuffix(strings.TrimPrefix(s, "["), "]")
	if a, err := netip.ParseAddr(s); err == nil {
		return a.WithZone("").Unmap()
	}
	return netip.Addr{}
}

func parsePrefixes(list []string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(list))
	for _, s := range list {
		s = strings.TrimSpace(s)
		if p, err := netip.ParsePrefix(s); err == nil {
			out = append(out, p.Masked())
		} else if a, err := netip.ParseAddr(s); err == nil {
			out = append(out, netip.PrefixFrom(a, a.BitLen()))
		}
	}
	return out
}

// UnparsedPrefixes returns how many entries of list are neither an address nor
// a prefix. parsePrefixes drops them, so they match nothing.
func UnparsedPrefixes(list []string) int { return len(list) - len(parsePrefixes(list)) }

func inPrefixes(a netip.Addr, ps []netip.Prefix) bool {
	for _, p := range ps {
		if p.Contains(a) {
			return true
		}
	}
	return false
}
