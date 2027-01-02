// Package config loads nazr configuration from NAZR_* environment variables.
package config

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/caarlos0/env/v11"
)

const redacted = "<redacted>"

// Config is the typed nazr configuration. Each field's `env` tag is the full
// environment variable name; `secret:"true"` fields are hidden by Redacted.
type Config struct {
	// Core.
	DatabaseURL        string   `env:"NAZR_DATABASE_URL" secret:"true"`
	RedisURL           string   `env:"NAZR_REDIS_URL" secret:"true"`
	ListenAddr         string   `env:"NAZR_LISTEN_ADDR" envDefault:":443"`
	HTTPAddr           string   `env:"NAZR_HTTP_ADDR" envDefault:":80"`               // "off" disables
	MetricsAddr        string   `env:"NAZR_METRICS_ADDR" envDefault:"127.0.0.1:9090"` // "off" disables
	TLSMode            string   `env:"NAZR_TLS_MODE" envDefault:"terminate"`
	TLSCertPEM         string   `env:"NAZR_TLS_CERT_PEM"`
	TLSKeyPEM          string   `env:"NAZR_TLS_KEY_PEM" secret:"true"`
	TLSCertFile        string   `env:"NAZR_TLS_CERT_FILE"`
	TLSKeyFile         string   `env:"NAZR_TLS_KEY_FILE"`
	ACMEDomains        []string `env:"NAZR_ACME_DOMAINS"`
	ACMEEmail          string   `env:"NAZR_ACME_EMAIL"`
	ACMEDir            string   `env:"NAZR_ACME_DIR"`
	ProxyProtocol      bool     `env:"NAZR_PROXY_PROTOCOL"`
	TrustedProxies     []string `env:"NAZR_TRUSTED_PROXIES"`
	ClientIPHeader     string   `env:"NAZR_CLIENT_IP_HEADER" envDefault:"x-forwarded-for"`
	JA4Header          string   `env:"NAZR_JA4_HEADER" envDefault:"x-ja4"` // "off" disables, as for the five edge headers below
	JA3Header          string   `env:"NAZR_JA3_HEADER"`
	HeaderOrderHeader  string   `env:"NAZR_HEADER_ORDER_HEADER"`
	HeaderCountHeader  string   `env:"NAZR_HEADER_COUNT_HEADER"`
	ClientAddrHeader   string   `env:"NAZR_CLIENT_ADDR_HEADER"`
	EdgeTLSHeader      string   `env:"NAZR_EDGE_TLS_HEADER"`
	ProxySecretHeader  string   `env:"NAZR_PROXY_SECRET_HEADER"`
	ProxySecret        []string `env:"NAZR_PROXY_SECRET" secret:"true"` // one value, or two during a rotation
	ProxyStripHeaders  []string `env:"NAZR_PROXY_STRIP_HEADERS"`
	ProxyHashTLS       bool     `env:"NAZR_PROXY_HASH_TLS" envDefault:"true"`
	ProxyPreset        string   `env:"NAZR_PROXY_PRESET"` // empty or a key of presets
	CORSOrigins        []string `env:"NAZR_CORS_ORIGINS" envDefault:"*"`
	AdminToken         string   `env:"NAZR_ADMIN_TOKEN" secret:"true"`
	DefaultRateLimit   int      `env:"NAZR_DEFAULT_RATE_LIMIT" envDefault:"600"`
	BodyLimit          int      `env:"NAZR_BODY_LIMIT" envDefault:"262144"`
	DataDir            string   `env:"NAZR_DATA_DIR" envDefault:"/data"`
	DemoDir            string   `env:"NAZR_DEMO_DIR"`
	WidgetDir          string   `env:"NAZR_WIDGET_DIR"` // empty: the embedded widget
	AutoMigrate        bool     `env:"NAZR_AUTO_MIGRATE" envDefault:"true"`
	CanvasProbeScoring bool     `env:"NAZR_CANVAS_PROBE_SCORING" envDefault:"false"`
	LogLevel           string   `env:"NAZR_LOG_LEVEL" envDefault:"info"`
	LogFormat          string   `env:"NAZR_LOG_FORMAT" envDefault:"json"`

	// Request log: one line per request on the public listener.
	AccessLog           string   `env:"NAZR_ACCESS_LOG" envDefault:"all"`                 // all, errors or off
	AccessLogSkip       []string `env:"NAZR_ACCESS_LOG_SKIP" envDefault:"healthz,readyz"` // route names; "none" for an empty list
	AccessLogIP         string   `env:"NAZR_ACCESS_LOG_IP" envDefault:"hash"`             // none, hash, truncated or raw
	AccessLogUA         string   `env:"NAZR_ACCESS_LOG_UA" envDefault:"family"`           // none, family or raw
	AccessLogSampleRate float64  `env:"NAZR_ACCESS_LOG_SAMPLE_RATE" envDefault:"1"`       // share of lines with a status below 400

	// Intel.
	MaxMindAccountID     string   `env:"NAZR_MAXMIND_ACCOUNT_ID"`
	MaxMindLicenseKey    string   `env:"NAZR_MAXMIND_LICENSE_KEY" secret:"true"`
	MaxMindEditions      []string `env:"NAZR_MAXMIND_EDITIONS" envDefault:"GeoLite2-City,GeoLite2-ASN"`
	AppleRelayURL        string   `env:"NAZR_APPLE_RELAY_URL"`
	TorExitURL           string   `env:"NAZR_TOR_EXIT_URL"`
	DatacenterURLs       []string `env:"NAZR_DATACENTER_URLS"`
	VPNURLs              []string `env:"NAZR_VPN_URLS"`
	JA4DBURL             string   `env:"NAZR_JA4DB_URL"`
	JA4DBToken           string   `env:"NAZR_JA4DB_TOKEN" secret:"true"`
	ListsDisable         []string `env:"NAZR_LISTS_DISABLE"`
	UAJA4MinObservations int      `env:"NAZR_UA_JA4_MIN_OBSERVATIONS" envDefault:"20"`
	CollectSampleRate    float64  `env:"NAZR_COLLECT_SAMPLE_RATE" envDefault:"0.01"`

	// Identity and storage.
	VisitorMatchWindow time.Duration `env:"NAZR_VISITOR_MATCH_WINDOW" envDefault:"720h"`
	StoreIP            string        `env:"NAZR_STORE_IP" envDefault:"raw"`
	IPHashSalt         string        `env:"NAZR_IP_HASH_SALT" secret:"true"`
	StoreComponents    bool          `env:"NAZR_STORE_COMPONENTS" envDefault:"false"`
	EventRetention     time.Duration `env:"NAZR_EVENT_RETENTION" envDefault:"2160h"`
	// VisitorRetention is how long an unseen page visitor and an unseen
	// thumbmark row are kept. Zero or less keeps them for ever.
	VisitorRetention time.Duration `env:"NAZR_VISITOR_RETENTION" envDefault:"0"`
	LogRetention     time.Duration `env:"NAZR_LOG_RETENTION"`

	// Widget challenge and tokens.
	PowBits             int           `env:"NAZR_POW_BITS" envDefault:"18"` // leading zero bits; 0 disables proof-of-work
	WidgetTokenTTL      time.Duration `env:"NAZR_WIDGET_TOKEN_TTL" envDefault:"5m"`
	WidgetIssuer        string        `env:"NAZR_WIDGET_ISSUER"`
	WidgetPassMaxDanger int           `env:"NAZR_WIDGET_PASS_MAX_DANGER" envDefault:"2"`

	WidgetInteractive          bool `env:"NAZR_WIDGET_INTERACTIVE" envDefault:"true"`
	WidgetInteractiveExtraBits int  `env:"NAZR_WIDGET_INTERACTIVE_EXTRA_BITS" envDefault:"4"` // added to NAZR_POW_BITS for the interactive stage
	WidgetVisitorTicket        bool `env:"NAZR_WIDGET_VISITOR_TICKET" envDefault:"true"`      // issue and accept the continuity ticket
}

// AddrOff is the value (case-insensitive) that disables a listener address
// (NAZR_HTTP_ADDR, NAZR_METRICS_ADDR) or an edge header setting
// (NAZR_JA4_HEADER, NAZR_JA3_HEADER, NAZR_HEADER_ORDER_HEADER,
// NAZR_HEADER_COUNT_HEADER, NAZR_CLIENT_ADDR_HEADER, NAZR_EDGE_TLS_HEADER).
// Load turns it into an empty string. An empty value cannot: the env library
// treats it as unset and applies the default, and a preset fills it.
const AddrOff = "off"

// AccessLogSkipNone is the value (case-insensitive) of NAZR_ACCESS_LOG_SKIP
// that gives an empty skip list. An empty value cannot, for the reason given
// at AddrOff. The word is not "off", so that it cannot be read as turning the
// request log off.
const AccessLogSkipNone = "none"

// AccessLogUnrouted is the route name of a request the mux answered itself:
// a redirect to a clean path, a request target "*", a CONNECT.
const AccessLogUnrouted = "unrouted"

// AccessLogRoutes are the route names NAZR_ACCESS_LOG_SKIP accepts: the names
// the server gives its routes, which are also the route label of
// nazr_requests_total, and AccessLogUnrouted. A test in internal/server
// asserts that the list equals the names the server registers.
var AccessLogRoutes = []string{
	"thumbmark", "preflight", "widget_report", "widget_interact", "beacon", "log", "healthz", "readyz", "admin",
	"widget_jwks", "widget_siteverify", "widget", "demo", "root", "not_found", AccessLogUnrouted,
}

type edgeHeader struct {
	env   string
	field *string
}

// edgeHeaders lists the settings that name an edge input header. After Load
// an empty field means that input is disabled.
func (c *Config) edgeHeaders() []edgeHeader {
	return []edgeHeader{
		{"NAZR_JA4_HEADER", &c.JA4Header},
		{"NAZR_JA3_HEADER", &c.JA3Header},
		{"NAZR_HEADER_ORDER_HEADER", &c.HeaderOrderHeader},
		{"NAZR_HEADER_COUNT_HEADER", &c.HeaderCountHeader},
		{"NAZR_CLIENT_ADDR_HEADER", &c.ClientAddrHeader},
		{"NAZR_EDGE_TLS_HEADER", &c.EdgeTLSHeader},
	}
}

// Load reads configuration through lookup, which receives full variable names
// such as "NAZR_TLS_MODE". The process environment is never consulted.
func Load(lookup func(string) (string, bool)) (Config, error) {
	environ := map[string]string{}
	t := reflect.TypeFor[Config]()
	for i := range t.NumField() {
		key := t.Field(i).Tag.Get("env")
		if v, ok := lookup(key); ok {
			environ[key] = v
		}
	}
	var c Config
	if err := env.ParseWithOptions(&c, env.Options{Environment: environ}); err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	v := reflect.ValueOf(&c).Elem()
	for i := range v.NumField() {
		if f := v.Field(i); f.Type() == reflect.TypeFor[[]string]() {
			f.Set(reflect.ValueOf(cleanList(f.Interface().([]string))))
		}
	}
	// An empty value counts as unset (and so as the default); "off" disables
	// the HTTP and metrics listeners.
	for _, a := range []*string{&c.HTTPAddr, &c.MetricsAddr} {
		if strings.EqualFold(strings.TrimSpace(*a), AddrOff) {
			*a = ""
		}
	}
	// Names are looked up as they are stored, and an empty one means disabled.
	// JA4Header and ClientIPHeader stay as written: trimming them would change
	// the thumbmarks of a deployment that already sets a padded value.
	for _, h := range []*string{&c.ProxySecretHeader, &c.JA3Header, &c.HeaderOrderHeader, &c.HeaderCountHeader, &c.ClientAddrHeader, &c.EdgeTLSHeader} {
		*h = strings.TrimSpace(*h)
	}
	// The same value disables an edge header, also one a preset would supply.
	for _, h := range c.edgeHeaders() {
		if strings.EqualFold(strings.TrimSpace(environ[h.env]), AddrOff) {
			*h.field = ""
		}
	}
	if len(c.AccessLogSkip) == 1 && strings.EqualFold(c.AccessLogSkip[0], AccessLogSkipNone) {
		c.AccessLogSkip = nil
	}
	applyPreset(&c, environ)
	if c.ACMEDir == "" && len(c.ACMEDomains) > 0 {
		c.ACMEDir = filepath.Join(c.DataDir, "acme")
	}
	return c, nil
}

func cleanList(in []string) []string {
	var out []string
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// Validate checks cross-field and enumerated constraints.
func (c Config) Validate() error {
	var errs []error
	switch c.TLSMode {
	case "terminate", "proxied", "plain":
	default:
		errs = append(errs, fmt.Errorf("NAZR_TLS_MODE: %q is not one of terminate|proxied|plain", c.TLSMode))
	}
	if len(c.ACMEDomains) > 0 && (c.TLSCertPEM != "" || c.TLSKeyPEM != "") {
		errs = append(errs, errors.New("NAZR_ACME_DOMAINS cannot be combined with NAZR_TLS_CERT_PEM/NAZR_TLS_KEY_PEM"))
	}
	if (c.TLSCertPEM == "") != (c.TLSKeyPEM == "") {
		errs = append(errs, errors.New("NAZR_TLS_CERT_PEM and NAZR_TLS_KEY_PEM: set both or neither"))
	}
	if (c.TLSCertFile == "") != (c.TLSKeyFile == "") {
		errs = append(errs, errors.New("NAZR_TLS_CERT_FILE and NAZR_TLS_KEY_FILE: set both or neither"))
	}
	if c.ProxyPreset != "" && !knownPreset(c.ProxyPreset) {
		errs = append(errs, fmt.Errorf("NAZR_PROXY_PRESET: %q is not a known preset", c.ProxyPreset))
	}
	secretHeader := strings.ToLower(strings.TrimSpace(c.ProxySecretHeader))
	if (secretHeader == "") != (len(c.ProxySecret) == 0) {
		errs = append(errs, errors.New("NAZR_PROXY_SECRET_HEADER and NAZR_PROXY_SECRET: set both or neither"))
	}
	if len(c.ProxySecret) > 2 {
		errs = append(errs, fmt.Errorf("NAZR_PROXY_SECRET: %d values, at most 2 are allowed", len(c.ProxySecret)))
	}
	if slices.ContainsFunc(c.ProxySecret, func(s string) bool { return utf8.RuneCountInString(s) < minProxySecretLen }) {
		errs = append(errs, fmt.Errorf("NAZR_PROXY_SECRET: each value must have at least %d characters", minProxySecretLen))
	}
	// The name is checked as written: lowercasing folds a few non-ASCII letters to ASCII ones.
	if secretHeader != "" && !isToken(strings.TrimSpace(c.ProxySecretHeader)) {
		// The value is not echoed: a whole "name: secret" line may have been pasted.
		errs = append(errs, errors.New("NAZR_PROXY_SECRET_HEADER: not a valid HTTP header name"))
	} else if secretHeader != "" && c.secretHeaderTaken(secretHeader) {
		errs = append(errs, fmt.Errorf("NAZR_PROXY_SECRET_HEADER: %q is reserved, is another input header, or cannot be added by the preset's edge", secretHeader))
	}
	if c.VisitorRetention > 0 && c.VisitorRetention < c.VisitorMatchWindow {
		// A shorter value would delete visitors that the match window still promises to find.
		errs = append(errs, fmt.Errorf("NAZR_VISITOR_RETENTION: %s is shorter than NAZR_VISITOR_MATCH_WINDOW (%s)", c.VisitorRetention, c.VisitorMatchWindow))
	}
	switch c.StoreIP {
	case "raw", "hash":
	default:
		errs = append(errs, fmt.Errorf("NAZR_STORE_IP: %q is not one of raw|hash", c.StoreIP))
	}
	switch c.AccessLog {
	case "all", "errors", "off":
	default:
		errs = append(errs, fmt.Errorf("NAZR_ACCESS_LOG: %q is not one of all|errors|off", c.AccessLog))
	}
	for _, name := range c.AccessLogSkip {
		if !slices.Contains(AccessLogRoutes, name) {
			errs = append(errs, fmt.Errorf("NAZR_ACCESS_LOG_SKIP: %q is not a route name (%s), and %q stands alone", name, strings.Join(AccessLogRoutes, "|"), AccessLogSkipNone))
		}
	}
	switch c.AccessLogIP {
	case "none", "hash", "truncated", "raw":
	default:
		errs = append(errs, fmt.Errorf("NAZR_ACCESS_LOG_IP: %q is not one of none|hash|truncated|raw", c.AccessLogIP))
	}
	switch c.AccessLogUA {
	case "none", "family", "raw":
	default:
		errs = append(errs, fmt.Errorf("NAZR_ACCESS_LOG_UA: %q is not one of none|family|raw", c.AccessLogUA))
	}
	// The negated form also refuses NaN.
	if !(c.AccessLogSampleRate >= 0 && c.AccessLogSampleRate <= 1) {
		errs = append(errs, fmt.Errorf("NAZR_ACCESS_LOG_SAMPLE_RATE: %v is outside [0,1]", c.AccessLogSampleRate))
	}
	if c.CollectSampleRate < 0 || c.CollectSampleRate > 1 {
		errs = append(errs, fmt.Errorf("NAZR_COLLECT_SAMPLE_RATE: %v is outside [0,1]", c.CollectSampleRate))
	}
	if c.BodyLimit <= 0 {
		errs = append(errs, fmt.Errorf("NAZR_BODY_LIMIT: %d must be greater than 0", c.BodyLimit))
	}
	if c.PowBits < 0 || c.PowBits > 32 {
		errs = append(errs, fmt.Errorf("NAZR_POW_BITS: %d is outside [0,32]", c.PowBits))
	}
	// Tokens must expire well inside the signing-key grace minus the JWKS cache.
	if c.WidgetTokenTTL <= 0 || c.WidgetTokenTTL > time.Hour {
		errs = append(errs, fmt.Errorf("NAZR_WIDGET_TOKEN_TTL: %v must be greater than 0 and at most 1h", c.WidgetTokenTTL))
	}
	if c.WidgetPassMaxDanger < 0 || c.WidgetPassMaxDanger > 5 {
		errs = append(errs, fmt.Errorf("NAZR_WIDGET_PASS_MAX_DANGER: %d is outside [0,5]", c.WidgetPassMaxDanger))
	}
	if c.WidgetInteractiveExtraBits < 0 {
		errs = append(errs, fmt.Errorf("NAZR_WIDGET_INTERACTIVE_EXTRA_BITS: %d must be at least 0", c.WidgetInteractiveExtraBits))
	} else if c.WidgetInteractive && c.PowBits+c.WidgetInteractiveExtraBits > 32 {
		errs = append(errs, fmt.Errorf("NAZR_WIDGET_INTERACTIVE_EXTRA_BITS: NAZR_POW_BITS + extra bits (%d) exceeds 32", c.PowBits+c.WidgetInteractiveExtraBits))
	}
	return errors.Join(errs...)
}

const minProxySecretLen = 16

// isToken reports whether s is an RFC 9110 token, the form of a header name.
func isToken(s string) bool {
	return s != "" && !strings.ContainsFunc(s, func(r rune) bool {
		alnum := r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
		return !alnum && !strings.ContainsRune("!#$%&'*+-.^_`|~", r)
	})
}

// reservedSecretHeaders are headers a browser or an API client sends, so none
// of them can carry the edge secret.
var reservedSecretHeaders = []string{"user-agent", "accept", "accept-encoding", "accept-language", "cookie", "referer",
	"host", "origin", "content-type", "content-length", "x-api-key", "authorization"}

// secretHeaderTaken reports whether name (lowercase) cannot be the header that
// carries the edge secret: it is reserved, it is already an input, or the edge
// of the preset cannot add it to an origin request.
func (c Config) secretHeaderTaken(name string) bool {
	if slices.Contains(reservedSecretHeaders, name) || strings.HasPrefix(name, "sec-ch-ua") ||
		strings.EqualFold(strings.TrimSpace(c.ClientIPHeader), name) {
		return true
	}
	for _, h := range c.edgeHeaders() {
		if strings.EqualFold(strings.TrimSpace(*h.field), name) {
			return true
		}
	}
	return c.ProxyPreset == "cloudfront" && (strings.HasPrefix(name, "x-amz-") || strings.HasPrefix(name, "x-edge-"))
}

// Redacted returns every setting keyed by its NAZR_* name as a string, with
// set secrets replaced by "<redacted>". Unset secrets stay empty.
func (c Config) Redacted() map[string]string {
	out := map[string]string{}
	v := reflect.ValueOf(c)
	t := v.Type()
	for i := range t.NumField() {
		sf := t.Field(i)
		s := format(v.Field(i))
		if sf.Tag.Get("secret") == "true" && s != "" {
			s = redacted
		}
		out[sf.Tag.Get("env")] = s
	}
	return out
}

func format(f reflect.Value) string {
	switch x := f.Interface().(type) {
	case []string:
		return strings.Join(x, ",")
	case time.Duration:
		return x.String()
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	default:
		return fmt.Sprint(x)
	}
}
