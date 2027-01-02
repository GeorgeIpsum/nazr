package server

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"nazr/api/internal/store"
)

// deletionBudget is how long the deletion route works on one request. The
// server's write timeout is 30 seconds; a deletion that has not finished by
// then answers with complete false and is repeated by the caller.
const deletionBudget = 20 * time.Second

// codeTooManyVisitors is the error code of a deletion that the max_visitors
// guard refused.
const codeTooManyVisitors = "too_many_visitors"

// deletionRequest is the body of POST /admin/keys/{id}/deletions. The
// identifier travels here and never in the path or the query, so that it
// reaches no access log.
type deletionRequest struct {
	Selector *struct {
		Kind  string `json:"kind"`
		Value string `json:"value"`
	} `json:"selector"`
	MaxVisitors int  `json:"max_visitors"`
	FollowNonce bool `json:"follow_nonce"`
	DryRun      bool `json:"dry_run"`
}

// DeletionLinked is the `linked` object of a DeletionResponse.
type DeletionLinked struct {
	PageVisitors  int64 `json:"page_visitors"`
	FrameVisitors int64 `json:"frame_visitors"`
}

// DeletionResponse is the answer of the deletion route, and what the
// commands print with --json.
type DeletionResponse struct {
	DeletionID string               `json:"deletion_id,omitempty"`
	DryRun     bool                 `json:"dry_run"`
	Complete   bool                 `json:"complete"`
	Matched    bool                 `json:"matched"`
	Deleted    store.DeletionCounts `json:"deleted"`
	Linked     DeletionLinked       `json:"linked"`
}

// NewDeletionResponse is the wire form of a store result.
func NewDeletionResponse(res store.DeletionResult) DeletionResponse {
	return DeletionResponse{DeletionID: res.DeletionID, DryRun: res.DryRun, Complete: res.Complete, Matched: res.Matched,
		Deleted: res.Deleted, Linked: DeletionLinked{PageVisitors: res.LinkedPageVisitors, FrameVisitors: res.LinkedFrameVisitors}}
}

// tooManyVisitorsJSON is the 409 body of a refused deletion.
type tooManyVisitorsJSON struct {
	Error           string `json:"error"`
	Message         string `json:"message"`
	MatchedVisitors int    `json:"matched_visitors"`
}

// LogDeletion writes the `visitor data deleted` line of a completed deletion
// or key purge: the fields of its audit row and no identifier of a visitor.
func LogDeletion(logger *slog.Logger, keyID, kind, actor string, followNonce bool, requestID string, res store.DeletionResult) {
	c := res.Deleted
	attrs := []any{"deletion_id", res.DeletionID, "api_key_id", keyID, "kind", kind, "actor", actor, "follow_nonce", followNonce,
		"visitors", c.Visitors, "visitor_thumbmarks", c.VisitorThumbmarks, "events", c.Events,
		"widget_visitors", c.WidgetVisitors, "widget_visitor_hashes", c.WidgetVisitorHashes,
		"widget_reports", c.WidgetReports, "client_logs", c.ClientLogs}
	if requestID != "" {
		attrs = append(attrs, "request_id", requestID)
	}
	logger.Info("visitor data deleted", attrs...)
}

// handleDeleteVisitorData deletes what nazr holds about the visitors one
// selector names under one key. It works for at most deletionBudget; an
// unfinished deletion answers 200 with complete false and the caller repeats
// the same request. No log line of this handler carries the selector value.
func (s *server) handleDeleteVisitorData(w http.ResponseWriter, r *http.Request) {
	keyID := r.PathValue("id")
	if !store.ValidUUID(keyID) {
		writeError(w, http.StatusNotFound, codeNotFound, "no such key")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, int64(s.Cfg.BodyLimit)))
	if err != nil {
		if isTooLarge(err) {
			writeError(w, http.StatusRequestEntityTooLarge, codePayloadTooLarge, "request body too large")
			return
		}
		writeError(w, http.StatusBadRequest, codeBadRequest, "unreadable body")
		return
	}
	var req deletionRequest
	if err := json.Unmarshal(data, &req); err != nil {
		// The decoder's error can quote the body, so it is not passed on.
		writeError(w, http.StatusBadRequest, codeBadRequest, "body must be a JSON object with a selector")
		return
	}
	if req.Selector == nil {
		writeError(w, http.StatusBadRequest, codeBadRequest, `"selector" is required`)
		return
	}
	if req.MaxVisitors < 0 {
		writeError(w, http.StatusBadRequest, codeBadRequest, `"max_visitors" must be positive`)
		return
	}
	kind := req.Selector.Kind
	rid := requestIDFrom(r.Context())
	res, err := s.Store.DeleteVisitorData(r.Context(), store.DeleteRequest{
		KeyID: keyID, Kind: kind, Value: req.Selector.Value, MaxVisitors: req.MaxVisitors,
		FollowNonce: req.FollowNonce, DryRun: req.DryRun,
		Actor: store.ActorAdmin, RequestID: rid, Budget: deletionBudget,
	})
	var tooMany *store.TooManyVisitorsError
	switch {
	case errors.Is(err, store.ErrInvalidSelector):
		ReportDeletion(kind, DeletionError, store.DeletionCounts{})
		writeError(w, http.StatusBadRequest, codeBadRequest,
			`"selector" needs a kind of visitor, thumbmark, frame_visitor or device_hash and a value in that kind's format`)
	case errors.Is(err, store.ErrNotFound):
		ReportDeletion(kind, DeletionError, store.DeletionCounts{})
		writeError(w, http.StatusNotFound, codeNotFound, "no such key")
	case errors.As(err, &tooMany):
		// A refusal after the selection grew mid-run may have deleted rows.
		ReportDeletion(kind, DeletionRefused, res.Deleted)
		writeJSON(w, http.StatusConflict, tooManyVisitorsJSON{Error: codeTooManyVisitors,
			Message:         "the selector matches more visitors than max_visitors allows",
			MatchedVisitors: tooMany.Matched})
	case err != nil:
		ReportDeletion(kind, DeletionError, res.Deleted)
		s.Logger.Error("server: visitor data deletion failed", "err", err, "kind", kind, "request_id", rid)
		storeUnavailable(w, "could not delete visitor data")
	default:
		// A dry run that matched nothing is still a dry run.
		res.DryRun = req.DryRun
		switch {
		case res.DryRun:
			ReportDeletion(kind, DeletionDryRun, store.DeletionCounts{})
		case !res.Complete:
			ReportDeletion(kind, DeletionIncomplete, res.Deleted)
		case !res.Matched:
			ReportDeletion(kind, DeletionNoMatch, store.DeletionCounts{})
		default:
			ReportDeletion(kind, DeletionOK, res.Deleted)
			if res.DeletionID != "" {
				LogDeletion(s.Logger, keyID, kind, store.ActorAdmin, req.FollowNonce, rid, res)
			}
		}
		writeJSON(w, http.StatusOK, NewDeletionResponse(res))
	}
}
