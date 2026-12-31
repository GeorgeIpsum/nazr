package tlsfp

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const capturesDir = "../../testdata/captures"

// readCapture decodes one hex capture file of testdata/captures.
func readCapture(t testing.TB, name string) []byte {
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

// TestRecordedClientHellos parses the ClientHello each real client sent (see
// testdata/captures/README.md) and compares JA4 and the JA3 hash with
// expected.json, which a second implementation produced from the same bytes.
func TestRecordedClientHellos(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(capturesDir, "expected.json"))
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]struct {
		JA4     string `json:"ja4"`
		JA3Hash string `json:"ja3_hash"`
	}
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(capturesDir, "*.hello.hex"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 || len(files) != len(want) {
		t.Fatalf("%d hello captures, %d entries in expected.json", len(files), len(want))
	}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".hello.hex")
		t.Run(name, func(t *testing.T) {
			w, ok := want[name]
			if !ok {
				t.Fatal("no entry in expected.json")
			}
			b := readCapture(t, name+".hello.hex")
			rd := bytes.NewReader(b)
			consumed, hs, err := ReadClientHello(rd)
			if err != nil {
				t.Fatal(err)
			}
			if rd.Len() != 0 || !bytes.Equal(consumed, b) {
				t.Fatalf("consumed %d of %d bytes", len(consumed), len(b))
			}
			ch, err := Parse(hs)
			if err != nil {
				t.Fatal(err)
			}
			r := Fingerprint(ch, 't')
			if r.JA4 != w.JA4 {
				t.Errorf("JA4 %q, want %q", r.JA4, w.JA4)
			}
			if r.JA3Hash != w.JA3Hash {
				t.Errorf("JA3 hash %q, want %q (JA3 %s)", r.JA3Hash, w.JA3Hash, r.JA3)
			}
			// Every client was sent to https://localhost and offered h2.
			if !ch.SNI || !slices.Contains(ch.ALPN, "h2") {
				t.Errorf("SNI %v, ALPN %v", ch.SNI, ch.ALPN)
			}
			if !slices.Contains(ch.SupportedVersions, 0x0304) {
				t.Errorf("supported versions %x lack TLS 1.3", ch.SupportedVersions)
			}
			exts := r.Component()["extensions"].([]string)
			if !slices.IsSorted(exts) || len(exts) == 0 {
				t.Errorf("component extensions %v", exts)
			}
		})
	}
}

// Facts about the recorded hellos that do not come from expected.json.
func TestRecordedClientHelloDetails(t *testing.T) {
	parse := func(name string) *ClientHello {
		_, hs, err := ReadClientHello(bytes.NewReader(readCapture(t, name)))
		if err != nil {
			t.Fatal(err)
		}
		ch, err := Parse(hs)
		if err != nil {
			t.Fatal(err)
		}
		return ch
	}
	// Chromium sends GREASE in ciphers, extensions and groups; the lists keep
	// it and the fingerprint drops it.
	chromium := parse("chromium-161.0.8219.4.hello.hex")
	for what, list := range map[string][]uint16{
		"ciphers": chromium.CipherSuites, "extensions": chromium.Extensions, "groups": chromium.SupportedGroups,
	} {
		if !slices.ContainsFunc(list, IsGrease) {
			t.Errorf("chromium %s hold no GREASE value: %x", what, list)
		}
	}
	if got := Fingerprint(chromium, 't').JA4; !strings.HasPrefix(got, "t13d1516h2_") {
		t.Errorf("chromium JA4 %q: want 15 ciphers and 16 extensions after GREASE", got)
	}
	// Go and Firefox send none.
	for _, name := range []string{"go-1.26.12.hello.hex", "firefox-162.0.1.hello.hex"} {
		ch := parse(name)
		if slices.ContainsFunc(ch.CipherSuites, IsGrease) || slices.ContainsFunc(ch.Extensions, IsGrease) {
			t.Errorf("%s holds a GREASE value", name)
		}
	}
	// undici offers http/1.1 ahead of h2, which JA4 shows as "h1".
	fetch := parse("node-fetch-26.15.1.hello.hex")
	if !slices.Equal(fetch.ALPN, []string{"http/1.1", "h2"}) {
		t.Errorf("node fetch ALPN %v", fetch.ALPN)
	}
}
