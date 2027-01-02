package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"nazr/api/internal/store"
)

// The Redis tests use NAZR_TEST_REDIS_URL when it is set, else a Redis
// container started on first use. Without either they skip, or fail when
// NAZR_TEST_REQUIRE_DB=1, the rule the store tests follow for Postgres. Every
// test uses its own random key names and removes them, so a shared Redis is
// neither flushed nor disturbed.
var (
	redisOnce sync.Once
	redisURL  string
	redisErr  error
	redisCtr  testcontainers.Container
)

func TestMain(m *testing.M) {
	code := m.Run()
	if redisCtr != nil {
		_ = testcontainers.TerminateContainer(redisCtr)
	}
	os.Exit(code)
}

func startRedis() {
	if u := os.Getenv("NAZR_TEST_REDIS_URL"); u != "" {
		redisURL = u
		return
	}
	defer func() {
		if r := recover(); r != nil { // testcontainers panics without Docker
			redisErr = fmt.Errorf("docker unavailable: %v", r)
		}
	}()
	ctx := context.Background()
	// EXPIRE NX, which the limiter uses, needs Redis 7 or later.
	ctr, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        "redis:8-alpine",
			ExposedPorts: []string{"6379/tcp"},
			WaitingFor:   wait.ForListeningPort("6379/tcp").WithStartupTimeout(90 * time.Second),
		},
		Started: true,
	})
	if err != nil {
		redisErr = fmt.Errorf("start redis container: %w", err)
		return
	}
	redisCtr = ctr
	endpoint, err := ctr.PortEndpoint(ctx, "6379/tcp", "redis")
	if err != nil {
		redisErr = err
		return
	}
	redisURL = endpoint
}

// newRedis returns a client on the test Redis, closed when the test ends.
func newRedis(t *testing.T) *redis.Client {
	t.Helper()
	redisOnce.Do(startRedis)
	if redisErr != nil {
		if os.Getenv("NAZR_TEST_REQUIRE_DB") == "1" {
			t.Fatalf("redis required but unavailable: %v", redisErr)
		}
		t.Skipf("redis unavailable: %v", redisErr)
	}
	opts, err := redis.ParseURL(redisURL)
	if err != nil {
		t.Fatalf("parse %q: %v", redisURL, err)
	}
	rdb := redis.NewClient(opts)
	t.Cleanup(func() { _ = rdb.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := rdb.Ping(ctx).Err(); err != nil {
		if os.Getenv("NAZR_TEST_REQUIRE_DB") == "1" {
			t.Fatalf("redis required but unreachable: %v", err)
		}
		t.Skipf("redis unreachable: %v", err)
	}
	return rdb
}

// uniq returns a random name, so tests sharing a Redis never collide.
func uniq(t *testing.T) string {
	t.Helper()
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	return "test-" + hex.EncodeToString(b[:])
}

// limiterKey is the counter name redisLimiter uses for key at t.
func limiterKey(key string, at time.Time) string {
	return fmt.Sprintf("nazr:rl:%s:%d", key, at.Unix()/60)
}

func TestRedisLimiterEnforcesLimit(t *testing.T) {
	rdb := newRedis(t)
	ctx := context.Background()
	// Ten seconds into a minute: fifty remain.
	now := time.Unix(1_800_000_000-1_800_000_000%60+10, 0)
	l := &redisLimiter{rdb: rdb, now: func() time.Time { return now }}
	key, other := uniq(t), uniq(t)
	start := now // now moves on below
	t.Cleanup(func() {
		rdb.Del(context.Background(), limiterKey(key, start), limiterKey(other, start), limiterKey(key, start.Add(time.Minute)))
	})

	const perMinute = 5
	for i := range perMinute {
		ok, retry, err := l.Allow(ctx, key, perMinute)
		if err != nil || !ok || retry != 0 {
			t.Fatalf("request %d: ok=%v retry=%v err=%v", i+1, ok, retry, err)
		}
	}
	ok, retry, err := l.Allow(ctx, key, perMinute)
	if err != nil || ok {
		t.Fatalf("request %d: ok=%v err=%v, want denied", perMinute+1, ok, err)
	}
	if retry != 50*time.Second {
		t.Fatalf("retry %v, want the 50s left in the window", retry)
	}
	// Another key has its own counter.
	if ok, _, err := l.Allow(ctx, other, perMinute); err != nil || !ok {
		t.Fatalf("other key: ok=%v err=%v", ok, err)
	}
	// Denied requests are counted too.
	if n, err := rdb.Get(ctx, limiterKey(key, now)).Int(); err != nil || n != perMinute+1 {
		t.Fatalf("counter %d (%v), want %d", n, err, perMinute+1)
	}
	// Later in the same minute it stays denied, with less to wait.
	now = now.Add(45 * time.Second)
	if ok, retry, _ := l.Allow(ctx, key, perMinute); ok || retry != 5*time.Second {
		t.Fatalf("same minute: ok=%v retry=%v", ok, retry)
	}
	// The next minute is a new counter.
	now = now.Add(5 * time.Second)
	if ok, retry, err := l.Allow(ctx, key, perMinute); err != nil || !ok || retry != 0 {
		t.Fatalf("new minute: ok=%v retry=%v err=%v", ok, retry, err)
	}
	if n, err := rdb.Get(ctx, limiterKey(key, now)).Int(); err != nil || n != 1 {
		t.Fatalf("new minute counter %d (%v), want 1", n, err)
	}
}

// The counter expires 60 seconds after its first request, and later requests
// do not push the expiry back (EXPIRE NX).
func TestRedisLimiterCounterExpires(t *testing.T) {
	rdb := newRedis(t)
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	l := &redisLimiter{rdb: rdb, now: func() time.Time { return now }}
	key := uniq(t)
	rk := limiterKey(key, now)
	t.Cleanup(func() { rdb.Del(context.Background(), rk) })

	if _, _, err := l.Allow(ctx, key, 100); err != nil {
		t.Fatal(err)
	}
	ttl, err := rdb.TTL(ctx, rk).Result()
	if err != nil || ttl <= 0 || ttl > 60*time.Second {
		t.Fatalf("ttl %v (%v), want within (0, 60s]", ttl, err)
	}
	// Shorten the expiry by hand: a later request must leave it alone.
	if err := rdb.Expire(ctx, rk, 5*time.Second).Err(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := l.Allow(ctx, key, 100); err != nil {
		t.Fatal(err)
	}
	ttl, err = rdb.TTL(ctx, rk).Result()
	if err != nil || ttl <= 0 || ttl > 5*time.Second {
		t.Fatalf("ttl %v (%v) after a second request: the expiry was reset", ttl, err)
	}
}

// Two limiters on connections of their own share one counter: requests that
// alternate between them are limited together. Limited apart, each would
// allow two of its three.
func TestRedisLimiterSharedBetweenInstances(t *testing.T) {
	rdbA, rdbB := newRedis(t), newRedis(t)
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	clock := func() time.Time { return now }
	limiters := []*redisLimiter{{rdb: rdbA, now: clock}, {rdb: rdbB, now: clock}}
	key := uniq(t)
	t.Cleanup(func() { rdbA.Del(context.Background(), limiterKey(key, now)) })

	var allowed [2]int
	for i := range 6 {
		ok, retry, err := limiters[i%2].Allow(ctx, key, 2)
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			allowed[i%2]++
		} else if retry <= 0 || retry > time.Minute {
			t.Fatalf("request %d: retry %v", i+1, retry)
		}
	}
	if allowed != [2]int{1, 1} {
		t.Fatalf("allowed per instance %v at 2 per minute, want one each: the first two requests", allowed)
	}
	if n, err := rdbB.Get(ctx, limiterKey(key, now)).Int(); err != nil || n != 6 {
		t.Fatalf("shared counter %d (%v), want 6", n, err)
	}
}

// NewRedisLimiter runs on the wall clock: the counter is named for the
// current minute.
func TestNewRedisLimiterUsesWallClock(t *testing.T) {
	rdb := newRedis(t)
	ctx := context.Background()
	key := uniq(t)
	before := time.Now()
	t.Cleanup(func() {
		rdb.Del(context.Background(), limiterKey(key, before), limiterKey(key, before.Add(time.Minute)))
	})
	if ok, retry, err := NewRedisLimiter(rdb).Allow(ctx, key, 1); err != nil || !ok || retry != 0 {
		t.Fatalf("ok=%v retry=%v err=%v", ok, retry, err)
	}
	// The minute may have turned between the two clock readings.
	n, err := rdb.Exists(ctx, limiterKey(key, before), limiterKey(key, time.Now())).Result()
	if err != nil || n == 0 {
		t.Fatalf("no counter for the current minute: %d (%v)", n, err)
	}
}

// A Redis that cannot be reached is an error from the limiter, and the
// middleware allows the request.
func TestRedisLimiterErrorFailsOpen(t *testing.T) {
	rdb := newRedis(t)
	opts := *rdb.Options()
	closed := redis.NewClient(&opts)
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}
	l := NewRedisLimiter(closed)
	if ok, _, err := l.Allow(context.Background(), uniq(t), 1); err == nil || ok {
		t.Fatalf("closed client: ok=%v err=%v, want an error", ok, err)
	}
	r := &fakeResolver{key: &store.APIKey{ID: uniq(t)}}
	reached := 0
	h := Middleware(r, l, 1, nil)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached++ }))
	for i := range 3 { // over the rate of 1: nothing is enforced while Redis is down
		if rr := doReq(h, map[string]string{"x-api-key": testKey}); rr.Code != 200 {
			t.Fatalf("request %d: status %d (%s), want 200 (fail open)", i+1, rr.Code, rr.Body)
		}
	}
	if reached != 3 || r.touched != 3 {
		t.Fatalf("handler reached %d times, key touched %d times", reached, r.touched)
	}
}

// The middleware enforces the key's rate through Redis.
func TestMiddlewareWithRedisLimiter(t *testing.T) {
	rdb := newRedis(t)
	now := time.Unix(1_800_000_000-1_800_000_000%60+20, 0)
	id := uniq(t)
	t.Cleanup(func() { rdb.Del(context.Background(), limiterKey(id, now)) })
	two := 2
	r := &fakeResolver{key: &store.APIKey{ID: id, RateLimitPerMinute: &two}}
	l := &redisLimiter{rdb: rdb, now: func() time.Time { return now }}
	h := Middleware(r, l, 600, nil)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	hk := map[string]string{"x-api-key": testKey}
	if a, b := doReq(h, hk).Code, doReq(h, hk).Code; a != 200 || b != 200 {
		t.Fatalf("first two: %d %d", a, b)
	}
	rr := doReq(h, hk)
	if rr.Code != 429 || errCode(t, rr) != "rate_limited" || rr.Header().Get("Retry-After") != "40" {
		t.Fatalf("third: %d Retry-After %q (%s)", rr.Code, rr.Header().Get("Retry-After"), rr.Body)
	}
	if r.touched != 2 {
		t.Fatalf("touched %d, want 2", r.touched)
	}
}

func TestKeyCacheSharedThroughRedis(t *testing.T) {
	rdb := newRedis(t)
	ctx := context.Background()
	hash := uniq(t)
	rk := "nazr:key:" + hash
	t.Cleanup(func() { rdb.Del(context.Background(), rk) })

	seven := 7
	created := time.Date(2026, 10, 22, 9, 0, 0, 0, time.UTC)
	revoked := created.Add(time.Hour)
	want := &store.APIKey{ID: "id-" + hash, Prefix: "abcdefgh", Label: "shop", AllowedOrigins: []string{"https://a.example", "https://*.b.example"},
		RateLimitPerMinute: &seven, CreatedAt: created, RevokedAt: &revoked, SecretPrefix: "ijklmnop"}
	ra := &mapResolver{keys: map[string]*store.APIKey{hash: want}}
	rb := &mapResolver{keys: map[string]*store.APIKey{hash: want}}
	a, b := NewKeyCache(time.Minute, rdb), NewKeyCache(time.Minute, rdb)

	if k, err := a.resolve(ctx, ra, hash); err != nil || k != want {
		t.Fatalf("A: %v %v", k, err)
	}
	if ra.finds != 1 {
		t.Fatalf("A resolver calls %d", ra.finds)
	}
	ttl, err := rdb.TTL(ctx, rk).Result()
	if err != nil || ttl <= 0 || ttl > time.Minute {
		t.Fatalf("redis entry ttl %v (%v), want within (0, 1m]", ttl, err)
	}

	// B has never seen the key: it is served from Redis, every field intact.
	got, err := b.resolve(ctx, rb, hash)
	if err != nil || got == nil {
		t.Fatalf("B: %v %v", got, err)
	}
	if rb.finds != 0 {
		t.Fatalf("B asked its resolver %d times, want 0 (served from Redis)", rb.finds)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("B got %+v, want %+v", got, want)
	}

	// Invalidate on A removes the entry from Redis, so a replica that has not
	// cached the key in process goes back to the store.
	a.Invalidate(hash)
	if n, err := rdb.Exists(ctx, rk).Result(); err != nil || n != 0 {
		t.Fatalf("redis entry still there after Invalidate: %d (%v)", n, err)
	}
	rc := &mapResolver{keys: map[string]*store.APIKey{hash: want}}
	c := NewKeyCache(time.Minute, rdb)
	if k, err := c.resolve(ctx, rc, hash); err != nil || k != want || rc.finds != 1 {
		t.Fatalf("C after Invalidate: %v %v, resolver calls %d (want 1)", k, err, rc.finds)
	}
	if k, err := a.resolve(ctx, ra, hash); err != nil || k == nil || ra.finds != 1 {
		// C wrote the entry back, so A reads Redis and not its resolver.
		t.Fatalf("A after Invalidate: %v %v, resolver calls %d (want 1)", k, err, ra.finds)
	}
	// B still holds its in-process copy: Invalidate reaches another replica's
	// memory only when that copy's TTL runs out.
	rdb.Del(ctx, rk)
	if k, _ := b.resolve(ctx, rb, hash); k == nil || rb.finds != 0 {
		t.Fatalf("B lost its in-process copy: %v, resolver calls %d", k, rb.finds)
	}
}

// An unknown key is remembered in process only: nothing is written to Redis,
// so another replica is not told a key does not exist.
func TestKeyCacheUnknownNotWrittenToRedis(t *testing.T) {
	rdb := newRedis(t)
	ctx := context.Background()
	hash := uniq(t)
	rk := "nazr:key:" + hash
	t.Cleanup(func() { rdb.Del(context.Background(), rk) })
	ra := &mapResolver{keys: map[string]*store.APIKey{}}
	a := NewKeyCache(time.Minute, rdb)
	for range 2 {
		if k, err := a.resolve(ctx, ra, hash); k != nil || err != nil {
			t.Fatalf("%v %v", k, err)
		}
	}
	if ra.finds != 1 {
		t.Fatalf("resolver calls %d, want 1", ra.finds)
	}
	if n, err := rdb.Exists(ctx, rk).Result(); err != nil || n != 0 {
		t.Fatalf("an unknown key was written to Redis: %d (%v)", n, err)
	}
	// A replica that has the key in its store resolves it at once.
	rb := &mapResolver{keys: map[string]*store.APIKey{hash: {ID: "id1"}}}
	if k, err := NewKeyCache(time.Minute, rdb).resolve(ctx, rb, hash); err != nil || k == nil {
		t.Fatalf("B: %v %v", k, err)
	}
}

// With Redis down the cache falls back to the resolver and still caches in
// process.
func TestKeyCacheRedisDown(t *testing.T) {
	rdb := newRedis(t)
	opts := *rdb.Options()
	closed := redis.NewClient(&opts)
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}
	hash := uniq(t)
	r := &mapResolver{keys: map[string]*store.APIKey{hash: {ID: "id1"}}}
	c := NewKeyCache(time.Minute, closed)
	for range 2 {
		if k, err := c.resolve(context.Background(), r, hash); err != nil || k == nil {
			t.Fatalf("%v %v", k, err)
		}
	}
	if r.finds != 1 {
		t.Fatalf("resolver calls %d, want 1", r.finds)
	}
	c.Invalidate(hash) // must not panic or block for long
}
