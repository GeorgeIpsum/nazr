package server

import (
	"context"
	"net/http"
	"time"

	"nazr/api/internal/store"
	"nazr/api/internal/widgettoken"

	"github.com/oklog/ulid/v2"
)

// visitorTimeout is short: the visitor is optional, and getDeviceProof gives up on the whole report after 10 s.
const visitorTimeout = 2 * time.Second

// issueWidgetToken completes out, a passing outcome whose report ch.ID is
// stored: it resolves the frame visitor of out.Fingerprint, signs the token
// and, when there is one, names the visitor and adds a fresh ticket. ticket is
// the one the client sent, if any. Without an active signing key no token can
// be issued, so no visitor is resolved.
func (s *server) issueWidgetToken(r *http.Request, keyID string, ch widgettoken.Challenge, now time.Time, ticket string, out widgetOutcome) widgetOutcome {
	var v store.WidgetVisitor
	if _, ok := s.Signing.Active(now); ok {
		v = s.resolveWidgetVisitor(r.Context(), keyID, ch.ID, out.Fingerprint, ticket, now)
	}
	out.Token = s.signWidgetToken(r, keyID, ch, now, out.Verdict,
		tokenSubject{Fingerprint: out.Fingerprint, VisitorID: v.ID, VisitorSource: v.Source})
	if out.Token != "" {
		out.VisitorID, out.Ticket = v.ID, s.mintVisitorTicket(keyID, v.ID, now)
	}
	return out
}

// resolveWidgetVisitor finds or creates the frame visitor of a stored report,
// by the client's ticket when it is valid for keyID, else by deviceHash. It is
// the zero value for a report without a device hash and, logged, on a store
// error: the token is then issued without a visitor.
func (s *server) resolveWidgetVisitor(ctx context.Context, keyID, reportID, deviceHash, ticket string, now time.Time) store.WidgetVisitor {
	if deviceHash == "" {
		return store.WidgetVisitor{}
	}
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), visitorTimeout)
	defer cancel()
	v, err := s.Store.ResolveWidgetVisitor(sctx, store.WidgetVisitorInput{
		KeyID: keyID, ReportID: reportID, DeviceHash: deviceHash, TicketVisitorID: s.ticketVisitor(keyID, ticket, now),
		NewID: ulid.Make().String(), Since: now.Add(-s.Cfg.VisitorMatchWindow), Now: now,
	})
	if err != nil {
		storeErrorsTotal.WithLabelValues(opResolveWidgetVisitor).Inc()
		s.Logger.Error("server: resolve widget visitor failed", "err", err, "request_id", requestIDFrom(ctx))
		return store.WidgetVisitor{}
	}
	return v
}

// ticketVisitor returns the visitor a client's ticket names, or "" when the
// switch is off or the ticket is absent, invalid or not for exactly keyID.
func (s *server) ticketVisitor(keyID, ticket string, now time.Time) string {
	if !s.Cfg.WidgetVisitorTicket || ticket == "" || len(ticket) > widgettoken.MaxTicketLen {
		return ""
	}
	t, err := widgettoken.ParseTicket(ticket, func(kid string) ([]byte, bool) {
		k, ok := s.Signing.Lookup(kid)
		return k.Secret, ok
	}, now)
	if err != nil || t.Key != keyID {
		return ""
	}
	return t.VisitorID
}

// mintVisitorTicket returns a continuity ticket for visitorID under keyID,
// valid for the visitor match window, or "" when the switch is off, there is
// no visitor or no signing key is active.
func (s *server) mintVisitorTicket(keyID, visitorID string, now time.Time) string {
	if !s.Cfg.WidgetVisitorTicket || visitorID == "" {
		return ""
	}
	active, ok := s.Signing.Active(now)
	if !ok {
		return ""
	}
	return widgettoken.MintTicket(active.Secret, widgettoken.Ticket{VisitorID: visitorID, Key: keyID,
		Kid: active.Kid, Expires: now.Add(s.Cfg.VisitorMatchWindow).Unix()})
}
