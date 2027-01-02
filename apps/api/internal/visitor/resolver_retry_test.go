package visitor

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"nazr/api/internal/store"
)

// vanishRepo is a Repo whose RecordVisit first runs before, which a test uses
// to delete the visitor between its lookup and the recording, as retention
// or a deletion on request can.
type vanishRepo struct {
	Repo
	before func(call int, keyID, visitorID string)
	calls  int
}

func (v *vanishRepo) RecordVisit(ctx context.Context, keyID, visitorID, thumbmark string, now time.Time) (int64, int64, error) {
	v.calls++
	v.before(v.calls, keyID, visitorID)
	return v.Repo.RecordVisit(ctx, keyID, visitorID, thumbmark, now)
}

// missingRepo is the fake with the store's behaviour for a visitor that does
// not exist.
type missingRepo struct{ *fakeRepo }

func (m missingRepo) RecordVisit(ctx context.Context, keyID, id, thumb string, now time.Time) (int64, int64, error) {
	if m.visitors[keyID+"/"+id] == nil {
		return 0, 0, store.ErrNotFound
	}
	return m.fakeRepo.RecordVisit(ctx, keyID, id, thumb, now)
}

func TestResolveRetriesOnceWhenVisitorVanishes(t *testing.T) {
	f := newFake()
	id := ulid.Make().String()
	f.seed("k1", id, "tm", t0.Add(-time.Hour))
	drop := func(keyID, visitorID string) {
		delete(f.visitors, keyID+"/"+visitorID)
		for k, v := range f.markVis {
			if v == visitorID {
				delete(f.markVis, k)
				delete(f.marks, k)
			}
		}
	}

	// Deleted between GetVisitor and RecordVisit: the second attempt ignores
	// the body id, finds no thumbmark match and creates a visitor.
	repo := &vanishRepo{Repo: missingRepo{f}, before: func(call int, keyID, visitorID string) {
		if call == 1 {
			drop(keyID, visitorID)
		}
	}}
	r := newResolver(f)
	r.Repo = repo
	res, err := r.Resolve(context.Background(), "k1", id, "tm")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if !res.IsNew || res.ID != "01NEWVISITOR000000000000AA" || repo.calls != 2 {
		t.Fatalf("%+v after %d RecordVisit calls, want a new visitor after 2", res, repo.calls)
	}

	// The retry does not use the body id even when it names a visitor again:
	// another visitor holds the thumbmark and is matched.
	f = newFake()
	f.seed("k1", id, "mine", t0.Add(-time.Hour))
	other := ulid.Make().String()
	f.seed("k1", other, "tm", t0.Add(-time.Minute))
	repo = &vanishRepo{Repo: missingRepo{f}, before: func(call int, keyID, visitorID string) {
		if call == 1 {
			drop(keyID, visitorID)
		}
	}}
	r = newResolver(f)
	r.Repo = repo
	res, err = r.Resolve(context.Background(), "k1", id, "tm")
	if err != nil || res.IsNew || res.ID != other {
		t.Fatalf("%+v %v, want the thumbmark's visitor %s", res, err, other)
	}

	// Once only: a visitor that vanishes again is an error.
	f = newFake()
	f.seed("k1", id, "tm", t0.Add(-time.Hour))
	repo = &vanishRepo{Repo: missingRepo{f}, before: func(_ int, keyID, visitorID string) { drop(keyID, visitorID) }}
	r = newResolver(f)
	r.Repo = repo
	if _, err := r.Resolve(context.Background(), "k1", id, "tm"); !errors.Is(err, store.ErrNotFound) || repo.calls != 2 {
		t.Fatalf("%v after %d calls, want ErrNotFound after 2", err, repo.calls)
	}
}

// errRepo fails RecordVisit with an error that is not ErrNotFound.
type errRepo struct {
	*fakeRepo
	err   error
	calls int
}

func (e *errRepo) RecordVisit(context.Context, string, string, string, time.Time) (int64, int64, error) {
	e.calls++
	return 0, 0, e.err
}

func TestResolveDoesNotRetryOtherErrors(t *testing.T) {
	boom := errors.New("connection lost")
	repo := &errRepo{fakeRepo: newFake(), err: boom}
	r := newResolver(repo.fakeRepo)
	r.Repo = repo
	if _, err := r.Resolve(context.Background(), "k1", "", "tm"); !errors.Is(err, boom) || repo.calls != 1 {
		t.Fatalf("%v after %d calls, want the error after 1", err, repo.calls)
	}
}

// Against the real store: a visitor deleted on request between the lookup
// and the recording, and the visit after a deletion.
func TestResolveAfterDeletionIntegration(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	k, err := s.CreateKey(ctx, store.NewKey{Hash: "h1", Prefix: "p1"})
	if err != nil {
		t.Fatal(err)
	}
	newID := func() string { return ulid.Make().String() }
	r := &Resolver{Repo: s, Window: time.Hour, Now: time.Now, NewID: newID}
	const tm = "0123456789abcdef0123456789abcdef"
	first, err := r.Resolve(ctx, k.ID, "", tm)
	if err != nil || !first.IsNew {
		t.Fatalf("first: %+v %v", first, err)
	}

	// Deleted between GetVisitor and RecordVisit.
	repo := &vanishRepo{Repo: s, before: func(call int, keyID, visitorID string) {
		if call != 1 {
			return
		}
		res, err := s.DeleteVisitorData(ctx, store.DeleteRequest{KeyID: keyID, Kind: store.SelectorVisitor, Value: visitorID, Actor: store.ActorCLI})
		if err != nil || !res.Complete || res.Deleted.Visitors != 1 {
			t.Errorf("delete in flight: %+v %v", res, err)
		}
	}}
	r.Repo = repo
	second, err := r.Resolve(ctx, k.ID, first.ID, tm)
	if err != nil {
		t.Fatalf("a visitor deleted in flight made Resolve fail: %v", err)
	}
	if !second.IsNew || second.ID == first.ID || second.Sharing != 1 || second.Total != 1 {
		t.Fatalf("%+v, want a new visitor and counts of 1", second)
	}

	// The next visit still sends the deleted id, with the same thumbmark: the
	// id names nothing, so the visit is matched by thumbmark to the visitor
	// of the retry and never to the deleted one.
	r.Repo = s
	third, err := r.Resolve(ctx, k.ID, first.ID, tm)
	if err != nil || third.ID != second.ID || third.IsNew {
		t.Fatalf("%+v %v, want the visitor %s", third, err, second.ID)
	}

	// After a deletion by thumbmark, the old id and the thumbmark both name
	// nothing: a new visitor with isNew and a first_seen of now.
	if _, err := s.DeleteVisitorData(ctx, store.DeleteRequest{KeyID: k.ID, Kind: store.SelectorThumbmark, Value: tm, Actor: store.ActorCLI}); err != nil {
		t.Fatal(err)
	}
	before := time.Now().Add(-time.Second)
	fourth, err := r.Resolve(ctx, k.ID, second.ID, tm)
	if err != nil || !fourth.IsNew || fourth.ID == second.ID || fourth.ID == first.ID || fourth.FirstSeen.Before(before) || fourth.Total != 1 {
		t.Fatalf("after deletion: %+v %v", fourth, err)
	}

	// Pruned by retention between two visits: the same.
	if _, err := s.PruneVisitors(ctx, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	fifth, err := r.Resolve(ctx, k.ID, fourth.ID, tm)
	if err != nil || !fifth.IsNew || fifth.ID == fourth.ID || fifth.Sharing != 1 || fifth.Total != 1 {
		t.Fatalf("after retention: %+v %v", fifth, err)
	}
}
