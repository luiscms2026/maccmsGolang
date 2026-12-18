package adminunread

import (
	"context"
	"time"
)

// Store is the persistence boundary for the admin-unread slice. The integrator
// implements it against the `admin_unread_cursor` table plus the three data
// sources (`comment`, `gbook` with rid split, `vod_play_fail`); MemoryStore
// backs tests and local development.
//
// The data-source methods must preserve the v11 SQL semantics:
//
//   - CountSincePrimaryID counts the primary-key source rows with id > lastID,
//     where the source is `comment` for KindComment, `gbook` with rid=0 for
//     KindGbook and `gbook` with rid>0 for KindReport.
//   - CountSincePlayFailAt counts `vod_play_fail` rows with
//     last_fail_at > lastReadAt (time watermark, not the primary key).
//   - InitialPrimaryID returns max(id) of the primary-key source rows whose
//     created_at < since (the first-touch seed, the 7-day window).
//   - MaxPrimaryID returns the current max(id) of the primary-key source rows
//     (the mark-read advance target, unbounded by the window).
//
// The gbook/report split (rid=0 vs rid>0) applies to every primary-key method —
// count, initial seed and mark-read advance — because the two categories share
// one `gbook` table and a report row's id must never inflate the gbook cursor
// (or vice versa) when the two sources are interleaved.
//
// The cursor writes must preserve the v11 upsert semantics: InsertCursor is an
// INSERT IGNORE (a first-touch that loses silently to a concurrent insert),
// while MarkPrimaryRead/MarkPlayFailRead use GREATEST so the cursor is
// monotonic and never rolls backwards.
type Store interface {
	// ReadCursors returns the existing cursor row for each requested kind. A
	// kind with no row is simply absent from the returned map (the service then
	// creates it).
	ReadCursors(ctx context.Context, adminID int64, kinds []string) (map[string]Cursor, error)

	// InsertCursor inserts a new cursor row, ignoring the duplicate-key race
	// (v11 INSERT IGNORE) so a concurrent first-touch of the same kind cannot
	// error. It must not overwrite an existing row.
	InsertCursor(ctx context.Context, c Cursor) error

	// CountSincePrimaryID counts the primary-key data source rows with
	// id > lastID, scoped to the source for kind (comment / gbook rid=0 /
	// report rid>0).
	CountSincePrimaryID(ctx context.Context, kind string, lastID int64) (int, error)

	// CountSincePlayFailAt counts vod_play_fail rows with
	// last_fail_at > lastReadAt.
	CountSincePlayFailAt(ctx context.Context, lastReadAt string) (int, error)

	// InitialPrimaryID returns max(id) of the primary-key data source rows whose
	// created_at < since, scoped to the source for kind.
	InitialPrimaryID(ctx context.Context, kind string, since string) (int64, error)

	// MaxPrimaryID returns the current max(id) of the primary-key data source
	// rows, scoped to the source for kind.
	MaxPrimaryID(ctx context.Context, kind string) (int64, error)

	// MarkPrimaryRead upserts the cursor row so last_id = GREATEST(existing
	// last_id, lastID), with updated_at stamped by the adapter. v11
	// ON DUPLICATE KEY UPDATE last_id = GREATEST(last_id, incoming).
	MarkPrimaryRead(ctx context.Context, adminID int64, kind string, lastID int64) error

	// MarkPlayFailRead upserts the cursor row so last_read_at =
	// GREATEST(COALESCE(existing last_read_at, lastReadAt), lastReadAt), with
	// updated_at stamped by the adapter. v11 ON DUPLICATE KEY UPDATE last_read_at
	// = GREATEST(COALESCE(last_read_at, incoming), incoming).
	MarkPlayFailRead(ctx context.Context, adminID int64, kind string, lastReadAt string) error
}

// Authorizer is the authorization boundary for the admin-unread endpoints. The
// service consults it BEFORE any Store access: MarkRead checks the category's
// permission point first, and Counts filters its category list through it, so a
// category the admin cannot see is never read from the store.
//
// Assert returns nil to grant the permission, or a non-nil error to deny it.
// It takes the admin id so the judgment is scoped to the same admin whose
// cursor is being read or written (unlike the notify/admin slice, whose
// methods carry the admin in the request context, this slice's methods take the
// admin id as an explicit argument because the cursor is keyed by it). The
// integrator wires the real admin permission lookup (GVA Casbin / v11
// AdminPermission); tests use a deterministic stub. The service treats every
// non-nil result — including an authorizer that errors out — as a deny, so a
// broken permission lookup fails closed (403 / omitted category), never open.
type Authorizer interface {
	Assert(ctx context.Context, adminID int64, perm Permission) error
}

// Service implements the D12 后台顶栏未读提醒 slice.
type Service struct {
	store      Store
	authorizer Authorizer
	now        func() time.Time
}

// New returns a Service backed by store, with permission checks delegated to
// authorizer. A nil authorizer denies everything (default deny: Counts returns
// an empty result, MarkRead returns ErrForbidden). now defaults to time.Now and
// may be replaced by tests for deterministic timestamps.
func New(store Store, authorizer Authorizer) *Service {
	return &Service{store: store, authorizer: authorizer, now: time.Now}
}

// Counts returns the unread count for every category the admin can see, plus
// the total, mirroring v11 AdminUnreadService::counts. It silently omits
// categories the admin lacks the permission for (the endpoint is callable by
// every logged-in admin; permission only filters the categories, it never
// errors the whole request). The permission filter runs before any store
// access; the first query of a category also seeds its read cursor.
func (s *Service) Counts(ctx context.Context, adminID int64) (*Result, error) {
	kinds := s.allowedKinds(ctx, adminID)
	if len(kinds) == 0 {
		return &Result{Counts: map[string]int{}, Total: 0}, nil
	}

	cursors, err := s.cursors(ctx, adminID, kinds)
	if err != nil {
		return nil, err
	}

	counts := make(map[string]int, len(kinds))
	total := 0
	for _, kind := range kinds {
		c := cursors[kind]
		var n int
		if kind == KindPlayFail {
			n, err = s.store.CountSincePlayFailAt(ctx, c.LastReadAt)
		} else {
			n, err = s.store.CountSincePrimaryID(ctx, kind, c.LastID)
		}
		if err != nil {
			return nil, err
		}
		counts[kind] = n
		total += n
	}
	return &Result{Counts: counts, Total: total}, nil
}

// MarkRead advances the read cursor for one category and returns the fresh
// counts, mirroring v11 AdminUnreadService::markRead. It first rejects a kind
// outside KINDS with ErrValidationFailed (422, the check v11 does in the
// controller), then rejects a category the admin cannot see with ErrForbidden
// (403). Primary-key kinds advance last_id to max(old cursor, current max id);
// playfail advances last_read_at to GREATEST(old, now). The cursor is monotonic
// and never rolls backwards, so a late or replayed request is harmless. The
// permission check runs before any store access.
func (s *Service) MarkRead(ctx context.Context, adminID int64, kind string) (*Result, error) {
	if !isKind(kind) {
		return nil, ErrValidationFailed
	}
	if err := s.authorize(ctx, adminID, kindPermission(kind)); err != nil {
		return nil, err
	}

	now := s.now().Format(TimeLayout)
	if kind == KindPlayFail {
		if err := s.store.MarkPlayFailRead(ctx, adminID, kind, now); err != nil {
			return nil, err
		}
	} else {
		maxID, err := s.store.MaxPrimaryID(ctx, kind)
		if err != nil {
			return nil, err
		}
		if err := s.store.MarkPrimaryRead(ctx, adminID, kind, maxID); err != nil {
			return nil, err
		}
	}
	return s.Counts(ctx, adminID)
}

// allowedKinds returns the KINDS the admin can see, in KINDS order. A nil
// authorizer, or any non-nil Assert result (denial or a broken lookup), omits
// the category — fail closed, mirroring the notify/admin authorize helper.
func (s *Service) allowedKinds(ctx context.Context, adminID int64) []string {
	kinds := make([]string, 0, len(KINDS))
	for _, kind := range KINDS {
		if s.authorize(ctx, adminID, kindPermission(kind)) == nil {
			kinds = append(kinds, kind)
		}
	}
	return kinds
}

// authorize resolves the permission boundary. A nil authorizer or any non-nil
// Assert result (denial, or a broken permission lookup) is treated as a deny —
// ErrForbidden — so the slice always fails closed.
func (s *Service) authorize(ctx context.Context, adminID int64, perm Permission) error {
	if s.authorizer == nil || s.authorizer.Assert(ctx, adminID, perm) != nil {
		return ErrForbidden
	}
	return nil
}

// cursors reads the cursor for each kind, creating the missing ones with the
// 7-day first-touch seed, then re-reads. It mirrors v11 AdminUnreadService::
// cursors: read, INSERT IGNORE the missing rows, read again (so a concurrent
// first-touch that won the race is still picked up).
func (s *Service) cursors(ctx context.Context, adminID int64, kinds []string) (map[string]Cursor, error) {
	rows, err := s.store.ReadCursors(ctx, adminID, kinds)
	if err != nil {
		return nil, err
	}

	var missing []string
	for _, kind := range kinds {
		if _, ok := rows[kind]; !ok {
			missing = append(missing, kind)
		}
	}
	if len(missing) == 0 {
		return s.normalizeCursors(rows), nil
	}

	since := s.now().Add(-FirstRunWindow)
	sinceStr := since.Format(TimeLayout)
	for _, kind := range missing {
		var lastID int64
		if kind != KindPlayFail {
			lastID, err = s.store.InitialPrimaryID(ctx, kind, sinceStr)
			if err != nil {
				return nil, err
			}
		}
		if err := s.store.InsertCursor(ctx, Cursor{
			AdminID:    adminID,
			Kind:       kind,
			LastID:     lastID,
			LastReadAt: sinceStr,
		}); err != nil {
			return nil, err
		}
	}
	rows, err = s.store.ReadCursors(ctx, adminID, kinds)
	if err != nil {
		return nil, err
	}
	return s.normalizeCursors(rows), nil
}

// normalizeCursors applies the v11 readCursors fallback: a playfail row whose
// last_read_at is empty (never touched) is treated as FirstRunWindow ago, so
// failures in the last 7 days still surface. Primary-key kinds' last_read_at is
// not consulted by counting, but the field is carried through untouched.
func (s *Service) normalizeCursors(rows map[string]Cursor) map[string]Cursor {
	fallback := s.now().Add(-FirstRunWindow).Format(TimeLayout)
	for kind, c := range rows {
		if c.LastReadAt == "" {
			c.LastReadAt = fallback
			rows[kind] = c
		}
	}
	return rows
}
