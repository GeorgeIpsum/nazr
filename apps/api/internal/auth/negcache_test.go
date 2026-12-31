package auth

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"testing"
	"time"

	"nazr/api/internal/store"
)

// mapResolver resolves keys and secrets by hash and counts the lookups.
type mapResolver struct {
	mu      sync.Mutex
	keys    map[string]*store.APIKey
	secrets map[string]*store.APIKey
	err     error
	finds   int // FindKeyByHash calls
	secFind int // FindKeyBySecretHash calls
}

func (m *mapResolver) FindKeyByHash(_ context.Context, hash string) (*store.APIKey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.finds++
	if m.err != nil {
		return nil, m.err
	}
	return m.keys[hash], nil
}

func (m *mapResolver) FindKeyBySecretHash(_ context.Context, hash string) (*store.APIKey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.secFind++
	if m.err != nil {
		return nil, m.err
	}
	return m.secrets[hash], nil
}

func (m *mapResolver) TouchKey(context.Context, string) error { return nil }

type recordingLimiter struct {
	key  string
	rate int
	ok   bool
	wait time.Duration
	err  error
}

func (r *recordingLimiter) Allow(_ context.Context, key string, perMinute int) (bool, time.Duration, error) {
	r.key, r.rate = key, perMinute
	return r.ok, r.wait, r.err
}

func TestAllowKey(t *testing.T) {
	five := 5
	boom := errors.New("redis down")
	for _, tc := range []struct {
		name     string
		key      *store.APIKey
		def      int
		lim      recordingLimiter
		wantRate int
	}{
		{"default rate when the key has none", &store.APIKey{ID: "k1"}, 600, recordingLimiter{ok: true}, 600},
		{"the key's own rate wins", &store.APIKey{ID: "k2", RateLimitPerMinute: &five}, 600, recordingLimiter{ok: true}, 5},
		{"the key's rate wins when it is above the default", &store.APIKey{ID: "k3", RateLimitPerMinute: &five}, 1, recordingLimiter{ok: true}, 5},
		{"denied with retry", &store.APIKey{ID: "k4"}, 10, recordingLimiter{wait: 17 * time.Second}, 10},
		{"limiter error is returned, not decided", &store.APIKey{ID: "k5"}, 10, recordingLimiter{err: boom}, 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lim := tc.lim
			ok, retry, err := AllowKey(context.Background(), &lim, tc.key, tc.def)
			if ok != tc.lim.ok || retry != tc.lim.wait || err != tc.lim.err {
				t.Fatalf("got ok=%v retry=%v err=%v, want the limiter's ok=%v retry=%v err=%v", ok, retry, err, tc.lim.ok, tc.lim.wait, tc.lim.err)
			}
			if lim.key != tc.key.ID || lim.rate != tc.wantRate {
				t.Fatalf("limiter asked for %q at %d, want %q at %d", lim.key, lim.rate, tc.key.ID, tc.wantRate)
			}
		})
	}
}

func TestKeyCacheNegativeLookup(t *testing.T) {
	now := time.Unix(1000, 0)
	c := NewKeyCache(time.Minute, nil)
	c.now = func() time.Time { return now }
	r := &mapResolver{keys: map[string]*store.APIKey{}}
	ctx := context.Background()

	for i := range 3 {
		if k, err := c.resolve(ctx, r, "unknown"); k != nil || err != nil {
			t.Fatalf("lookup %d: %v %v", i, k, err)
		}
	}
	if r.finds != 1 {
		t.Fatalf("resolver asked %d times for a repeated unknown hash, want 1", r.finds)
	}

	// Just before the TTL the entry still answers; at the TTL it has expired.
	now = now.Add(negCacheTTL - time.Nanosecond)
	if _, _ = c.resolve(ctx, r, "unknown"); r.finds != 1 {
		t.Fatalf("entry gone before its TTL: %d resolver calls", r.finds)
	}
	now = now.Add(time.Nanosecond)
	if _, _ = c.resolve(ctx, r, "unknown"); r.finds != 2 {
		t.Fatalf("entry outlived its TTL: %d resolver calls, want 2", r.finds)
	}

	// A lookup does not extend the life of an entry: it expires negCacheTTL
	// after the resolver was last asked.
	now = now.Add(negCacheTTL / 2)
	_, _ = c.resolve(ctx, r, "unknown")
	now = now.Add(negCacheTTL / 2)
	if _, _ = c.resolve(ctx, r, "unknown"); r.finds != 3 {
		t.Fatalf("a lookup extended the entry: %d resolver calls, want 3", r.finds)
	}
}

func TestKeyCacheNegativeErrorNotCached(t *testing.T) {
	c := NewKeyCache(time.Minute, nil)
	r := &mapResolver{keys: map[string]*store.APIKey{}, err: errors.New("db")}
	ctx := context.Background()
	if _, err := c.resolve(ctx, r, "h"); err == nil {
		t.Fatal("error swallowed")
	}
	r.err = nil
	r.keys["h"] = &store.APIKey{ID: "id1"}
	if k, err := c.resolve(ctx, r, "h"); err != nil || k == nil || k.ID != "id1" {
		t.Fatalf("after the store recovered: %v %v", k, err)
	}
	if r.finds != 2 {
		t.Fatalf("resolver calls %d, want 2", r.finds)
	}
}

// Random unknown values fill only the negative list: it is bounded on its
// own, and the existing keys keep their places.
func TestKeyCacheNegativeBoundedApartFromKeys(t *testing.T) {
	now := time.Unix(1000, 0)
	c := NewKeyCache(time.Minute, nil)
	c.now = func() time.Time { return now }
	c.cap = 2
	c.negKeys = newNegCache(3, negCacheTTL)
	r := &mapResolver{keys: map[string]*store.APIKey{"real1": {ID: "a"}, "real2": {ID: "b"}}}
	ctx := context.Background()
	for _, h := range []string{"real1", "real2"} {
		if k, _ := c.resolve(ctx, r, h); k == nil {
			t.Fatalf("%s not resolved", h)
		}
	}
	base := r.finds
	for i := range 50 {
		if k, _ := c.resolve(ctx, r, "junk"+strconv.Itoa(i)); k != nil {
			t.Fatal("junk resolved")
		}
	}
	if got := c.negKeys.len(); got != 3 {
		t.Fatalf("negative list holds %d entries, want its bound 3", got)
	}
	if c.ll.Len() != 2 {
		t.Fatalf("positive list holds %d entries, want 2", c.ll.Len())
	}
	before := r.finds
	if before-base != 50 {
		t.Fatalf("resolver calls for junk %d, want 50", before-base)
	}
	for _, h := range []string{"real1", "real2"} {
		if k, _ := c.resolve(ctx, r, h); k == nil {
			t.Fatalf("%s evicted by unknown values", h)
		}
	}
	if r.finds != before {
		t.Fatalf("real keys went back to the resolver (%d calls): unknown values evicted them", r.finds-before)
	}
	// The three most recent unknown values are remembered, older ones are not.
	_, _ = c.resolve(ctx, r, "junk49")
	_, _ = c.resolve(ctx, r, "junk47")
	if r.finds != before {
		t.Fatalf("recent unknown values were evicted: %d calls", r.finds-before)
	}
	if _, _ = c.resolve(ctx, r, "junk0"); r.finds != before+1 {
		t.Fatalf("the oldest unknown value was kept past the bound: %d calls", r.finds-before)
	}
}

func TestKeyCacheInvalidateForgetsUnknown(t *testing.T) {
	c := NewKeyCache(time.Minute, nil)
	r := &mapResolver{keys: map[string]*store.APIKey{}}
	ctx := context.Background()
	_, _ = c.resolve(ctx, r, "h")
	r.keys["h"] = &store.APIKey{ID: "id1"}
	if k, _ := c.resolve(ctx, r, "h"); k != nil {
		t.Fatal("the unknown entry should still answer")
	}
	c.Invalidate("h")
	if k, _ := c.resolve(ctx, r, "h"); k == nil || k.ID != "id1" {
		t.Fatalf("after Invalidate: %v", k)
	}
}

func TestResolveNilCacheAlwaysAsks(t *testing.T) {
	var c *KeyCache
	r := &mapResolver{keys: map[string]*store.APIKey{}}
	for range 2 {
		if k, err := c.resolve(context.Background(), r, "h"); k != nil || err != nil {
			t.Fatalf("%v %v", k, err)
		}
		if k, err := LookupSecret(context.Background(), nil, r, "s"); k != nil || err != nil {
			t.Fatalf("%v %v", k, err)
		}
	}
	if r.finds != 2 || r.secFind != 2 {
		t.Fatalf("calls %d %d, want 2 2", r.finds, r.secFind)
	}
}

// The middleware answers a repeated unknown key from the negative list, and
// LookupKey shares it.
func TestMiddlewareUnknownKeyCached(t *testing.T) {
	r := &mapResolver{keys: map[string]*store.APIKey{}}
	c := NewKeyCache(time.Minute, nil)
	h := Middleware(r, NewMemoryLimiter(time.Now), 600, c)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("an unknown key reached the handler")
	}))
	for range 3 {
		rr := doReq(h, map[string]string{"x-api-key": testKey})
		if rr.Code != 403 || errCode(t, rr) != "unauthorized" {
			t.Fatalf("status %d (%s)", rr.Code, rr.Body)
		}
	}
	if k, err := LookupKey(context.Background(), c, r, testKey); k != nil || err != nil {
		t.Fatalf("LookupKey %v %v", k, err)
	}
	if r.finds != 1 {
		t.Fatalf("resolver calls %d, want 1", r.finds)
	}
}

func TestLookupSecret(t *testing.T) {
	now := time.Unix(1000, 0)
	c := NewKeyCache(time.Minute, nil)
	c.now = func() time.Time { return now }
	real := &store.APIKey{ID: "id1"}
	r := &mapResolver{secrets: map[string]*store.APIKey{"known": real}, keys: map[string]*store.APIKey{}}
	ctx := context.Background()

	// A known secret is read from the resolver every time.
	for i := range 3 {
		if k, err := LookupSecret(ctx, c, r, "known"); k != real || err != nil {
			t.Fatalf("known %d: %v %v", i, k, err)
		}
	}
	if r.secFind != 3 {
		t.Fatalf("known secret: %d resolver calls, want 3 (never cached)", r.secFind)
	}
	// So a secret that stops existing stops resolving on the next call.
	delete(r.secrets, "known")
	if k, _ := LookupSecret(ctx, c, r, "known"); k != nil {
		t.Fatal("a removed secret still resolves")
	}

	r.secFind = 0
	for range 3 {
		if k, err := LookupSecret(ctx, c, r, "unknown"); k != nil || err != nil {
			t.Fatalf("unknown: %v %v", k, err)
		}
	}
	if r.secFind != 1 {
		t.Fatalf("unknown secret: %d resolver calls, want 1", r.secFind)
	}
	now = now.Add(negCacheTTL)
	if _, _ = LookupSecret(ctx, c, r, "unknown"); r.secFind != 2 {
		t.Fatalf("entry outlived its TTL: %d resolver calls", r.secFind)
	}

	// Secret hashes and key hashes are remembered apart.
	if _, _ = c.resolve(ctx, r, "unknown"); r.finds != 1 {
		t.Fatalf("an unknown secret hash answered a key lookup: %d key lookups", r.finds)
	}
	c.negSecrets = newNegCache(2, negCacheTTL)
	for i := range 10 {
		_, _ = LookupSecret(ctx, c, r, "s"+strconv.Itoa(i))
	}
	if got := c.negSecrets.len(); got != 2 {
		t.Fatalf("secret list holds %d entries, want its bound 2", got)
	}
	if got := c.negKeys.len(); got != 1 {
		t.Fatalf("unknown secrets changed the key list: %d entries", got)
	}

	// An error is returned and not remembered.
	r.err = errors.New("db")
	if _, err := LookupSecret(ctx, c, r, "e"); err == nil {
		t.Fatal("error swallowed")
	}
	r.err = nil
	r.secrets["e"] = real
	if k, _ := LookupSecret(ctx, c, r, "e"); k != real {
		t.Fatal("an error was remembered as unknown")
	}
}

// Lookups, unknown and known, and Invalidate run concurrently on one cache
// (the race detector checks the locking), and the bounds hold throughout.
func TestKeyCacheNegativeConcurrent(t *testing.T) {
	c := NewKeyCache(time.Minute, nil)
	c.negKeys = newNegCache(8, negCacheTTL)
	c.negSecrets = newNegCache(8, negCacheTTL)
	r := &mapResolver{keys: map[string]*store.APIKey{"real": {ID: "a"}}, secrets: map[string]*store.APIKey{}}
	ctx := context.Background()
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 200 {
				h := "junk" + strconv.Itoa((g*7+i)%32)
				if k, err := c.resolve(ctx, r, h); k != nil || err != nil {
					t.Errorf("key %s: %v %v", h, k, err)
					return
				}
				if k, err := LookupSecret(ctx, c, r, h); k != nil || err != nil {
					t.Errorf("secret %s: %v %v", h, k, err)
					return
				}
				if k, err := c.resolve(ctx, r, "real"); k == nil || err != nil {
					t.Errorf("real key: %v %v", k, err)
					return
				}
				if i%50 == 0 {
					c.Invalidate(h)
				}
			}
		}()
	}
	wg.Wait()
	if k, s := c.negKeys.len(), c.negSecrets.len(); k > 8 || s > 8 {
		t.Fatalf("lists hold %d and %d entries, over their bound of 8", k, s)
	}
}
