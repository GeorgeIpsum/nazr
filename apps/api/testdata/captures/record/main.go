//lint:file-ignore SA1019 x/net/http2.Server.ServeConn is the only way to serve HTTP/2 on a connection that records the plaintext.

// Command record saves what a TLS client sends first, as the capture files
// in the parent directory: the ClientHello records as they were on the wire
// and the first decrypted HTTP/2 bytes up to the end of the first header
// block. See ../README.md.
//
// It terminates TLS itself with crypto/tls and serves HTTP/2 with
// x/net/http2, and it uses none of nazr's parsers, so a capture does not
// depend on the code it is used to test.
//
//	go run -tags http2legacy ./testdata/captures/record -cert cert.pem -key key.pem -out testdata/captures
//
// A client then requests https://localhost:8453/record/<name>, and the files
// <name>.hello.hex and <name>.h2.hex are written. With -get the command is
// the client instead: it makes one net/http request to the URL and exits.
package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"golang.org/x/net/http2"
)

const (
	maxRaw   = 32 << 10
	maxPlain = 256 << 10
)

// capture is what one connection sent.
type capture struct {
	mu    sync.Mutex
	raw   []byte // bytes read from the socket: TLS records
	plain []byte // bytes read from the TLS connection
}

func (c *capture) add(dst *[]byte, limit int, b []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if n := limit - len(*dst); n > 0 {
		*dst = append(*dst, b[:min(n, len(b))]...)
	}
}

// rawConn records the bytes under TLS.
type rawConn struct {
	net.Conn
	c *capture
}

func (r *rawConn) Read(b []byte) (int, error) {
	n, err := r.Conn.Read(b)
	r.c.add(&r.c.raw, maxRaw, b[:n])
	return n, err
}

// plainConn records the bytes above TLS.
type plainConn struct {
	*tls.Conn
	c *capture
}

func (p *plainConn) Read(b []byte) (int, error) {
	n, err := p.Conn.Read(b)
	p.c.add(&p.c.plain, maxPlain, b[:n])
	return n, err
}

type listener struct {
	net.Listener
	cfg *tls.Config
}

func (l *listener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return tls.Server(&rawConn{Conn: c, c: &capture{}}, l.cfg), nil
}

type ctxKey struct{}

func captureOf(c net.Conn) *capture {
	if tc, ok := c.(*tls.Conn); ok {
		if rc, ok := tc.NetConn().(*rawConn); ok {
			return rc.c
		}
	}
	return nil
}

// helloRecords returns the leading TLS handshake records of raw that carry
// one whole ClientHello message.
func helloRecords(raw []byte) ([]byte, error) {
	var hs []byte
	for off := 0; off+5 <= len(raw); {
		if raw[off] != 0x16 {
			return nil, fmt.Errorf("record type 0x%02x before the ClientHello was complete", raw[off])
		}
		n := int(raw[off+3])<<8 | int(raw[off+4])
		if off+5+n > len(raw) {
			break
		}
		hs = append(hs, raw[off+5:off+5+n]...)
		off += 5 + n
		if len(hs) >= 4 {
			if hs[0] != 1 {
				return nil, fmt.Errorf("handshake type %d, not a ClientHello", hs[0])
			}
			if len(hs) >= 4+(int(hs[1])<<16|int(hs[2])<<8|int(hs[3])) {
				return raw[:off], nil
			}
		}
	}
	return nil, errors.New("incomplete ClientHello")
}

// firstBlock returns plain up to the end of the first header block: the
// preface and every frame through the HEADERS or CONTINUATION frame that
// carries END_HEADERS.
func firstBlock(plain []byte) ([]byte, error) {
	if !bytes.HasPrefix(plain, []byte(http2.ClientPreface)) {
		return nil, errors.New("no HTTP/2 client preface")
	}
	inBlock := false
	for off := len(http2.ClientPreface); off+9 <= len(plain); {
		n := int(plain[off])<<16 | int(plain[off+1])<<8 | int(plain[off+2])
		typ, flags := plain[off+3], plain[off+4]
		if off+9+n > len(plain) {
			break
		}
		off += 9 + n
		if typ == 0x1 || (inBlock && typ == 0x9) {
			inBlock = true
			if flags&0x4 != 0 {
				return plain[:off], nil
			}
		}
	}
	return nil, errors.New("no complete header block")
}

// hexLines renders b as lowercase hex, 32 bytes to a line.
func hexLines(b []byte) []byte {
	var out bytes.Buffer
	for len(b) > 0 {
		n := min(32, len(b))
		out.WriteString(hex.EncodeToString(b[:n]))
		out.WriteByte('\n')
		b = b[n:]
	}
	return out.Bytes()
}

var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{0,63}$`)

func handler(outDir string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, ok := strings.CutPrefix(r.URL.Path, "/record/")
		c, _ := r.Context().Value(ctxKey{}).(*capture)
		if !ok || !nameRE.MatchString(name) || c == nil {
			http.NotFound(w, r)
			return
		}
		c.mu.Lock()
		raw, plain := bytes.Clone(c.raw), bytes.Clone(c.plain)
		c.mu.Unlock()
		res := map[string]any{"name": name, "proto": r.Proto, "user_agent": r.UserAgent()}
		hello, err := helloRecords(raw)
		if err != nil {
			http.Error(w, "hello: "+err.Error(), http.StatusInternalServerError)
			return
		}
		if err := os.WriteFile(filepath.Join(outDir, name+".hello.hex"), hexLines(hello), 0o644); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		res["hello_bytes"] = len(hello)
		if r.ProtoMajor == 2 {
			h2, err := firstBlock(plain)
			if err != nil {
				http.Error(w, "h2: "+err.Error(), http.StatusInternalServerError)
				return
			}
			if err := os.WriteFile(filepath.Join(outDir, name+".h2.hex"), hexLines(h2), 0o644); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			res["h2_bytes"] = len(h2)
		}
		log.Printf("recorded %v", res)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(res)
	})
}

func serve(addr, certFile, keyFile, outDir string) error {
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return err
	}
	tcp, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler: handler(outDir),
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			return context.WithValue(ctx, ctxKey{}, captureOf(c))
		},
	}
	h2srv := &http2.Server{}
	if err := http2.ConfigureServer(srv, h2srv); err != nil {
		return err
	}
	srv.TLSNextProto["h2"] = func(hs *http.Server, tc *tls.Conn, h http.Handler) {
		c := captureOf(tc)
		h2srv.ServeConn(&plainConn{Conn: tc, c: c}, &http2.ServeConnOpts{
			Context: context.WithValue(context.Background(), ctxKey{}, c), BaseConfig: hs, Handler: h,
		})
	}
	// Session tickets are off, as in nazr, so every hello is a full one.
	cfg := &tls.Config{
		Certificates:           []tls.Certificate{cert},
		NextProtos:             []string{"h2", "http/1.1"},
		SessionTicketsDisabled: true,
	}
	log.Printf("recording on https://%s/record/<name> into %s", tcp.Addr(), outDir)
	return srv.Serve(&listener{Listener: tcp, cfg: cfg})
}

// get makes one request with Go's net/http client, HTTP/2 when offered.
func get(url string) error {
	c := &http.Client{Transport: &http.Transport{
		ForceAttemptHTTP2: true,
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, // the recorder's certificate is self-signed
	}}
	resp, err := c.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	fmt.Printf("%s %s\n%s", resp.Proto, resp.Status, body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("status %s", resp.Status)
	}
	return nil
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8453", "listen address")
	certFile := flag.String("cert", "", "certificate file (PEM)")
	keyFile := flag.String("key", "", "key file (PEM)")
	outDir := flag.String("out", ".", "directory for the capture files")
	getURL := flag.String("get", "", "make one net/http request to this URL and exit")
	flag.Parse()
	var err error
	if *getURL != "" {
		err = get(*getURL)
	} else {
		err = serve(*addr, *certFile, *keyFile, *outDir)
	}
	if err != nil {
		log.Fatal(err)
	}
}
