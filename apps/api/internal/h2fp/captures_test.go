package h2fp

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const capturesDir = "../../testdata/captures"

func readCapture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(capturesDir, name))
	if err != nil {
		t.Fatal(err)
	}
	b, err := hex.DecodeString(strings.Join(strings.Fields(string(raw)), ""))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return b
}

// TestRecordedPrefaces feeds the first HTTP/2 bytes each real client sent
// (see testdata/captures/README.md), up to the end of its first header
// block, and compares the Akamai string with expected.json, which a second
// implementation produced from the same bytes.
func TestRecordedPrefaces(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(capturesDir, "expected.json"))
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]struct {
		H2 string `json:"h2"`
	}
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(capturesDir, "*.h2.hex"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 || len(files) != len(want) {
		t.Fatalf("%d h2 captures, %d entries in expected.json", len(files), len(want))
	}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".h2.hex")
		t.Run(name, func(t *testing.T) {
			w, ok := want[name]
			if !ok || w.H2 == "" {
				t.Fatal("no h2 entry in expected.json")
			}
			data := readCapture(t, name+".h2.hex")

			p := NewParser(65536)
			if !p.Feed(data) {
				t.Fatal("fingerprint phase not done at the end of the first header block")
			}
			if p.Stopped() {
				t.Fatal("parser stopped")
			}
			r, ok := p.Result()
			if !ok {
				t.Fatal("no result")
			}
			if r.Fingerprint != w.H2 {
				t.Errorf("fingerprint %q, want %q", r.Fingerprint, w.H2)
			}
			blocks := p.TakeBlocks()
			if len(blocks) != 1 || blocks[0].Method != "GET" {
				t.Fatalf("blocks %+v, want one GET", blocks)
			}
			if !reflect.DeepEqual(blocks[0].Names, r.HeaderOrder) || !reflect.DeepEqual(blocks[0].Pseudo, r.PseudoHeaderOrder) {
				t.Errorf("first block %+v differs from the result's orders %v %v", blocks[0], r.PseudoHeaderOrder, r.HeaderOrder)
			}
			if got := r.Component()["fingerprint"]; got != w.H2 {
				t.Errorf("component fingerprint %v", got)
			}

			// One byte at a time: done on the last byte, not before, and the
			// same result.
			q := NewParser(65536)
			for i := range data {
				if done := q.Feed(data[i : i+1]); done != (i == len(data)-1) {
					t.Fatalf("done=%v at byte %d of %d", done, i, len(data))
				}
			}
			if rq, _ := q.Result(); !reflect.DeepEqual(rq, r) {
				t.Errorf("byte-wise result %+v, whole %+v", rq, r)
			}
		})
	}
}

// Header name orders of the recorded first requests, decoded by HPACK. They
// are what the `header` component's order comes from. Unlike the Akamai
// strings these were pinned from this parser's own output (decode.py does
// not decode Huffman-coded names), so the test guards against a regression
// and is not an independent check.
func TestRecordedHeaderOrders(t *testing.T) {
	cases := map[string][]string{
		"curl-8.7.1.h2.hex":                    {"user-agent", "accept"},
		"go-1.26.12.h2.hex":                    {"accept-encoding", "user-agent"},
		"node-http2-26.15.1.h2.hex":            {},
		"node-http2-path-first-26.15.1.h2.hex": {},
		"node-fetch-26.15.1.h2.hex":            {"accept", "accept-language", "sec-fetch-mode", "user-agent", "accept-encoding"},
		"chromium-161.0.8219.4.h2.hex":         {"sec-ch-ua", "sec-ch-ua-mobile", "sec-ch-ua-platform", "upgrade-insecure-requests", "user-agent", "accept", "sec-fetch-site", "sec-fetch-mode", "sec-fetch-user", "sec-fetch-dest", "accept-encoding", "priority"},
		"firefox-162.0.1.h2.hex":               {"user-agent", "accept", "accept-language", "accept-encoding", "upgrade-insecure-requests", "sec-fetch-dest", "sec-fetch-mode", "sec-fetch-site", "sec-fetch-user", "priority", "te"},
		"webkit-27.2.h2.hex":                   {"sec-fetch-dest", "user-agent", "accept", "sec-fetch-site", "sec-fetch-mode", "accept-language", "priority", "accept-encoding"},
	}
	for name, want := range cases {
		p := NewParser(65536)
		p.Feed(readCapture(t, name))
		r, ok := p.Result()
		if !ok {
			t.Fatalf("%s: no result", name)
		}
		if !reflect.DeepEqual(r.HeaderOrder, want) {
			t.Errorf("%s: header order %q, want %q", name, r.HeaderOrder, want)
		}
	}
}
