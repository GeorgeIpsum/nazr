package widgettoken

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"
)

// ErrTicketInvalid is returned by ParseTicket for every rejected ticket:
// callers ignore a bad ticket, whatever is wrong with it.
var ErrTicketInvalid = errors.New("widgettoken: invalid ticket")

// MaxTicketLen bounds the encoded ticket before anything is decoded.
const MaxTicketLen = 512

// ticketPrefix separates the ticket MAC from the challenge MAC, which uses
// the same secret, so neither ever verifies as the other.
const ticketPrefix = "nazr-ticket-v1:"

// Ticket is the continuity ticket the widget frame stores: it names the frame
// visitor to return to under one API key id. Field order fixes the encoded
// form.
type Ticket struct {
	VisitorID string `json:"vid"`
	Key       string `json:"key"`
	Kid       string `json:"kid"`
	Expires   int64  `json:"exp"`
}

// MintTicket returns "<payload>.<mac>", both base64url without padding. The
// payload is the JSON of t; the MAC is HMAC-SHA256 under secret over the
// ticket prefix and the encoded payload string.
func MintTicket(secret []byte, t Ticket) string {
	p, err := json.Marshal(t)
	if err != nil {
		panic("widgettoken: marshal ticket: " + err.Error())
	}
	payload := enc.EncodeToString(p)
	return payload + "." + enc.EncodeToString(ticketMAC(secret, payload))
}

func ticketMAC(secret []byte, payload string) []byte {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(ticketPrefix + payload))
	return m.Sum(nil)
}

// ParseTicket verifies s and returns the ticket. secretFor is called with the
// kid read from the payload; the MAC is checked before the expiry and the
// visitor id. A ticket is expired when now is at or past Expires. ParseTicket
// does not check Key; callers compare it with the key of the request.
func ParseTicket(s string, secretFor func(kid string) ([]byte, bool), now time.Time) (Ticket, error) {
	if len(s) > MaxTicketLen || strings.Count(s, ".") != 1 {
		return Ticket{}, ErrTicketInvalid
	}
	payload, macPart, _ := strings.Cut(s, ".")
	pb, err := enc.DecodeString(payload)
	if err != nil {
		return Ticket{}, ErrTicketInvalid
	}
	mac, err := enc.DecodeString(macPart)
	if err != nil {
		return Ticket{}, ErrTicketInvalid
	}
	var t Ticket
	if err := json.Unmarshal(pb, &t); err != nil {
		return Ticket{}, ErrTicketInvalid
	}
	secret, ok := secretFor(t.Kid)
	if !ok || !hmac.Equal(mac, ticketMAC(secret, payload)) {
		return Ticket{}, ErrTicketInvalid
	}
	if now.Unix() >= t.Expires || !canonicalULID(t.VisitorID) {
		return Ticket{}, ErrTicketInvalid
	}
	return t, nil
}

// canonicalULID reports whether s is a ULID in its uppercase form.
func canonicalULID(s string) bool {
	id, err := ulid.ParseStrict(s)
	return err == nil && id.String() == s
}
