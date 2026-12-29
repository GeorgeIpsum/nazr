package widgettoken

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"
)

var (
	ticketNow    = time.Unix(1_700_000_000, 0)
	ticketSecret = bytes.Repeat([]byte{1}, 32)
	testTicket   = Ticket{VisitorID: "01HXABCDEFGHJKMNPQRSTVWXYZ", Key: "6f1c2a3b-0000-4000-8000-000000000001",
		Kid: "k1", Expires: ticketNow.Unix() + 600}
)

func ticketSecretFor(kid string) ([]byte, bool) { return ticketSecret, kid == "k1" }

func TestTicketRoundTrip(t *testing.T) {
	s := MintTicket(ticketSecret, testTicket)
	if len(s) > 512 {
		t.Fatalf("ticket is %d bytes, want at most 512", len(s))
	}
	payload, _, _ := strings.Cut(s, ".")
	const want = `{"vid":"01HXABCDEFGHJKMNPQRSTVWXYZ","key":"6f1c2a3b-0000-4000-8000-000000000001","kid":"k1","exp":1700000600}`
	if got := string(b64(t, payload)); got != want {
		t.Fatalf("payload = %s, want %s", got, want)
	}
	got, err := ParseTicket(s, ticketSecretFor, ticketNow)
	if err != nil || got != testTicket {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestTicketRejects(t *testing.T) {
	good := MintTicket(ticketSecret, testTicket)
	payload, mac, _ := strings.Cut(good, ".")
	with := func(mut func(*Ticket)) string {
		tk := testTicket
		mut(&tk)
		return MintTicket(ticketSecret, tk)
	}
	// A valid ticket of exactly 512 bytes. The base64 decoder skips newlines,
	// so with one appended only the length is wrong.
	var longest string
	for n := 1; len(longest) < 512; n++ {
		longest = with(func(tk *Ticket) { tk.Key = strings.Repeat("x", n) })
	}
	if len(longest) != 512 {
		t.Fatalf("could not build a 512-byte ticket (got %d)", len(longest))
	}
	if _, err := ParseTicket(longest, ticketSecretFor, ticketNow); err != nil {
		t.Fatalf("512 bytes: %v", err)
	}
	altered := with(func(tk *Ticket) { tk.VisitorID = "01HXABCDEFGHJKMNPQRSTVWXYY" })
	alteredPayload, _, _ := strings.Cut(altered, ".")
	expires := time.Unix(testTicket.Expires, 0)

	for _, tc := range []struct {
		name string
		s    string
		now  time.Time
	}{
		{"empty", "", ticketNow},
		{"513 bytes", longest + "\n", ticketNow},
		{"no dot", payload + mac, ticketNow},
		{"two dots", good + ".", ticketNow},
		{"bad base64 payload", "!!!." + mac, ticketNow},
		{"bad base64 mac", payload + ".???", ticketNow},
		{"altered payload", alteredPayload + "." + mac, ticketNow},
		{"unknown kid", with(func(tk *Ticket) { tk.Kid = "nope" }), ticketNow},
		{"at expiry", good, expires},
		{"after expiry", good, expires.Add(time.Second)},
		{"empty visitor id", with(func(tk *Ticket) { tk.VisitorID = "" }), ticketNow},
		{"lowercase visitor id", with(func(tk *Ticket) { tk.VisitorID = strings.ToLower(tk.VisitorID) }), ticketNow},
		{"not a ulid", with(func(tk *Ticket) { tk.VisitorID = "01HXABCDEFGHJKMNPQRSTVWXYU" }), ticketNow},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := ParseTicket(tc.s, ticketSecretFor, tc.now); !errors.Is(err, ErrTicketInvalid) || got != (Ticket{}) {
				t.Fatalf("got %+v, %v, want %v", got, err, ErrTicketInvalid)
			}
		})
	}
}

func TestTicketIsNotAChallenge(t *testing.T) {
	ticket := MintTicket(ticketSecret, testTicket)
	if _, err := ParseChallenge(ticket, ticketSecretFor, ticketNow); err == nil {
		t.Fatal("a ticket parsed as a challenge")
	}
	challenge := MintChallenge(ticketSecret, Challenge{ID: testTicket.VisitorID, Expires: testTicket.Expires, Kid: "k1"})
	if _, err := ParseTicket(challenge, ticketSecretFor, ticketNow); !errors.Is(err, ErrTicketInvalid) {
		t.Fatalf("challenge as ticket: %v", err)
	}

	// The MACs alone keep them apart: a payload that is well formed for one
	// kind does not verify under the MAC of the other.
	tp, _, _ := strings.Cut(ticket, ".")
	if _, err := ParseTicket(tp+"."+enc.EncodeToString(challengeMAC(ticketSecret, tp)), ticketSecretFor, ticketNow); !errors.Is(err, ErrTicketInvalid) {
		t.Fatalf("ticket payload under a challenge MAC: %v", err)
	}
	cp, _, _ := strings.Cut(challenge, ".")
	if _, err := ParseChallenge(cp+"."+enc.EncodeToString(ticketMAC(ticketSecret, cp)), ticketSecretFor, ticketNow); !errors.Is(err, ErrChallengeBadMAC) {
		t.Fatalf("challenge payload under a ticket MAC: %v", err)
	}
}
