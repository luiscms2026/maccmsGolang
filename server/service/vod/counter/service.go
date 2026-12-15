package counter

import (
	"context"
	"strconv"
	"time"
)

// Service implements the D02 vod counter entry (v11 VodCounterService): the
// visibility-gated hit echo and the legacy total-only increment.
type Service struct {
	visibility VisibilityStore
	snapshots  SnapshotStore
	buffer     Buffer
	now        func() time.Time
}

// New returns a Service backed by the given visibility store, snapshot store
// and counter buffer. Echo timestamps use time.Now; tests may override the
// unexported now field.
func New(visibility VisibilityStore, snapshots SnapshotStore, buffer Buffer) *Service {
	return &Service{visibility: visibility, snapshots: snapshots, buffer: buffer, now: time.Now}
}

// Hit implements POST /api/vods/{id}/hit (v11 VodCounterService::hit): only a
// visible film (status==1 AND recycled_at IS NULL) is counted; an invisible or
// missing film returns ErrNotFound (HTTP 404, code not_found). The returned
// Counts is the four-segment echo: the persisted snapshot read BEFORE the
// increment, plus the pending buffered increment, plus this hit, rolled by
// day/week/month.
//
// The increment is buffered (not written to the table); a Flush over NameHits
// later merges it into the persisted snapshot.
func (s *Service) Hit(ctx context.Context, id int64) (Counts, error) {
	status, recycledAt, found, err := s.visibility.Find(ctx, id)
	if err != nil {
		return Counts{}, err
	}
	if !found || !Visible(status, recycledAt) {
		return Counts{}, ErrNotFound
	}

	snap, err := s.snapshots.FindSnapshot(ctx, id)
	if err != nil {
		return Counts{}, err
	}

	member := strconv.FormatInt(id, 10)
	pending, err := s.buffer.Peek(ctx, NameHits, member, FieldHits)
	if err != nil {
		return Counts{}, err
	}
	if err := s.buffer.Incr(ctx, NameHits, member, FieldHits, 1); err != nil {
		return Counts{}, err
	}

	return Roll(snap, pending, s.now()), nil
}

// HitTotal implements the legacy detail_inc_hits entry (v11
// VodCounterService::hitTotal, issue #7): it increments only the hits column
// (NameHitsTotal), performs NO visibility check and never 404s — a non-existent
// id is simply not buffered (v11 skips arbitrary ids to keep the buffer hash
// bounded). It returns nil on success; only a storage failure propagates.
func (s *Service) HitTotal(ctx context.Context, id int64) error {
	_, _, found, err := s.visibility.Find(ctx, id)
	if err != nil {
		return err
	}
	if !found {
		return nil
	}
	return s.buffer.Incr(ctx, NameHitsTotal, strconv.FormatInt(id, 10), FieldHits, 1)
}
