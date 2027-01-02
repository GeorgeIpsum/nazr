package server

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"nazr/api/internal/auth"
	"nazr/api/internal/config"
	"nazr/api/internal/conn"
	"nazr/api/internal/fingerprint"
	"nazr/api/internal/h2fp"
	"nazr/api/internal/ipintel"
	"nazr/api/internal/store"
	"nazr/api/internal/tlsfp"
	"nazr/api/internal/visitor"
	"nazr/api/internal/widgettoken"
)

// ---- fake store ----

type fakeStore struct {
	mu         sync.Mutex
	findCalls  int
	keys       map[string]*store.APIKey // by hash
	byID       map[string]*store.APIKey
	events     []store.Event
	obs        [][2]string
	logs       []json.RawMessage
	logKeys    []*string
	revoked    []string
	pingErr    error
	findErr    error
	panicPing  bool
	uaFamilies []string
	uaQueries  []string
	seq        int

	domCalls       int
	domValue       string
	domEstablished bool
	domErr         error
	domSince       time.Time

	entCalls                 int
	entVisitors, entDistinct int64
	entErr                   error
	entKeyID                 string
	entSince                 time.Time

	reports       []store.WidgetReport
	reportErr     error
	summary       store.WidgetSummary
	summaryErr    error
	summaryKeyID  string
	summarySince  time.Time
	summaryWindow time.Duration

	secrets        map[string]*store.APIKey // by secret hash
	secretCalls    int
	markCalls      int
	markErr        error
	correlation    store.WidgetCorrelation
	correlationErr error
	corrArgs       [3]string // keyID, id, window
	upgradeErr     error
	upgradeCalls   int

	touches  []string // key ids passed to TouchKey
	touchErr error
	eventErr error // InsertEvent
	seenErr  error // HasRecentEvent
	obsErr   error // RecordUAJA4
	uaErr    error // UAJA4Families
	logErr   error // InsertClientLog

	deleteCalls []store.DeleteRequest
	deleteFn    func(store.DeleteRequest) (store.DeletionResult, error)

	visitorErr     error
	visitorCalls   []store.WidgetVisitorInput
	widgetVisitors map[string]string // visitor id -> key id
	visitorHashes  []visitorHash
}

// visitorHash is one widget_visitor_hashes row.
type visitorHash struct {
	keyID, visitorID, deviceHash string
	lastSeen                     time.Time
}

func newFakeStore() *fakeStore {
	return &fakeStore{keys: map[string]*store.APIKey{}, byID: map[string]*store.APIKey{}, secrets: map[string]*store.APIKey{},
		widgetVisitors: map[string]string{}}
}

func (f *fakeStore) addKey(hash string, k *store.APIKey) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keys[hash] = k
	f.byID[k.ID] = k
}

func (f *fakeStore) Ping(ctx context.Context) error {
	f.mu.Lock()
	p, err := f.panicPing, f.pingErr
	f.mu.Unlock()
	if p {
		panic("fake store exploded")
	}
	if err == nil {
		err = ctx.Err() // like pgx: a cancelled context fails the ping
	}
	return err
}

func (f *fakeStore) FindKeyByHash(_ context.Context, hash string) (*store.APIKey, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.findCalls++
	if f.findErr != nil {
		return nil, f.findErr
	}
	return f.keys[hash], nil
}

func (f *fakeStore) TouchKey(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.touches = append(f.touches, id)
	return f.touchErr
}

// touchCount is how many times TouchKey ran.
func (f *fakeStore) touchCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.touches)
}

func (f *fakeStore) InsertEvent(_ context.Context, e store.Event) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.eventErr != nil {
		return f.eventErr
	}
	f.events = append(f.events, e)
	return nil
}

func (f *fakeStore) HasRecentEvent(_ context.Context, ipHash, thumbmark string, since time.Time) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.seenErr != nil {
		return false, f.seenErr
	}
	for _, e := range f.events {
		if e.IPHash == ipHash && e.Thumbmark == thumbmark && !e.CreatedAt.Before(since) {
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeStore) RecordUAJA4(_ context.Context, ja4, family string, _ time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.obsErr != nil {
		return f.obsErr
	}
	f.obs = append(f.obs, [2]string{ja4, family})
	return nil
}

func (f *fakeStore) UAJA4Families(_ context.Context, ja4 string, _ int) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.uaQueries = append(f.uaQueries, ja4)
	return f.uaFamilies, f.uaErr
}

func (f *fakeStore) InsertClientLog(_ context.Context, keyID *string, body json.RawMessage) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.logErr != nil {
		return f.logErr
	}
	f.logs = append(f.logs, body)
	f.logKeys = append(f.logKeys, keyID)
	return nil
}

func (f *fakeStore) CreateKey(_ context.Context, n store.NewKey) (store.APIKey, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seq++
	k := &store.APIKey{
		ID: "00000000-0000-4000-8000-00000000000" + string(rune('0'+f.seq)), Prefix: n.Prefix, Label: n.Label,
		AllowedOrigins: n.AllowedOrigins, RateLimitPerMinute: n.RateLimitPerMinute,
		CreatedAt: time.Date(2026, 10, 22, 9, 0, 0, 0, time.UTC), SecretPrefix: n.SecretPrefix,
	}
	f.keys[n.Hash] = k
	f.byID[k.ID] = k
	if n.SecretHash != "" {
		f.secrets[n.SecretHash] = k
	}
	return *k, nil
}

func (f *fakeStore) ListKeys(context.Context) ([]store.APIKey, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []store.APIKey
	for _, k := range f.byID {
		out = append(out, *k)
	}
	return out, nil
}

func (f *fakeStore) RevokeKey(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	k, ok := f.byID[id]
	if !ok {
		return store.ErrNotFound
	}
	now := time.Now()
	k.RevokedAt = &now
	f.revoked = append(f.revoked, id)
	return nil
}

// ---- fake intel ----

type fakeIntel struct {
	lookup   ipintel.Lookup
	families map[string][]string
	status   map[string]ipintel.SourceStatus
}

func (f *fakeIntel) Lookup(netip.Addr) ipintel.Lookup { return f.lookup }
func (f *fakeIntel) JA4Families(ja4 string) []string {
	if v := f.families[ja4]; v != nil {
		return v
	}
	return []string{}
}
func (f *fakeIntel) Status() map[string]ipintel.SourceStatus { return f.status }

// ---- fake visitor repo ----

type fakeRepo struct {
	mu       sync.Mutex
	visitors map[string]*store.Visitor
	marks    map[string]string
	err      error
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{visitors: map[string]*store.Visitor{}, marks: map[string]string{}}
}

func (f *fakeRepo) GetVisitor(_ context.Context, keyID, id string) (*store.Visitor, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	if v, ok := f.visitors[keyID+"/"+id]; ok {
		c := *v
		return &c, nil
	}
	return nil, nil
}

func (f *fakeRepo) FindVisitorByThumbmark(_ context.Context, keyID, thumb string, _ time.Time) (*store.Visitor, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	if id, ok := f.marks[keyID+"/"+thumb]; ok {
		c := *f.visitors[keyID+"/"+id]
		return &c, nil
	}
	return nil, nil
}

func (f *fakeRepo) CreateVisitor(_ context.Context, keyID, id string, now time.Time) (*store.Visitor, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v := &store.Visitor{ID: id, APIKeyID: keyID, FirstSeen: now, LastSeen: now}
	f.visitors[keyID+"/"+id] = v
	c := *v
	return &c, nil
}

func (f *fakeRepo) RecordVisit(_ context.Context, keyID, id, thumb string, now time.Time) (int64, int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.visitors[keyID+"/"+id].LastSeen = now
	f.marks[keyID+"/"+thumb] = id
	return 1, int64(len(f.visitors)), nil
}

// ---- environment ----

var testNow = time.Date(2026, 10, 22, 12, 0, 0, 0, time.UTC)

const (
	chromeUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"
	keyID    = "11111111-1111-4111-8111-111111111111"
	visID    = "01JBX7Y9Z0ABCDEFGHJKMNPQRS"
)

type env struct {
	t     *testing.T
	store *fakeStore
	intel *fakeIntel
	repo  *fakeRepo
	cfg   config.Config
	key   string
	rand  float64
	now   time.Time // the server's clock; testNow unless a test advances it
	h     http.Handler
	logs  *syncBuffer // the server's log output; nil unless newEnvLogging
}

// syncBuffer is a bytes.Buffer safe for the logger's concurrent writes.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func defaultConfig(t *testing.T) config.Config {
	t.Helper()
	cfg, err := config.Load(func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	cfg.IPHashSalt = "salt"
	cfg.PowBits = 8 // keeps SolvePoW fast in tests
	return cfg
}

func newEnv(t *testing.T, mut func(c *config.Config, s *fakeStore)) *env {
	t.Helper()
	return newEnvCache(t, mut, nil)
}

// newEnvCache is newEnv with a key cache wired into the server.
func newEnvCache(t *testing.T, mut func(c *config.Config, s *fakeStore), cache *auth.KeyCache) *env {
	t.Helper()
	return newEnvWith(t, mut, cache, nil)
}

// newEnvWidget is newEnv with widget assets wired into the server.
func newEnvWidget(t *testing.T, mut func(c *config.Config, s *fakeStore), fsys fs.FS) *env {
	t.Helper()
	return newEnvWith(t, mut, nil, fsys)
}

// testSigningKey is the widget signing key every test env uses, kid "test".
var testSigningKey = func() widgettoken.Key {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	return widgettoken.Key{Kid: "test", Private: priv, Secret: []byte("0123456789abcdef0123456789abcdef"),
		CreatedAt: testNow.Add(-time.Hour)}
}()

// newEnvWidgetSigning is newEnvWidget with an explicit signing keyring (nil
// for none).
func newEnvWidgetSigning(t *testing.T, mut func(c *config.Config, s *fakeStore), fsys fs.FS, ring *widgettoken.Keyring) *env {
	t.Helper()
	return newEnvWithSigning(t, mut, nil, fsys, ring)
}

func newEnvWith(t *testing.T, mut func(c *config.Config, s *fakeStore), cache *auth.KeyCache, widget fs.FS) *env {
	t.Helper()
	return newEnvWithSigning(t, mut, cache, widget, widgettoken.NewStaticKeyring(testSigningKey))
}

// newEnvLogging is newEnv with the server's JSON log captured in e.logs.
func newEnvLogging(t *testing.T, mut func(c *config.Config, s *fakeStore)) *env {
	t.Helper()
	return newEnvFull(t, mut, nil, nil, widgettoken.NewStaticKeyring(testSigningKey), &syncBuffer{})
}

func newEnvWithSigning(t *testing.T, mut func(c *config.Config, s *fakeStore), cache *auth.KeyCache, widget fs.FS, ring *widgettoken.Keyring) *env {
	t.Helper()
	return newEnvFull(t, mut, cache, widget, ring, nil)
}

func newEnvFull(t *testing.T, mut func(c *config.Config, s *fakeStore), cache *auth.KeyCache, widget fs.FS, ring *widgettoken.Keyring, logs *syncBuffer) *env {
	t.Helper()
	return newEnvLimiter(t, mut, cache, widget, ring, logs, auth.NewMemoryLimiter(time.Now))
}

// newEnvLimiter is newEnvFull with the rate limiter given.
func newEnvLimiter(t *testing.T, mut func(c *config.Config, s *fakeStore), cache *auth.KeyCache, widget fs.FS, ring *widgettoken.Keyring, logs *syncBuffer, limiter auth.Limiter) *env {
	t.Helper()
	logger := slog.New(slog.DiscardHandler)
	if logs != nil {
		logger = slog.New(slog.NewJSONHandler(logs, nil))
	}
	e := &env{logs: logs, t: t, store: newFakeStore(), repo: newFakeRepo(), cfg: defaultConfig(t), rand: 1, now: testNow,
		intel: &fakeIntel{
			lookup: ipintel.Lookup{ASN: 64496, ASOrg: "Example Networks", Country: "US", CountryName: "United States",
				ContinentCode: "NA", ContinentName: "North America", Region: "US-NY", City: "New York"},
			families: map[string][]string{},
			status:   map[string]ipintel.SourceStatus{},
		}}
	plain, hash, prefix := auth.GenerateKey()
	e.key = plain
	e.store.addKey(hash, &store.APIKey{ID: keyID, Prefix: prefix, Label: "test"})
	if mut != nil {
		mut(&e.cfg, e.store)
	}
	ids := 0
	e.h = New(Deps{
		Cfg: e.cfg, Store: e.store, Intel: e.intel,
		Resolver: &visitor.Resolver{Repo: e.repo, Window: e.cfg.VisitorMatchWindow, Now: func() time.Time { return testNow },
			NewID: func() string { ids++; return visID[:24] + string(rune('A'+ids)) + "Z" }},
		Limiter: limiter, KeyCache: cache, WidgetAssets: widget, Signing: ring,
		Logger: logger, Version: "test-1.0", Now: func() time.Time { return e.now }, Rand: func() float64 { return e.rand },
	})
	return e
}

func (e *env) do(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func stockBody(t *testing.T) map[string]any {
	t.Helper()
	b, err := os.ReadFile("../../testdata/requests/stock-client-body.json")
	if err != nil {
		t.Fatal(err)
	}
	m, err := fingerprint.Decode(bytes.NewReader(b), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func marshal(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func thumbmarkReq(t *testing.T, key string, body []byte) *http.Request {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/thumbmark", bytes.NewReader(body))
	r.RemoteAddr = "203.0.113.42:5555"
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("User-Agent", chromeUA)
	r.Header.Set("Accept", "*/*")
	r.Header.Set("Accept-Language", "en-US,en;q=0.9")
	r.Header.Set("Accept-Encoding", "gzip, deflate, br")
	r.Header.Set("Authorization", "custom-authorized")
	if key != "" {
		r.Header.Set("x-api-key", key)
	}
	return r
}

func decodeResp(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	m, err := fingerprint.Decode(bytes.NewReader(w.Body.Bytes()), 1<<22)
	if err != nil {
		t.Fatalf("decode %q: %v", w.Body.String(), err)
	}
	return m
}

func path(m map[string]any, keys ...string) any {
	var cur any = m
	for _, k := range keys {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = mm[k]
	}
	return cur
}

func wantError(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status %d want %d: %s", w.Code, status, w.Body.String())
	}
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("error body %q: %v", w.Body.String(), err)
	}
	if body["error"] != code || body["message"] == "" {
		t.Fatalf("error body %v want code %q", body, code)
	}
}

// ---- real fingerprint inputs ----

func goTLSResult(t *testing.T) *tlsfp.Result {
	t.Helper()
	c, s := net.Pipe()
	defer s.Close()
	go func() {
		cl := tls.Client(c, &tls.Config{ServerName: "example.com", NextProtos: []string{"h2", "http/1.1"}, InsecureSkipVerify: true})
		_ = cl.Handshake()
	}()
	_ = s.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, hs, err := tlsfp.ReadClientHello(s)
	_ = c.Close()
	if err != nil {
		t.Fatal(err)
	}
	ch, err := tlsfp.Parse(hs)
	if err != nil {
		t.Fatal(err)
	}
	res := tlsfp.Fingerprint(ch, 't')
	return &res
}

func chromeH2() *h2fp.Result {
	r := &h2fp.Result{
		Settings:          []h2fp.Setting{{ID: 1, Value: 65536}, {ID: 2, Value: 0}, {ID: 4, Value: 6291456}, {ID: 6, Value: 262144}},
		WindowUpdate:      15663105,
		PseudoHeaderOrder: []string{":method", ":authority", ":scheme", ":path"},
	}
	r.Fingerprint = h2fp.Akamai(r)
	return r
}

var testHeaderOrder = []string{"Host", "Content-Length", "User-Agent", "Content-Type", "Accept", "Accept-Encoding", "Accept-Language", "Authorization", "X-Api-Key"}

// fullHolder returns a holder with TLS and h2 captures and one queued header
// order: testHeaderOrder, which matches a thumbmarkReq carrying an API key.
func fullHolder(t *testing.T) *conn.Holder { return fullHolderOrder(t, testHeaderOrder) }

func fullHolderOrder(t *testing.T, order []string) *conn.Holder {
	h := &conn.Holder{TLS: goTLSResult(t), H2: chromeH2(),
		RemoteAddr: netip.MustParseAddrPort("203.0.113.42:5555")}
	h.PushOrder(http.MethodPost, order)
	return h
}

// filterLikeClient mirrors the client's filterThumbmarkData over the API
// components: the browser for the stabilization rules is the client's.
func filterLikeClient(server, client map[string]any, opts fingerprint.Options) map[string]any {
	in := map[string]any{}
	for k, v := range server {
		in[k] = v
	}
	in["system"] = client["system"]
	out := fingerprint.Filter(in, opts)
	delete(out, "system")
	return out
}

var errBoom = errors.New("boom")

func (f *fakeStore) DominantCanvasProbe(_ context.Context, _, _ string, since time.Time, _ int) (string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.domCalls++
	f.domSince = since
	// With domErr set the values are still returned, so a caller that ignored
	// the error would act on them.
	return f.domValue, f.domEstablished, f.domErr
}

func (f *fakeStore) CanvasProbeEntropy(_ context.Context, keyID string, since time.Time) (int64, int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.entKeyID, f.entSince = keyID, since
	f.entCalls++
	return f.entVisitors, f.entDistinct, f.entErr
}

func (f *fakeStore) InsertWidgetReport(_ context.Context, r store.WidgetReport) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.reportErr != nil {
		return f.reportErr
	}
	for _, have := range f.reports {
		if have.ID == r.ID {
			return store.ErrDuplicateReport
		}
	}
	f.reports = append(f.reports, r)
	return nil
}

func (f *fakeStore) WidgetSummary(_ context.Context, keyID string, since time.Time, window time.Duration) (store.WidgetSummary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.summaryKeyID, f.summarySince, f.summaryWindow = keyID, since, window
	return f.summary, f.summaryErr
}

func (f *fakeStore) FindKeyBySecretHash(_ context.Context, hash string) (*store.APIKey, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.secretCalls++
	if f.findErr != nil {
		return nil, f.findErr
	}
	return f.secrets[hash], nil
}

// SetKeySecret replaces the key's secret hash in the secrets index.
func (f *fakeStore) SetKeySecret(_ context.Context, id, hash, prefix string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	k, ok := f.byID[id]
	if !ok {
		return store.ErrNotFound
	}
	for h, have := range f.secrets {
		if have == k {
			delete(f.secrets, h)
		}
	}
	f.secrets[hash] = k
	k.SecretPrefix = prefix
	return nil
}

// secretHashOf returns the secret hash stored for key id, or "".
func (f *fakeStore) secretHashOf(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for h, k := range f.secrets {
		if k.ID == id {
			return h
		}
	}
	return ""
}

func (f *fakeStore) MarkWidgetVerified(_ context.Context, keyID, id string) (store.WidgetReport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.markCalls++
	if f.markErr != nil {
		return store.WidgetReport{}, f.markErr
	}
	for i := range f.reports {
		r := &f.reports[i]
		if r.ID != id || r.APIKeyID != keyID {
			continue
		}
		if r.TokenIssuedAt == nil || (r.Verdict != "pass" && r.Verdict != "interactive") {
			return store.WidgetReport{}, store.ErrNotFound
		}
		if r.VerifiedAt != nil {
			r.ReplayCount++
			return store.WidgetReport{}, store.ErrAlreadyVerified
		}
		now := time.Now()
		r.VerifiedAt = &now
		return *r, nil
	}
	return store.WidgetReport{}, store.ErrNotFound
}

// DeleteVisitorData records the request and answers with deleteFn, or like
// the store for a selector that matched nothing.
func (f *fakeStore) DeleteVisitorData(_ context.Context, req store.DeleteRequest) (store.DeletionResult, error) {
	f.mu.Lock()
	f.deleteCalls = append(f.deleteCalls, req)
	fn := f.deleteFn
	f.mu.Unlock()
	if fn == nil {
		return store.DeletionResult{Complete: true}, nil
	}
	return fn(req)
}

func (f *fakeStore) WidgetReportCorrelation(_ context.Context, keyID, id string, window time.Duration) (store.WidgetCorrelation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.corrArgs = [3]string{keyID, id, window.String()}
	return f.correlation, f.correlationErr
}

// UpgradeWidgetReport mirrors the store: it moves the key's inconclusive,
// token-less report to verdict once, unless its request failed the edge check
// (EdgeTrusted is false); any other state is ErrNotFound.
func (f *fakeStore) UpgradeWidgetReport(_ context.Context, keyID, id, verdict string, interaction json.RawMessage, issuedAt *time.Time) (store.WidgetReport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.upgradeCalls++
	if f.upgradeErr != nil {
		return store.WidgetReport{}, f.upgradeErr
	}
	for i := range f.reports {
		r := &f.reports[i]
		if r.ID != id || r.APIKeyID != keyID || r.Verdict != "inconclusive" || r.TokenIssuedAt != nil ||
			(r.EdgeTrusted != nil && !*r.EdgeTrusted) {
			continue
		}
		r.Verdict, r.Interaction, r.TokenIssuedAt = verdict, interaction, issuedAt
		return *r, nil
	}
	return store.WidgetReport{}, store.ErrNotFound
}

// ResolveWidgetVisitor mirrors the store: the ticket's visitor, else the one
// that last showed the device hash within the window, else a new one.
func (f *fakeStore) ResolveWidgetVisitor(_ context.Context, in store.WidgetVisitorInput) (store.WidgetVisitor, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.visitorCalls = append(f.visitorCalls, in)
	if f.visitorErr != nil {
		return store.WidgetVisitor{}, f.visitorErr
	}
	rep := slices.IndexFunc(f.reports, func(r store.WidgetReport) bool { return r.ID == in.ReportID && r.APIKeyID == in.KeyID })
	if in.DeviceHash == "" || rep < 0 {
		return store.WidgetVisitor{}, store.ErrNotFound
	}
	v := store.WidgetVisitor{ID: in.NewID, Source: "new"}
	if in.TicketVisitorID != "" && f.widgetVisitors[in.TicketVisitorID] == in.KeyID {
		v = store.WidgetVisitor{ID: in.TicketVisitorID, Source: "ticket"}
	} else {
		var last time.Time
		for _, h := range f.visitorHashes {
			if h.keyID == in.KeyID && h.deviceHash == in.DeviceHash && !h.lastSeen.Before(in.Since) && h.lastSeen.After(last) {
				v, last = store.WidgetVisitor{ID: h.visitorID, Source: "fp"}, h.lastSeen
			}
		}
	}
	f.widgetVisitors[v.ID] = in.KeyID
	f.visitorHashes = append(f.visitorHashes, visitorHash{in.KeyID, v.ID, in.DeviceHash, in.Now})
	f.reports[rep].VisitorID, f.reports[rep].VisitorSource = v.ID, v.Source
	return v, nil
}
