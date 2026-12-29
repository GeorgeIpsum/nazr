package config

import (
	"reflect"
	"strings"
	"testing"
)

func mustLoad(t *testing.T, m map[string]string) Config {
	t.Helper()
	c, err := Load(lookupFrom(m))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

var cloudfrontStrip = []string{"x-forwarded-*", "x-amzn-*", "x-amz-cf-id", "via", "cloudfront-*",
	"cloudfront-viewer-ja4-fingerprint", "cloudfront-viewer-ja3-fingerprint", "cloudfront-viewer-header-order",
	"cloudfront-viewer-header-count", "cloudfront-viewer-address", "cloudfront-viewer-tls"}

func TestPresetCloudfront(t *testing.T) {
	// Absent and empty variables take the preset value. Compose produces the empty shape (${VAR:-}).
	c := mustLoad(t, map[string]string{"NAZR_TLS_MODE": "proxied", "NAZR_PROXY_PRESET": "cloudfront",
		"NAZR_JA3_HEADER": "", "NAZR_PROXY_STRIP_HEADERS": " "})
	if c.JA4Header != "CloudFront-Viewer-JA4-Fingerprint" || c.JA3Header != "CloudFront-Viewer-JA3-Fingerprint" ||
		c.HeaderOrderHeader != "CloudFront-Viewer-Header-Order" || c.HeaderCountHeader != "CloudFront-Viewer-Header-Count" ||
		c.ClientAddrHeader != "CloudFront-Viewer-Address" || c.EdgeTLSHeader != "CloudFront-Viewer-TLS" || c.ProxyHashTLS {
		t.Fatalf("preset values: %+v", c)
	}
	if !reflect.DeepEqual(c.ProxyStripHeaders, cloudfrontStrip) {
		t.Fatalf("strip list %v", c.ProxyStripHeaders)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("preset alone must validate: %v", err)
	}
}

func TestPresetDoesNotOverrideSetVariables(t *testing.T) {
	c := mustLoad(t, map[string]string{"NAZR_TLS_MODE": "proxied", "NAZR_PROXY_PRESET": "cloudfront",
		"NAZR_JA4_HEADER": "x-ja4", "NAZR_PROXY_HASH_TLS": "true", "NAZR_PROXY_STRIP_HEADERS": "via, X-Extra-*"})
	if c.JA4Header != "x-ja4" || !c.ProxyHashTLS {
		t.Fatalf("explicit values lost: %q %v", c.JA4Header, c.ProxyHashTLS)
	}
	// An explicit strip list replaces the preset's and does not extend it.
	if !reflect.DeepEqual(c.ProxyStripHeaders, []string{"via", "X-Extra-*"}) {
		t.Fatalf("strip list %v", c.ProxyStripHeaders)
	}
	// A header the operator renamed is in the preset's strip list under its own name.
	c = mustLoad(t, map[string]string{"NAZR_TLS_MODE": "proxied", "NAZR_PROXY_PRESET": "cloudfront", "NAZR_JA4_HEADER": "X-Edge-JA4"})
	if c.ProxyStripHeaders[5] != "x-edge-ja4" || len(c.ProxyStripHeaders) != len(cloudfrontStrip) {
		t.Fatalf("strip list %v", c.ProxyStripHeaders)
	}
}

func TestPresetOnlyInProxiedMode(t *testing.T) {
	for _, mode := range []string{"terminate", "plain", ""} {
		c := mustLoad(t, map[string]string{"NAZR_TLS_MODE": mode, "NAZR_PROXY_PRESET": "cloudfront"})
		if c.JA4Header != "x-ja4" || c.JA3Header != "" || c.HeaderOrderHeader != "" || len(c.ProxyStripHeaders) != 0 || !c.ProxyHashTLS {
			t.Fatalf("mode %q: preset applied: %+v", mode, c)
		}
		if err := c.Validate(); err != nil {
			t.Fatalf("mode %q: a known preset outside proxied mode is ignored, not an error: %v", mode, err)
		}
	}
}

func TestPresetUnknown(t *testing.T) {
	for _, mode := range []string{"proxied", "terminate"} {
		c := mustLoad(t, map[string]string{"NAZR_TLS_MODE": mode, "NAZR_PROXY_PRESET": "nosuchpreset"})
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "NAZR_PROXY_PRESET") {
			t.Fatalf("mode %s: want an error naming NAZR_PROXY_PRESET, got %v", mode, err)
		}
	}
}

func TestEdgeHeaderOff(t *testing.T) {
	for _, v := range []string{"off", "OFF", " Off "} {
		// Without a preset: off disables the JA4 input instead of naming a header called "off".
		if c := mustLoad(t, map[string]string{"NAZR_TLS_MODE": "proxied", "NAZR_JA4_HEADER": v}); c.JA4Header != "" {
			t.Fatalf("%q: JA4Header = %q, want disabled", v, c.JA4Header)
		}
		// Under a preset: off wins over the preset value, and a count header without an order header is harmless.
		c := mustLoad(t, map[string]string{"NAZR_TLS_MODE": "proxied", "NAZR_PROXY_PRESET": "cloudfront",
			"NAZR_HEADER_ORDER_HEADER": v, "NAZR_EDGE_TLS_HEADER": v})
		if c.HeaderOrderHeader != "" || c.EdgeTLSHeader != "" || c.HeaderCountHeader != "CloudFront-Viewer-Header-Count" {
			t.Fatalf("%q: %q %q %q", v, c.HeaderOrderHeader, c.EdgeTLSHeader, c.HeaderCountHeader)
		}
		if err := c.Validate(); err != nil {
			t.Fatalf("%q: %v", v, err)
		}
		// A disabled input is not in the preset's strip list.
		for _, n := range c.ProxyStripHeaders {
			if n == "cloudfront-viewer-header-order" || n == "cloudfront-viewer-tls" || n == "off" {
				t.Fatalf("%q: strip list names a disabled input: %v", v, c.ProxyStripHeaders)
			}
		}
	}
	// An empty value still means the default.
	if c := mustLoad(t, map[string]string{"NAZR_JA4_HEADER": ""}); c.JA4Header != "x-ja4" {
		t.Fatalf("empty JA4 header = %q, want the default", c.JA4Header)
	}
}

// Later code looks a header up by the field and takes an empty field as a
// disabled input, so padding must not survive Load.
func TestEdgeHeaderNamesTrimmed(t *testing.T) {
	keys := []string{"NAZR_PROXY_SECRET_HEADER", "NAZR_JA3_HEADER", "NAZR_HEADER_ORDER_HEADER", "NAZR_HEADER_COUNT_HEADER",
		"NAZR_CLIENT_ADDR_HEADER", "NAZR_EDGE_TLS_HEADER"}
	for raw, want := range map[string]string{" X-Edge-Name ": "X-Edge-Name", " ": ""} {
		for _, k := range keys {
			c := mustLoad(t, map[string]string{"NAZR_TLS_MODE": "proxied", k: raw})
			if got := c.Redacted()[k]; got != want {
				t.Errorf("%s=%q: field %q, want %q", k, raw, got, want)
			}
		}
	}
	// Under a preset a padded name overrides, a blank one takes the preset value and a padded off disables.
	c := mustLoad(t, map[string]string{"NAZR_TLS_MODE": "proxied", "NAZR_PROXY_PRESET": "cloudfront",
		"NAZR_JA3_HEADER": " X-Edge-JA3 ", "NAZR_CLIENT_ADDR_HEADER": " ", "NAZR_EDGE_TLS_HEADER": " off "})
	if c.JA3Header != "X-Edge-JA3" || c.ClientAddrHeader != "CloudFront-Viewer-Address" || c.EdgeTLSHeader != "" {
		t.Errorf("under the preset: %q %q %q", c.JA3Header, c.ClientAddrHeader, c.EdgeTLSHeader)
	}
	// The JA4 field predates the edge settings and keeps its raw value, but is stripped by its real name.
	c = mustLoad(t, map[string]string{"NAZR_TLS_MODE": "proxied", "NAZR_PROXY_PRESET": "cloudfront", "NAZR_JA4_HEADER": " X-Edge-JA4 "})
	if c.JA4Header != " X-Edge-JA4 " || c.ProxyStripHeaders[5] != "x-edge-ja4" {
		t.Errorf("padded JA4 header: field %q, strip list %q", c.JA4Header, c.ProxyStripHeaders)
	}
}
