package conn

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/net/http2"
	"golang.org/x/net/http2/hpack"
	"nazr/api/internal/h2fp"
)

// The fuzz targets below cover the three parsers in this package that read
// bytes straight from a peer: the PROXY protocol v2 header, the plain-mode
// HTTP/1.1 head sniffer and the HTTP/2 tee. Their seeds run as ordinary
// tests under `go test`. To fuzz one:
//
//	go test -tags http2legacy -run '^$' -fuzz '^FuzzH2Tee$' -fuzztime 60s ./internal/conn

// chunks cuts data into pieces whose lengths come from sizes (each byte is a
// length minus one), cycling. With no sizes the data is one piece.
func chunks(data, sizes []byte) [][]byte {
	if len(sizes) == 0 {
		return [][]byte{data}
	}
	var out [][]byte
	for i := 0; len(data) > 0; i++ {
		n := min(int(sizes[i%len(sizes)])+1, len(data))
		out = append(out, data[:n])
		data = data[n:]
	}
	return out
}

func orderStrings(h *Holder) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, 0, len(h.orders))
	for _, e := range h.orders {
		out = append(out, e.method+" "+strings.Join(e.names, ","))
	}
	return out
}

func h2String(h *Holder) string {
	v := h.Snapshot()
	switch {
	case v.H2 != nil:
		return v.H2.Fingerprint + " " + strings.Join(v.H2.HeaderOrder, ",")
	case v.H2Error != nil:
		return "error: " + v.H2Error.Error()
	}
	return ""
}

func FuzzProxyV2(f *testing.F) {
	v4 := proxyV2Header(netip.MustParseAddrPort("203.0.113.9:4444"), netip.MustParseAddrPort("192.0.2.1:443"))
	f.Add(v4)
	f.Add(append(slices.Clone(v4), "GET / HTTP/1.1\r\n\r\n"...))
	f.Add(v4[:len(v4)-1])
	// PROXY, TCP over IPv6, with one TLV after the addresses.
	v6 := append(slices.Clone(proxyV2Sig), 0x21, 0x21)
	v6 = binary.BigEndian.AppendUint16(v6, 36+4)
	src, dst := netip.MustParseAddr("2001:db8::9").As16(), netip.MustParseAddr("2001:db8::1").As16()
	v6 = append(v6, src[:]...)
	v6 = append(v6, dst[:]...)
	v6 = binary.BigEndian.AppendUint16(v6, 4444)
	v6 = binary.BigEndian.AppendUint16(v6, 443)
	v6 = append(v6, 0x04, 0x00, 0x01, 0x00) // PP2_TYPE_NOOP, one byte
	f.Add(v6)
	// LOCAL (a health check), UNSPEC with no body.
	f.Add(append(slices.Clone(proxyV2Sig), 0x20, 0x00, 0x00, 0x00))
	// A length over maxProxyV2Body.
	f.Add(append(slices.Clone(proxyV2Sig), 0x21, 0x11, 0xff, 0xff))
	// The bound itself, with the whole body present: a body of exactly
	// maxProxyV2Body is read, and one byte more is refused at the 16-byte
	// header without being read.
	for _, n := range []int{maxProxyV2Body, maxProxyV2Body + 1} {
		atBound := append(slices.Clone(proxyV2Sig), 0x21, 0x11)
		atBound = binary.BigEndian.AppendUint16(atBound, uint16(n))
		f.Add(append(atBound, make([]byte, n)...))
	}
	f.Add([]byte("PROXY TCP4 203.0.113.9 192.0.2.1 4444 443\r\n")) // v1 is not accepted
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, b []byte) {
		r := bytes.NewReader(b)
		ap, err := readProxyV2(r)
		read := len(b) - r.Len()
		if read > 16+maxProxyV2Body {
			t.Fatalf("read %d bytes, over the %d bound", read, 16+maxProxyV2Body)
		}
		if err != nil {
			if !errors.Is(err, ErrBadProxyHeader) {
				t.Fatalf("error %v is not ErrBadProxyHeader", err)
			}
			if ap.IsValid() {
				t.Fatalf("address %v returned with an error", ap)
			}
			return
		}
		// A header that was accepted is the signature, version 2, and exactly
		// the body its length field names: nothing after it is consumed.
		if !bytes.HasPrefix(b, proxyV2Sig) || b[12]>>4 != 2 {
			t.Fatalf("accepted a header without the v2 signature: %x", b[:min(len(b), 16)])
		}
		if want := 16 + int(binary.BigEndian.Uint16(b[14:])); read != want {
			t.Fatalf("read %d bytes, header is %d", read, want)
		}
		if ap.IsValid() {
			if b[12]&0x0f != 1 {
				t.Fatalf("address %v from a non-PROXY command", ap)
			}
			if ap.Addr().Is4In6() {
				t.Fatalf("address %v is not unmapped", ap)
			}
		}
	})
}

// sniffAll feeds data to a fresh sniffer piece by piece, as rawConn.Read
// does, checking the buffer bound after every piece. It returns the holder
// and whether an h2c parser stopped on an error.
func sniffAll(t *testing.T, data, sizes []byte) (h *Holder, h2Stopped bool) {
	t.Helper()
	h = &Holder{captureH2: true, h2Limit: defaultH2Limit}
	s := newSniffer(h)
	for _, c := range chunks(data, sizes) {
		done := s.feed(c)
		if len(s.buf) >= maxH1Head {
			t.Fatalf("sniffer holds %d bytes, bound is %d", len(s.buf), maxH1Head)
		}
		if n := len(orderStrings(h)); n > maxOrders {
			t.Fatalf("%d queued orders, cap is %d", n, maxOrders)
		}
		if done {
			break // rawConn drops the sniffer here
		}
	}
	return h, s.h2 != nil && s.h2.Stopped()
}

func FuzzH1Sniff(f *testing.F) {
	// The request heads of order_test.go and conn_test.go.
	for _, s := range []string{
		"OPTIONS /thumbmark HTTP/1.1\r\nHost: x\r\nOrigin: https://a\r\nAccess-Control-Request-Method: POST\r\n\r\n",
		"POST /thumbmark HTTP/1.1\r\nHost: x\r\nX-Api-Key: k\r\nContent-Type: text/plain\r\nContent-Length: 5\r\nOrigin: https://a\r\n\r\nhello" +
			"\r\nGET / HTTP/1.1\r\nUser-Agent: z\r\nHost: x\r\nCookie: a=1\r\nCookie: b=2\r\n\r\n",
		"POST / HTTP/1.1\r\nHost: x\r\nX-One: 1\r\nContent-Length: 3\r\n\r\nabc" +
			"GET / HTTP/1.1\r\nX-Two: 2\r\nHost: x\r\n\r\n",
		"POST / HTTP/1.1\r\nHost: x\r\nTransfer-Encoding: chunked\r\nX-A: 1\r\n\r\n3\r\nabc\r\n0\r\n\r\n" +
			"GET / HTTP/1.1\r\nHost: x\r\nX-B: 1\r\n\r\n",
		"GET / HTTP/1.1\r\nHost: a\r\nX-Folded: a\r\n b\r\nUser-Agent: z\r\n\r\n",
		"CONNECT x:443 HTTP/1.1\r\nHost: x\r\n\r\n",
		"GET / HTTP/1.1\r\nHost: x\r\nContent-Length: 1\r\nContent-Length: 2\r\n\r\n",
		"GET / HTTP/1.1\r\nHost: x\r\nUpgrade: websocket\r\n\r\n",
		"PRI * HTTP/1.1\r\nHost: x\r\n\r\n",            // shares a prefix with the h2c preface
		"\x16\x03\x01\x02\x00\x01\x00\x01\xfc\x03\x03", // TLS on a plain listener
		"",
	} {
		f.Add([]byte(s), []byte{})
		f.Add([]byte(s), []byte{0})
		f.Add([]byte(s), []byte{6, 0, 30})
	}
	f.Add([]byte("GET / HTTP/1.1\r\nX-Long: "+strings.Repeat("a", maxH1Head)+"\r\n\r\n"), []byte{255})
	// More keep-alive requests than the holder queues orders for.
	f.Add([]byte(strings.Repeat("GET / HTTP/1.1\r\nHost: x\r\n\r\n", maxOrders+6)), []byte{40})
	// h2c prior knowledge: the sniffer hands the connection to the h2 parser.
	for _, c := range h2Seeds(f) {
		f.Add(append([]byte(http2.ClientPreface), c...), []byte{})
		f.Add(append([]byte(http2.ClientPreface), c...), []byte{4})
	}

	f.Fuzz(func(t *testing.T, data, sizes []byte) {
		whole, wholeStopped := sniffAll(t, data, nil)
		split, splitStopped := sniffAll(t, data, sizes)
		// What the sniffer reports must not depend on how the bytes were
		// cut into reads.
		if a, b := h2String(whole), h2String(split); a != b {
			t.Fatalf("h2 result depends on the read sizes:\n one read: %q\n    split: %q", a, b)
		}
		if wholeStopped != splitStopped {
			t.Fatalf("h2 parser stopped=%v in one read, %v split", wholeStopped, splitStopped)
		}
		if wholeStopped {
			// A parser that stops drops the blocks it had not yet handed
			// over, so the count before an error depends on the reads.
			return
		}
		if a, b := orderStrings(whole), orderStrings(split); !slices.Equal(a, b) {
			t.Fatalf("header orders depend on the read sizes:\n one read: %q\n    split: %q", a, b)
		}
	})
}

// h2Seeds returns client byte streams without the connection preface: two
// built here in the shape of the h2fp tests, and the recorded captures in
// testdata/captures.
func h2Seeds(f *testing.F) [][]byte {
	f.Helper()
	var out [][]byte
	must := func(err error) {
		if err != nil {
			f.Fatal(err)
		}
	}
	var hb bytes.Buffer
	enc := hpack.NewEncoder(&hb)
	block := func(kv ...string) []byte {
		hb.Reset()
		for i := 0; i < len(kv); i += 2 {
			must(enc.WriteField(hpack.HeaderField{Name: kv[i], Value: kv[i+1]}))
		}
		return slices.Clone(hb.Bytes())
	}

	// SETTINGS, WINDOW_UPDATE, PRIORITY, then two requests on one HPACK
	// table with a DATA frame between them.
	var a bytes.Buffer
	fr := http2.NewFramer(&a, nil)
	must(fr.WriteSettings(http2.Setting{ID: 1, Val: 65536}, http2.Setting{ID: 2, Val: 0},
		http2.Setting{ID: 4, Val: 6291456}, http2.Setting{ID: 6, Val: 262144}))
	must(fr.WriteWindowUpdate(0, 15663105))
	must(fr.WritePriority(3, http2.PriorityParam{StreamDep: 0, Weight: 200}))
	must(fr.WriteHeaders(http2.HeadersFrameParam{StreamID: 1, EndHeaders: true, EndStream: true,
		BlockFragment: block(":method", "OPTIONS", ":authority", "x.test", ":scheme", "https", ":path", "/thumbmark",
			"origin", "https://a.test", "user-agent", "UA/1")}))
	must(fr.WriteHeaders(http2.HeadersFrameParam{StreamID: 3, EndHeaders: true,
		BlockFragment: block(":method", "POST", ":authority", "x.test", ":scheme", "https", ":path", "/thumbmark",
			"content-type", "text/plain", "origin", "https://a.test", "user-agent", "UA/1")}))
	must(fr.WriteData(3, true, []byte("hello")))
	out = append(out, slices.Clone(a.Bytes()))

	// A header block split over HEADERS and two CONTINUATION frames.
	var b bytes.Buffer
	fr = http2.NewFramer(&b, nil)
	must(fr.WriteSettings(http2.Setting{ID: 3, Val: 100}))
	enc = hpack.NewEncoder(&hb)
	frag := block(":method", "GET", ":path", "/", ":scheme", "https", ":authority", "x.test", "accept", "*/*", "x-a", "1")
	must(fr.WriteHeaders(http2.HeadersFrameParam{StreamID: 1, EndStream: true, BlockFragment: frag[:3]}))
	must(fr.WriteContinuation(1, false, frag[3:7]))
	must(fr.WriteContinuation(1, true, frag[7:]))
	out = append(out, slices.Clone(b.Bytes()))

	files, err := filepath.Glob(filepath.Join("..", "..", "testdata", "captures", "*.h2.hex"))
	must(err)
	for _, name := range files {
		raw, err := os.ReadFile(name)
		must(err)
		c, err := hex.DecodeString(strings.Join(strings.Fields(string(raw)), ""))
		must(err)
		out = append(out, bytes.TrimPrefix(c, []byte(http2.ClientPreface)))
	}
	return out
}

// teeAll feeds the preface and data through feedH2, the function both the
// TLS tee (h2Conn.Read) and the h2c sniffer call, piece by piece.
func teeAll(t *testing.T, data, sizes []byte, limit int) (h *Holder, stopped bool) {
	t.Helper()
	h = &Holder{captureH2: true, h2Limit: limit}
	p := h2fp.NewParserSize(limit, h2fp.DefaultHeaderTableSize)
	reported := false
	for _, c := range chunks(append([]byte(http2.ClientPreface), data...), sizes) {
		done := feedH2(p, h, &reported, c)
		if n := len(orderStrings(h)); n > maxOrders {
			t.Fatalf("%d queued orders, cap is %d", n, maxOrders)
		}
		if done != p.Stopped() {
			t.Fatalf("feedH2 = %v, parser stopped = %v", done, p.Stopped())
		}
		if done {
			break // h2Conn drops the parser here
		}
	}
	if !reported {
		finishH2(p, h) // what h2Conn.Read does when the connection ends first
	}
	return h, p.Stopped()
}

func FuzzH2Tee(f *testing.F) {
	for _, c := range h2Seeds(f) {
		f.Add(c, []byte{}, uint16(0))
		f.Add(c, []byte{0}, uint16(0))
		f.Add(c, []byte{8, 2, 40}, uint16(60))
		f.Add(c[:len(c)/2], []byte{3}, uint16(0))
	}
	// A frame header claiming the largest length, with no payload.
	f.Add([]byte{0xff, 0xff, 0xff, 0x01, 0x04, 0, 0, 0, 1}, []byte{}, uint16(0))
	f.Add([]byte{}, []byte{}, uint16(0))

	f.Fuzz(func(t *testing.T, data, sizes []byte, limit uint16) {
		// limit 0 is the server's 64 KiB; a small one moves the end of the
		// fingerprint phase into the middle of the input.
		lim := defaultH2Limit
		if limit > 0 {
			lim = int(limit)
		}
		whole, wholeStopped := teeAll(t, data, nil, lim)
		split, splitStopped := teeAll(t, data, sizes, lim)
		if a, b := h2String(whole), h2String(split); a != b {
			t.Fatalf("h2 result depends on the read sizes:\n one read: %q\n    split: %q", a, b)
		}
		if wholeStopped != splitStopped {
			t.Fatalf("parser stopped=%v in one read, %v split", wholeStopped, splitStopped)
		}
		if v := whole.Snapshot(); v.H2 != nil {
			// The component is what goes into the thumbmark hash: it must
			// render for whatever the parser accepted.
			if fp, _ := v.H2.Component()["fingerprint"].(string); fp != v.H2.Fingerprint {
				t.Fatalf("component fingerprint %q, result %q", fp, v.H2.Fingerprint)
			}
		}
		if wholeStopped {
			return // see FuzzH1Sniff: undelivered blocks are dropped on stop
		}
		if a, b := orderStrings(whole), orderStrings(split); !slices.Equal(a, b) {
			t.Fatalf("header orders depend on the read sizes:\n one read: %q\n    split: %q", a, b)
		}
	})
}
