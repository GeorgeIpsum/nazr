package config

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func lookupFrom(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

func TestLoadDefaults(t *testing.T) {
	c, err := Load(lookupFrom(nil))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"ListenAddr": ":443", "HTTPAddr": ":80", "MetricsAddr": "127.0.0.1:9090",
		"TLSMode": "terminate", "JA4Header": "x-ja4", "ClientIPHeader": "x-forwarded-for",
		"DefaultRateLimit": 600, "BodyLimit": 262144, "DataDir": "/data",
		"AutoMigrate": true, "LogLevel": "info", "LogFormat": "json",
		"MaxMindEditions":    []string{"GeoLite2-City", "GeoLite2-ASN"},
		"VisitorMatchWindow": 720 * time.Hour, "StoreIP": "raw", "StoreComponents": false,
		"EventRetention": 2160 * time.Hour, "UAJA4MinObservations": 20,
		"CollectSampleRate": 0.01, "CORSOrigins": []string{"*"},
		"ProxyHashTLS": true, "ProxyPreset": "", "ProxySecretHeader": "",
	}
	v := reflect.ValueOf(c)
	for f, w := range want {
		if got := v.FieldByName(f).Interface(); !reflect.DeepEqual(got, w) {
			t.Errorf("%s = %#v, want %#v", f, got, w)
		}
	}
	if len(c.ProxySecret) != 0 || len(c.ProxyStripHeaders) != 0 {
		t.Errorf("ProxySecret = %q, ProxyStripHeaders = %q, want both empty", c.ProxySecret, c.ProxyStripHeaders)
	}
	if err := c.Validate(); err != nil {
		t.Errorf("defaults should validate: %v", err)
	}
}

func TestLoadParsesDurationsAndLists(t *testing.T) {
	c, err := Load(lookupFrom(map[string]string{
		"NAZR_EVENT_RETENTION":         "24h",
		"NAZR_MAXMIND_EDITIONS":        "GeoLite2-ASN",
		"NAZR_TRUSTED_PROXIES":         "10.0.0.0/8, 192.168.0.0/16",
		"NAZR_UA_JA4_MIN_OBSERVATIONS": "5",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.EventRetention != 24*time.Hour {
		t.Errorf("EventRetention = %v", c.EventRetention)
	}
	if !reflect.DeepEqual(c.MaxMindEditions, []string{"GeoLite2-ASN"}) {
		t.Errorf("MaxMindEditions = %#v", c.MaxMindEditions)
	}
	if !reflect.DeepEqual(c.TrustedProxies, []string{"10.0.0.0/8", "192.168.0.0/16"}) {
		t.Errorf("TrustedProxies = %#v", c.TrustedProxies)
	}
	if c.UAJA4MinObservations != 5 {
		t.Errorf("UAJA4MinObservations = %d", c.UAJA4MinObservations)
	}
}

func TestLoadIgnoresProcessEnv(t *testing.T) {
	t.Setenv("NAZR_LOG_LEVEL", "debug")
	c, err := Load(lookupFrom(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.LogLevel != "info" {
		t.Errorf("process env leaked: %q", c.LogLevel)
	}
}

func TestValidateRejectsACMEWithInlinePEM(t *testing.T) {
	c, err := Load(lookupFrom(map[string]string{
		"NAZR_ACME_DOMAINS": "a.example.com",
		"NAZR_TLS_CERT_PEM": "cert",
		"NAZR_TLS_KEY_PEM":  "key",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "NAZR_ACME_DOMAINS") {
		t.Fatalf("want ACME error naming variable, got %v", err)
	}
}

func TestValidateRejectsUnknownTLSMode(t *testing.T) {
	c, err := Load(lookupFrom(map[string]string{"NAZR_TLS_MODE": "bogus"}))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "NAZR_TLS_MODE") {
		t.Fatalf("want TLS mode error naming variable, got %v", err)
	}
}

func TestValidateOtherRules(t *testing.T) {
	for k, v := range map[string]string{
		"NAZR_STORE_IP":            "plain",
		"NAZR_COLLECT_SAMPLE_RATE": "1.5",
		"NAZR_BODY_LIMIT":          "0",
	} {
		c, err := Load(lookupFrom(map[string]string{k: v}))
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), k) {
			t.Errorf("%s=%s: want error naming variable, got %v", k, v, err)
		}
	}
}

func TestRedactedHidesSecrets(t *testing.T) {
	secrets := map[string]string{
		"NAZR_DATABASE_URL": "postgres://u:p@h/db", "NAZR_REDIS_URL": "redis://:p@h",
		"NAZR_TLS_KEY_PEM": "KEY", "NAZR_MAXMIND_LICENSE_KEY": "lic",
		"NAZR_ADMIN_TOKEN": "tok", "NAZR_IP_HASH_SALT": "salt", "NAZR_JA4DB_TOKEN": "ja4tok",
		"NAZR_PROXY_SECRET": "edge-edge-edge-edge-1,edge-edge-edge-edge-2",
	}
	in := map[string]string{"NAZR_LOG_LEVEL": "debug"}
	for k, v := range secrets {
		in[k] = v
	}
	c, err := Load(lookupFrom(in))
	if err != nil {
		t.Fatal(err)
	}
	r := c.Redacted()
	for k := range secrets {
		if r[k] != "<redacted>" {
			t.Errorf("%s = %q, want redacted", k, r[k])
		}
	}
	if r["NAZR_LOG_LEVEL"] != "debug" {
		t.Errorf("LOG_LEVEL = %q", r["NAZR_LOG_LEVEL"])
	}
	// Unset secrets stay empty rather than claiming to be redacted.
	c2, _ := Load(lookupFrom(nil))
	if got := c2.Redacted()["NAZR_ADMIN_TOKEN"]; got != "" {
		t.Errorf("unset secret = %q, want empty", got)
	}
}

func TestValidateRejectsHalfSetCertPairs(t *testing.T) {
	for _, tc := range []struct {
		env  map[string]string
		want []string
	}{
		{map[string]string{"NAZR_TLS_CERT_PEM": "cert"}, []string{"NAZR_TLS_CERT_PEM", "NAZR_TLS_KEY_PEM", "both or neither"}},
		{map[string]string{"NAZR_TLS_KEY_PEM": "key"}, []string{"NAZR_TLS_CERT_PEM", "NAZR_TLS_KEY_PEM"}},
		{map[string]string{"NAZR_TLS_CERT_FILE": "/c.pem"}, []string{"NAZR_TLS_CERT_FILE", "NAZR_TLS_KEY_FILE", "both or neither"}},
		{map[string]string{"NAZR_TLS_KEY_FILE": "/k.pem"}, []string{"NAZR_TLS_CERT_FILE", "NAZR_TLS_KEY_FILE"}},
	} {
		c, err := Load(lookupFrom(tc.env))
		if err != nil {
			t.Fatal(err)
		}
		err = c.Validate()
		for _, w := range tc.want {
			if err == nil || !strings.Contains(err.Error(), w) {
				t.Errorf("%v: want error containing %q, got %v", tc.env, w, err)
			}
		}
	}
	c, _ := Load(lookupFrom(map[string]string{"NAZR_TLS_CERT_FILE": "/c.pem", "NAZR_TLS_KEY_FILE": "/k.pem"}))
	if err := c.Validate(); err != nil {
		t.Fatalf("full file pair rejected: %v", err)
	}
}

func TestACMEDirDefaultsUnderDataDir(t *testing.T) {
	c, _ := Load(lookupFrom(map[string]string{"NAZR_ACME_DOMAINS": "a.example.com", "NAZR_DATA_DIR": "/srv/nazr"}))
	if c.ACMEDir != "/srv/nazr/acme" {
		t.Fatalf("ACMEDir = %q", c.ACMEDir)
	}
	c, _ = Load(lookupFrom(map[string]string{"NAZR_ACME_DOMAINS": "a.example.com", "NAZR_ACME_DIR": "/x"}))
	if c.ACMEDir != "/x" {
		t.Fatalf("explicit ACMEDir overridden: %q", c.ACMEDir)
	}
	c, _ = Load(lookupFrom(nil))
	if c.ACMEDir != "" {
		t.Fatalf("ACMEDir set without ACME: %q", c.ACMEDir)
	}
}

// The env library treats an empty value as unset, so the listener defaults
// can only be disabled with the "off" sentinel.
func TestHTTPAddrOff(t *testing.T) {
	for _, v := range []string{"off", "OFF", " Off "} {
		c, err := Load(lookupFrom(map[string]string{"NAZR_HTTP_ADDR": v, "NAZR_METRICS_ADDR": v}))
		if err != nil {
			t.Fatal(err)
		}
		if c.HTTPAddr != "" || c.MetricsAddr != "" {
			t.Errorf("%q: HTTPAddr = %q, MetricsAddr = %q, want both disabled", v, c.HTTPAddr, c.MetricsAddr)
		}
		if err := c.Validate(); err != nil {
			t.Errorf("NAZR_HTTP_ADDR=%q: %v", v, err)
		}
	}
	c, err := Load(lookupFrom(map[string]string{"NAZR_HTTP_ADDR": "", "NAZR_METRICS_ADDR": ""}))
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTPAddr != ":80" || c.MetricsAddr != "127.0.0.1:9090" {
		t.Errorf("empty values = %q, %q, want the defaults", c.HTTPAddr, c.MetricsAddr)
	}
}

func TestWidgetChallengeConfig(t *testing.T) {
	c, err := Load(lookupFrom(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.PowBits != 18 || c.WidgetTokenTTL != 5*time.Minute || c.WidgetIssuer != "" || c.WidgetPassMaxDanger != 2 {
		t.Errorf("defaults = %d %v %q %d", c.PowBits, c.WidgetTokenTTL, c.WidgetIssuer, c.WidgetPassMaxDanger)
	}
	r := c.Redacted()
	for k, want := range map[string]string{
		"NAZR_POW_BITS": "18", "NAZR_WIDGET_TOKEN_TTL": "5m0s", "NAZR_WIDGET_ISSUER": "", "NAZR_WIDGET_PASS_MAX_DANGER": "2",
	} {
		if got, ok := r[k]; !ok || got != want {
			t.Errorf("Redacted[%s] = %q (present %v), want %q", k, got, ok, want)
		}
	}
	for _, tc := range []struct{ name, val string }{
		{"NAZR_POW_BITS", "33"}, {"NAZR_POW_BITS", "-1"},
		{"NAZR_WIDGET_PASS_MAX_DANGER", "6"}, {"NAZR_WIDGET_PASS_MAX_DANGER", "-1"},
		{"NAZR_WIDGET_TOKEN_TTL", "0"}, {"NAZR_WIDGET_TOKEN_TTL", "-1m"}, {"NAZR_WIDGET_TOKEN_TTL", "2h"},
		{"NAZR_WIDGET_TOKEN_TTL", "1h0m1s"},
	} {
		c, err := Load(lookupFrom(map[string]string{tc.name: tc.val}))
		if err != nil {
			t.Fatalf("%s=%s load: %v", tc.name, tc.val, err)
		}
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), tc.name) {
			t.Errorf("%s=%s: Validate = %v, want error naming the variable", tc.name, tc.val, err)
		}
	}
	for _, ok := range []map[string]string{{"NAZR_POW_BITS": "0"}, {"NAZR_POW_BITS": "32", "NAZR_WIDGET_INTERACTIVE_EXTRA_BITS": "0"}, {"NAZR_WIDGET_PASS_MAX_DANGER": "5"},
		{"NAZR_WIDGET_TOKEN_TTL": "1h"}} {
		c, _ := Load(lookupFrom(ok))
		if err := c.Validate(); err != nil {
			t.Errorf("%v should validate: %v", ok, err)
		}
	}
}

func TestWidgetInteractiveConfig(t *testing.T) {
	c, err := Load(lookupFrom(nil))
	if err != nil {
		t.Fatal(err)
	}
	if !c.WidgetInteractive || c.WidgetInteractiveExtraBits != 4 {
		t.Errorf("defaults = %v %d, want true 4", c.WidgetInteractive, c.WidgetInteractiveExtraBits)
	}
	r := c.Redacted()
	for k, want := range map[string]string{"NAZR_WIDGET_INTERACTIVE": "true", "NAZR_WIDGET_INTERACTIVE_EXTRA_BITS": "4"} {
		if got, ok := r[k]; !ok || got != want {
			t.Errorf("Redacted[%s] = %q (present %v), want %q", k, got, ok, want)
		}
	}
	c, err = Load(lookupFrom(map[string]string{"NAZR_WIDGET_INTERACTIVE": "false"}))
	if err != nil || c.WidgetInteractive {
		t.Errorf("NAZR_WIDGET_INTERACTIVE=false: %v, %v", c.WidgetInteractive, err)
	}
	for _, env := range []map[string]string{
		{"NAZR_WIDGET_INTERACTIVE_EXTRA_BITS": "-1"},
		{"NAZR_WIDGET_INTERACTIVE": "false", "NAZR_WIDGET_INTERACTIVE_EXTRA_BITS": "-1"},
		{"NAZR_POW_BITS": "30", "NAZR_WIDGET_INTERACTIVE_EXTRA_BITS": "4"},
		{"NAZR_POW_BITS": "30", "NAZR_WIDGET_INTERACTIVE": "true"},
	} {
		c, err := Load(lookupFrom(env))
		if err != nil {
			t.Fatalf("%v load: %v", env, err)
		}
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "NAZR_WIDGET_INTERACTIVE_EXTRA_BITS") {
			t.Errorf("%v: Validate = %v, want error naming the variable", env, err)
		}
	}
	c, _ = Load(lookupFrom(map[string]string{"NAZR_POW_BITS": "28", "NAZR_WIDGET_INTERACTIVE_EXTRA_BITS": "4"}))
	if err := c.Validate(); err != nil {
		t.Errorf("28+4 should validate: %v", err)
	}
	// The sum only matters when the step can be offered.
	c, _ = Load(lookupFrom(map[string]string{"NAZR_POW_BITS": "30", "NAZR_WIDGET_INTERACTIVE": "false"}))
	if err := c.Validate(); err != nil {
		t.Errorf("30 bits with the step disabled should validate: %v", err)
	}
}

func TestWidgetVisitorTicketDefault(t *testing.T) {
	c, err := Load(lookupFrom(nil))
	if err != nil {
		t.Fatal(err)
	}
	if !c.WidgetVisitorTicket {
		t.Error("default = false, want true")
	}
	if got, ok := c.Redacted()["NAZR_WIDGET_VISITOR_TICKET"]; !ok || got != "true" {
		t.Errorf("Redacted = %q (present %v), want \"true\"", got, ok)
	}
	c, err = Load(lookupFrom(map[string]string{"NAZR_WIDGET_VISITOR_TICKET": "false"}))
	if err != nil || c.WidgetVisitorTicket {
		t.Errorf("NAZR_WIDGET_VISITOR_TICKET=false: %v, %v", c.WidgetVisitorTicket, err)
	}
	if _, err := Load(lookupFrom(map[string]string{"NAZR_WIDGET_VISITOR_TICKET": "maybe"})); err == nil {
		t.Error("NAZR_WIDGET_VISITOR_TICKET=maybe: want a load error")
	}
}

func TestValidateProxySecret(t *testing.T) {
	const a, b = "edge-edge-edge-edge-1", "edge-edge-edge-edge-2"
	bad := []map[string]string{
		{"NAZR_PROXY_SECRET": a},                        // secret without a header
		{"NAZR_PROXY_SECRET_HEADER": "x-origin-verify"}, // header without a secret
		{"NAZR_PROXY_SECRET_HEADER": "x-origin-verify", "NAZR_PROXY_SECRET": strings.Repeat("s", 15)},
		{"NAZR_PROXY_SECRET_HEADER": "x-origin-verify", "NAZR_PROXY_SECRET": a + "," + b + "," + a},
		{"NAZR_PROXY_SECRET_HEADER": "x-origin-verify", "NAZR_PROXY_SECRET": a + "," + strings.Repeat("s", 15)},
	}
	for _, env := range bad {
		if err := mustLoad(t, env).Validate(); err == nil || !strings.Contains(err.Error(), "NAZR_PROXY_SECRET") {
			t.Errorf("%v: want an error naming NAZR_PROXY_SECRET, got %v", env, err)
		} else {
			for v := range strings.SplitSeq(env["NAZR_PROXY_SECRET"], ",") {
				if v != "" && strings.Contains(err.Error(), v) {
					t.Errorf("%v: the error carries a secret value: %v", env, err)
				}
			}
		}
	}
	good := []map[string]string{
		{"NAZR_PROXY_SECRET_HEADER": "x-origin-verify", "NAZR_PROXY_SECRET": a},
		{"NAZR_PROXY_SECRET_HEADER": "X-Origin-Verify", "NAZR_PROXY_SECRET": " " + a + " , " + b},
		{"NAZR_PROXY_SECRET_HEADER": "x-origin-verify", "NAZR_PROXY_SECRET": strings.Repeat("s", 16)},
	}
	for _, env := range good {
		c := mustLoad(t, env)
		if err := c.Validate(); err != nil {
			t.Errorf("%v: %v", env, err)
		}
	}
	if c := mustLoad(t, good[1]); !reflect.DeepEqual(c.ProxySecret, []string{a, b}) {
		t.Errorf("secrets not trimmed: %q", c.ProxySecret)
	}
}

func TestValidateProxySecretHeaderName(t *testing.T) {
	base := func(name string, extra map[string]string) map[string]string {
		m := map[string]string{"NAZR_TLS_MODE": "proxied", "NAZR_PROXY_SECRET": "edge-edge-edge-edge-1", "NAZR_PROXY_SECRET_HEADER": name}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	for _, name := range []string{"user-agent", "Accept", "accept-encoding", "accept-language", "sec-ch-ua", "Sec-CH-UA-Platform",
		"cookie", "referer", "host", "origin", "content-type", "content-length", "x-api-key", "Authorization",
		"x-ja4", "X-Forwarded-For"} {
		if err := mustLoad(t, base(name, nil)).Validate(); err == nil || !strings.Contains(err.Error(), "NAZR_PROXY_SECRET_HEADER") {
			t.Errorf("%s: want an error naming NAZR_PROXY_SECRET_HEADER, got %v", name, err)
		}
	}
	// Each configured edge input header is refused as well.
	for k, name := range map[string]string{"NAZR_JA3_HEADER": "x-edge-ja3", "NAZR_HEADER_ORDER_HEADER": "x-edge-order",
		"NAZR_HEADER_COUNT_HEADER": "x-edge-count", "NAZR_CLIENT_ADDR_HEADER": "x-edge-addr", "NAZR_EDGE_TLS_HEADER": "x-edge-tls"} {
		if err := mustLoad(t, base(strings.ToUpper(name), map[string]string{k: name})).Validate(); err == nil {
			t.Errorf("%s=%s accepted as the secret header too", k, name)
		}
	}
	// x-ja4 is free once the JA4 input is off.
	if err := mustLoad(t, base("x-ja4", map[string]string{"NAZR_JA4_HEADER": "off"})).Validate(); err != nil {
		t.Errorf("x-ja4 with the JA4 input off: %v", err)
	}
	// Under the cloudfront preset the edge cannot add these names.
	for _, name := range []string{"x-amz-origin-auth", "X-Edge-Auth", "cloudfront-viewer-tls"} {
		if err := mustLoad(t, base(name, map[string]string{"NAZR_PROXY_PRESET": "cloudfront"})).Validate(); err == nil {
			t.Errorf("%s accepted under the cloudfront preset", name)
		}
	}
	if err := mustLoad(t, base("x-amz-origin-auth", nil)).Validate(); err != nil {
		t.Errorf("x-amz- name without the preset: %v", err)
	}
	if err := mustLoad(t, base("x-origin-verify", map[string]string{"NAZR_PROXY_PRESET": "cloudfront"})).Validate(); err != nil {
		t.Errorf("x-origin-verify under the preset: %v", err)
	}
}

// A name that is not an HTTP token can arrive in no request, so every request would be untrusted.
func TestValidateProxySecretHeaderToken(t *testing.T) {
	const value = "edge-edge-edge-edge-1"
	validate := func(name string) error {
		return mustLoad(t, map[string]string{"NAZR_TLS_MODE": "proxied", "NAZR_PROXY_SECRET": value, "NAZR_PROXY_SECRET_HEADER": name}).Validate()
	}
	for _, name := range []string{"x origin verify", "x-origin-verify:", "x-origin\tverify", "x-origin-verify\x00", "x-origin-vérify", "x/origin", "(x-origin)",
		"x,origin", `"x-origin"`, "x@origin", "[x]", "{x}", "x=y", "x;y", "x\x7f",
		"x-or\u0130gin-verify", "x-\u212Aey", // letters that lowercasing folds to ASCII
		"x-origin-verify: " + value} { // the whole header line pasted as the name
		err := validate(name)
		if err == nil || !strings.Contains(err.Error(), "NAZR_PROXY_SECRET_HEADER") {
			t.Errorf("%q: want an error naming NAZR_PROXY_SECRET_HEADER, got %v", name, err)
		} else if strings.Contains(err.Error(), value) {
			t.Errorf("%q: the error carries the secret value: %v", name, err)
		}
	}
	for _, name := range []string{"x-origin-verify", "X-Origin-Verify", " x-origin-verify ", "x_origin.verify", "X0", "!#$%&'*+-.^_`|~09azAZ"} {
		if err := validate(name); err != nil {
			t.Errorf("%q: %v", name, err)
		}
	}
}

func TestAccessLogDefaults(t *testing.T) {
	c, err := Load(lookupFrom(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.AccessLog != "all" || !reflect.DeepEqual(c.AccessLogSkip, []string{"healthz", "readyz"}) || c.AccessLogIP != "hash" ||
		c.AccessLogUA != "family" || c.AccessLogSampleRate != 1 {
		t.Fatalf("defaults: %q %q %q %q %v", c.AccessLog, c.AccessLogSkip, c.AccessLogIP, c.AccessLogUA, c.AccessLogSampleRate)
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	// None of the five is a secret.
	r := c.Redacted()
	for k, want := range map[string]string{"NAZR_ACCESS_LOG": "all", "NAZR_ACCESS_LOG_SKIP": "healthz,readyz", "NAZR_ACCESS_LOG_IP": "hash",
		"NAZR_ACCESS_LOG_UA": "family", "NAZR_ACCESS_LOG_SAMPLE_RATE": "1"} {
		if r[k] != want {
			t.Errorf("Redacted %s = %q, want %q", k, r[k], want)
		}
	}
	// An empty value is unset, so it gives the default and not an empty list.
	c, err = Load(lookupFrom(map[string]string{"NAZR_ACCESS_LOG_SKIP": ""}))
	if err != nil || !reflect.DeepEqual(c.AccessLogSkip, []string{"healthz", "readyz"}) {
		t.Fatalf("empty skip list: %q, %v", c.AccessLogSkip, err)
	}
}

func TestAccessLogSkipList(t *testing.T) {
	for _, v := range []string{"none", "NONE", " none "} {
		c, err := Load(lookupFrom(map[string]string{"NAZR_ACCESS_LOG_SKIP": v}))
		if err != nil {
			t.Fatal(err)
		}
		if len(c.AccessLogSkip) != 0 {
			t.Errorf("NAZR_ACCESS_LOG_SKIP=%q: %q, want an empty list", v, c.AccessLogSkip)
		}
		if err := c.Validate(); err != nil {
			t.Errorf("NAZR_ACCESS_LOG_SKIP=%q: %v", v, err)
		}
	}
	// Every route name is accepted, the mux's own answers included.
	c, err := Load(lookupFrom(map[string]string{"NAZR_ACCESS_LOG_SKIP": strings.Join(AccessLogRoutes, ", ")}))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Validate(); err != nil || !reflect.DeepEqual(c.AccessLogSkip, AccessLogRoutes) {
		t.Fatalf("all route names: %q, %v", c.AccessLogSkip, err)
	}
	if !slices.Contains(AccessLogRoutes, AccessLogUnrouted) {
		t.Fatal("unrouted is not a route name")
	}
}

func TestAccessLogInvalidValues(t *testing.T) {
	for _, tc := range [][2]string{
		{"NAZR_ACCESS_LOG", "on"}, {"NAZR_ACCESS_LOG", "ALL"}, {"NAZR_ACCESS_LOG", "none"},
		{"NAZR_ACCESS_LOG_SKIP", "healthz,metrics"}, {"NAZR_ACCESS_LOG_SKIP", "off"}, {"NAZR_ACCESS_LOG_SKIP", "none,healthz"},
		{"NAZR_ACCESS_LOG_SKIP", "Healthz"}, {"NAZR_ACCESS_LOG_SKIP", "/healthz"},
		{"NAZR_ACCESS_LOG_IP", "off"}, {"NAZR_ACCESS_LOG_IP", "hashed"}, {"NAZR_ACCESS_LOG_IP", "full"},
		{"NAZR_ACCESS_LOG_UA", "off"}, {"NAZR_ACCESS_LOG_UA", "hash"},
		{"NAZR_ACCESS_LOG_SAMPLE_RATE", "1.01"}, {"NAZR_ACCESS_LOG_SAMPLE_RATE", "-0.1"}, {"NAZR_ACCESS_LOG_SAMPLE_RATE", "NaN"},
	} {
		c, err := Load(lookupFrom(map[string]string{tc[0]: tc[1]}))
		if err != nil {
			t.Fatalf("%s=%s: %v", tc[0], tc[1], err)
		}
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), tc[0]+":") {
			t.Errorf("%s=%s: want an error naming the variable, got %v", tc[0], tc[1], err)
		}
	}
	if _, err := Load(lookupFrom(map[string]string{"NAZR_ACCESS_LOG_SAMPLE_RATE": "half"})); err == nil {
		t.Error("a sample rate that is not a number loaded")
	}
	for _, v := range []string{"0", "0.5", "1"} {
		c, err := Load(lookupFrom(map[string]string{"NAZR_ACCESS_LOG_SAMPLE_RATE": v, "NAZR_ACCESS_LOG": "errors",
			"NAZR_ACCESS_LOG_IP": "truncated", "NAZR_ACCESS_LOG_UA": "raw"}))
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Validate(); err != nil {
			t.Errorf("rate %s: %v", v, err)
		}
	}
}

// NAZR_VISITOR_RETENTION is off by default, so an upgrade deletes no page
// visitor, and a positive value below the match window is a start-up error.
func TestVisitorRetention(t *testing.T) {
	c, err := Load(lookupFrom(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.VisitorRetention != 0 {
		t.Fatalf("default VisitorRetention = %v, want 0", c.VisitorRetention)
	}
	for _, tc := range []struct {
		retention, window string
		ok                bool
	}{
		{"0", "", true}, {"0s", "720h", true}, {"-1h", "", true}, // off, whatever the window
		{"720h", "", true}, {"2160h", "", true}, {"48h", "48h", true}, {"1h", "0", true},
		{"719h59m", "", false}, {"1h", "", false}, {"47h", "48h", false}, {"1ns", "1h", false},
	} {
		env := map[string]string{"NAZR_VISITOR_RETENTION": tc.retention}
		if tc.window != "" {
			env["NAZR_VISITOR_MATCH_WINDOW"] = tc.window
		}
		c, err := Load(lookupFrom(env))
		if err != nil {
			t.Fatalf("%v: %v", env, err)
		}
		err = c.Validate()
		if (err == nil) != tc.ok {
			t.Errorf("%v: Validate = %v, want ok %v", env, err, tc.ok)
		}
		if err != nil && (!strings.Contains(err.Error(), "NAZR_VISITOR_RETENTION") || !strings.Contains(err.Error(), "NAZR_VISITOR_MATCH_WINDOW")) {
			t.Errorf("%v: the error does not name both variables: %v", env, err)
		}
	}
	if _, err := Load(lookupFrom(map[string]string{"NAZR_VISITOR_RETENTION": "ninety days"})); err == nil {
		t.Error("a value that is not a duration was accepted")
	}
}
