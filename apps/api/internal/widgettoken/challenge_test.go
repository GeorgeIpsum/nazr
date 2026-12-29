package widgettoken

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestChallengeRoundTrip(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	s1 := []byte("secret-one-secret-one-secret-one")
	c := Challenge{ID: "01HXABCDEFGHJKMNPQRSTVWXYZ", Expires: now.Unix() + 600, Bits: 18, Kid: "k1", Origin: "https://shop.example"}
	s := MintChallenge(s1, c)
	if strings.Count(s, ".") != 1 {
		t.Fatalf("want exactly one dot in %q", s)
	}
	calls := 0
	lookup := func(kid string) ([]byte, bool) {
		calls++
		if kid == "k1" {
			return s1, true
		}
		return nil, false
	}
	got, err := ParseChallenge(s, lookup, now)
	if err != nil || got != c {
		t.Fatalf("got %+v, %v", got, err)
	}
	if calls != 1 {
		t.Fatalf("secretFor called %d times, want 1", calls)
	}

	// Tampered payload: nudge one base64 character inside the id value by one
	// step (a 4 bit change in a letter of the id), so the JSON still parses
	// and the kid is intact; only the MAC can catch it.
	b := []byte(s)
	b[12]++
	calls = 0
	if _, err := ParseChallenge(string(b), lookup, now); !errors.Is(err, ErrChallengeBadMAC) {
		t.Fatalf("tampered: %v", err)
	}
	// Tampered MAC half is always a bad MAC.
	i := strings.Index(s, ".") + 1
	b = []byte(s)
	if b[i] == 'A' {
		b[i] = 'B'
	} else {
		b[i] = 'A'
	}
	calls = 0
	if _, err := ParseChallenge(string(b), lookup, now); !errors.Is(err, ErrChallengeBadMAC) {
		t.Fatalf("tampered mac: %v", err)
	}
	if calls != 1 {
		t.Fatalf("secretFor called %d times, want 1", calls)
	}
	// Payload swap with a valid-looking encoding must fail the MAC.
	other := MintChallenge(s1, Challenge{ID: "x", Expires: c.Expires, Kid: "k1"})
	forged := strings.Split(other, ".")[0] + "." + strings.Split(s, ".")[1]
	if _, err := ParseChallenge(forged, lookup, now); !errors.Is(err, ErrChallengeBadMAC) {
		t.Fatalf("forged: %v", err)
	}

	// Unknown kid.
	u := MintChallenge(s1, Challenge{ID: "x", Expires: c.Expires, Kid: "nope"})
	if _, err := ParseChallenge(u, lookup, now); !errors.Is(err, ErrChallengeUnknownKid) {
		t.Fatalf("unknown kid: %v", err)
	}
	// Expired.
	if _, err := ParseChallenge(s, lookup, time.Unix(c.Expires, 0)); !errors.Is(err, ErrChallengeExpired) {
		t.Fatalf("expired: %v", err)
	}
	// Malformed.
	for _, m := range []string{"abc", strings.Repeat("a", 1025), "a.b.c", "!!!.???"} {
		if _, err := ParseChallenge(m, lookup, now); !errors.Is(err, ErrChallengeMalformed) {
			t.Fatalf("%.10q: %v", m, err)
		}
	}
}

func TestChallengeMaxLength(t *testing.T) {
	s1 := []byte("s1")
	lookup := func(string) ([]byte, bool) { return s1, true }
	now := time.Unix(1_700_000_000, 0)
	var s string
	for n := 600; n < 800; n++ {
		s = MintChallenge(s1, Challenge{ID: strings.Repeat("x", n), Expires: now.Unix() + 600, Kid: "k1"})
		if len(s) >= MaxChallengeLen {
			break
		}
	}
	if MaxChallengeLen != 1024 || len(s) != 1024 {
		t.Fatalf("could not build a 1024-char challenge (limit %d, got %d)", MaxChallengeLen, len(s))
	}
	if _, err := ParseChallenge(s, lookup, now); err != nil {
		t.Fatalf("1024 chars: %v", err)
	}
	// Tamper the MAC: still parsed as far as the MAC check.
	if _, err := ParseChallenge(s[:1023]+"A", lookup, now); errors.Is(err, ErrChallengeMalformed) {
		t.Fatalf("1024 chars tampered: %v", err)
	}
	if _, err := ParseChallenge(s+"A", lookup, now); !errors.Is(err, ErrChallengeMalformed) {
		t.Fatalf("1025 chars: %v", err)
	}
}

func TestEmbeddingOrigin(t *testing.T) {
	for in, want := range map[string]string{
		"https://shop.example/cart?x=1": "https://shop.example",
		"http://localhost:4173/":        "http://localhost:4173",
		"":                              "",
		"garbage":                       "",
		"ftp://x":                       "",
		"https:///path":                 "",
	} {
		if got := EmbeddingOrigin(in); got != want {
			t.Errorf("EmbeddingOrigin(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestChallengeStage(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	secret := bytes.Repeat([]byte{1}, 32)
	lookup := func(string) ([]byte, bool) { return secret, true }

	c := Challenge{ID: "01HXABCDEFGHJKMNPQRSTVWXYZ", Expires: now.Unix() + 600, Bits: 22, Kid: "k1", Origin: "https://shop.example",
		Key: "6f1c2a3b-0000-4000-8000-000000000001", Stage: StageInteractive}
	got, err := ParseChallenge(MintChallenge(secret, c), lookup, now)
	if err != nil || got != c || got.Stage != "interactive" || got.Key != "6f1c2a3b-0000-4000-8000-000000000001" {
		t.Fatalf("got %+v, %v", got, err)
	}

	// A stage-less challenge keeps the 2a wire format, with the key bound
	// after the origin.
	plain := Challenge{ID: "01HXABCDEFGHJKMNPQRSTVWXYZ", Expires: 1_700_000_600, Bits: 18, Kid: "k1", Origin: "https://shop.example",
		Key: "6f1c2a3b-0000-4000-8000-000000000001"}
	s := MintChallenge(secret, plain)
	payload, _, _ := strings.Cut(s, ".")
	pb, err := enc.DecodeString(payload)
	if err != nil {
		t.Fatal(err)
	}
	const wantJSON = `{"id":"01HXABCDEFGHJKMNPQRSTVWXYZ","exp":1700000600,"bits":18,"kid":"k1","origin":"https://shop.example","key":"6f1c2a3b-0000-4000-8000-000000000001"}`
	if string(pb) != wantJSON {
		t.Fatalf("payload = %s, want %s", pb, wantJSON)
	}
	var m map[string]any
	if err := json.Unmarshal(pb, &m); err != nil {
		t.Fatal(err)
	}
	if _, has := m["stage"]; has {
		t.Fatalf("stage-less payload has a stage key: %s", pb)
	}
	// Generated once with a throwaway print of MintChallenge, then pinned
	// (regenerated 2026-10-31 when the key binding was added).
	const wantMinted = "eyJpZCI6IjAxSFhBQkNERUZHSEpLTU5QUVJTVFZXWFlaIiwiZXhwIjoxNzAwMDAwNjAwLCJiaXRzIjoxOCwia2lkIjoiazEiLCJvcmlnaW4iOiJodHRwczovL3Nob3AuZXhhbXBsZSIsImtleSI6IjZmMWMyYTNiLTAwMDAtNDAwMC04MDAwLTAwMDAwMDAwMDAwMSJ9.e7wuVtasHmAmufPwzWWRQ9GMT2aPf-13m7JiU7W7DRo"
	if s != wantMinted {
		t.Fatalf("minted = %s", s)
	}

	// A challenge without a key (minted before the binding) omits the field.
	legacy := plain
	legacy.Key = ""
	lp, _, _ := strings.Cut(MintChallenge(secret, legacy), ".")
	lb, _ := enc.DecodeString(lp)
	if string(lb) != `{"id":"01HXABCDEFGHJKMNPQRSTVWXYZ","exp":1700000600,"bits":18,"kid":"k1","origin":"https://shop.example"}` {
		t.Fatalf("legacy payload = %s", lb)
	}
}

func TestChallengeBindRoundTrip(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	secret := bytes.Repeat([]byte{1}, 32)
	c := Challenge{ID: "01HXABCDEFGHJKMNPQRSTVWXYZ", Expires: now.Unix() + 600, Bits: 22, Kid: strings.Repeat("k", 22),
		Origin: "https://" + strings.Repeat("o", 56), Key: "6f1c2a3b-0000-4000-8000-000000000001",
		Stage: StageInteractive, Bind: strings.Repeat("a", 128)}
	s := MintChallenge(secret, c)
	if len(s) > 1024 {
		t.Fatalf("challenge is %d bytes, want at most 1024", len(s))
	}
	got, err := ParseChallenge(s, func(string) ([]byte, bool) { return secret, true }, now)
	if err != nil || got != c {
		t.Fatalf("got %+v, %v", got, err)
	}
}

// challengePayload decodes the payload half of a minted challenge.
func challengePayload(t *testing.T, s string) map[string]any {
	t.Helper()
	payload, _, _ := strings.Cut(s, ".")
	var m map[string]any
	if err := json.Unmarshal(b64(t, payload), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestChallengeWithoutBind(t *testing.T) {
	m := challengePayload(t, MintChallenge([]byte("s1"), Challenge{ID: "x", Expires: 1, Kid: "k1"}))
	if _, has := m["bind"]; has {
		t.Fatalf("payload has a bind key: %v", m)
	}
}

func TestChallengeBindTamper(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	secret := bytes.Repeat([]byte{1}, 32)
	lookup := func(string) ([]byte, bool) { return secret, true }
	for name, bind := range map[string]string{"changed": "abc", "added": ""} {
		t.Run(name, func(t *testing.T) {
			s := MintChallenge(secret, Challenge{ID: "01HXABCDEFGHJKMNPQRSTVWXYZ", Expires: now.Unix() + 600, Kid: "k1", Bind: bind})
			m := challengePayload(t, s)
			m["bind"] = "evil"
			p, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			_, mac, _ := strings.Cut(s, ".")
			if _, err := ParseChallenge(enc.EncodeToString(p)+"."+mac, lookup, now); !errors.Is(err, ErrChallengeBadMAC) {
				t.Fatalf("err = %v, want %v", err, ErrChallengeBadMAC)
			}
		})
	}
}

func TestChallengeEmptyID(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	secret := []byte("s1")
	s := MintChallenge(secret, Challenge{Expires: now.Unix() + 600, Kid: "k1"})
	if _, err := ParseChallenge(s, func(string) ([]byte, bool) { return secret, true }, now); !errors.Is(err, ErrChallengeMalformed) {
		t.Fatalf("err = %v, want %v", err, ErrChallengeMalformed)
	}
}

func TestValidBind(t *testing.T) {
	for in, want := range map[string]bool{
		"a":                      true,
		strings.Repeat("a", 128): true,
		"Az09._~-":               true,
		"":                       false,
		strings.Repeat("a", 129): false,
		"a b":                    false,
		"a+b":                    false,
		"a/b":                    false,
		"a=b":                    false,
		"a%20":                   false,
		"é":                      false,
	} {
		if got := ValidBind(in); got != want {
			t.Errorf("ValidBind(%q) = %v, want %v", in, got, want)
		}
	}
}
