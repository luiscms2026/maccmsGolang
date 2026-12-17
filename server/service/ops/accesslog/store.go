package accesslog

import (
	"context"
	"sort"
	"strings"
	"sync"
)

// Store is the persistence boundary for the three log-list slices. A GORM
// adapter implements it in production over the v11 `access_log`,
// `user_access_log` and `visit` tables; MemoryStore backs tests and local
// development. There is deliberately no UpdateAccessLog/DeleteAccessLog method:
// `access_log` is a read-only, sampled, append-only log (v11 取舍 7) and an
// admin-rewritable log would not be trustworthy — the read-only contract is
// enforced at the type level.
type Store interface {
	// ListAccessLogs returns one page of access_log rows, newest first,
	// filtered by f. It is the only access_log operation: read-only.
	ListAccessLogs(ctx context.Context, f AccessLogFilter) (Page[AccessLogRow], error)

	// ListUserAccessLogs returns one page of user_access_log rows, newest
	// first, filtered by f. IsBanned/IPBlockID are left unset; the service
	// enriches them from the ActiveBlockIDs hook.
	ListUserAccessLogs(ctx context.Context, f UserAccessLogFilter) (Page[UserAccessLogRow], error)

	// DeleteUserAccessLogs physically deletes the rows named by target (IDs, or
	// every row when All) and returns the number of rows deleted.
	DeleteUserAccessLogs(ctx context.Context, target DeleteTarget) (int, error)

	// ListVisits returns one page of visit rows, newest first, filtered by f.
	// VisitMid is left unset; the service derives it from UserID.
	ListVisits(ctx context.Context, f VisitFilter) (Page[VisitRow], error)

	// DeleteVisits physically deletes the rows named by target (IDs, or every
	// row when All) and returns the number of rows deleted.
	DeleteVisits(ctx context.Context, target DeleteTarget) (int, error)
}

// MemoryStore is an in-memory Store intended for tests and local development
// only; it is not shared across processes and must not be used to persist real
// data. It faithfully emulates the id-DESC ordering, the string-datetime range
// comparison and the batched all-delete semantics the GORM adapter provides.
//
// The LIKE needles it receives (IPLike/UserNameLike/RefererBare) are already
// escaped by the services (escape of % _ !, with `!` as the explicit escape).
// To reproduce MySQL's `LIKE '%needle%' ESCAPE '!'` literally, MemoryStore
// unescapes the needle back to its literal form before doing a plain
// substring/prefix comparison — so a literal `_` or `%` in a user_name/referer
// filters on itself, never as a wildcard.
type MemoryStore struct {
	mu             sync.Mutex
	accessLogs     []AccessLogRow
	userAccessLogs []UserAccessLogRow
	visits         []VisitRow
}

// NewMemoryStore returns an empty in-memory Store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{}
}

// SeedAccessLog appends a synthetic access_log row for test setup.
func (m *MemoryStore) SeedAccessLog(row AccessLogRow) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.accessLogs = append(m.accessLogs, row)
}

// SeedUserAccessLog appends a synthetic user_access_log row for test setup.
func (m *MemoryStore) SeedUserAccessLog(row UserAccessLogRow) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.userAccessLogs = append(m.userAccessLogs, row)
}

// SeedVisit appends a synthetic visit row for test setup.
func (m *MemoryStore) SeedVisit(row VisitRow) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.visits = append(m.visits, row)
}

// ListAccessLogs implements Store.
func (m *MemoryStore) ListAccessLogs(_ context.Context, f AccessLogFilter) (Page[AccessLogRow], error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	filtered := make([]AccessLogRow, 0, len(m.accessLogs))
	for _, r := range m.accessLogs {
		if f.Method != "" && r.Method != f.Method {
			continue
		}
		if f.StatusCode != nil && r.StatusCode != *f.StatusCode {
			continue
		}
		if f.IsAdmin != nil && r.IsAdmin != *f.IsAdmin {
			continue
		}
		if f.From != "" && r.CreatedAt < f.From {
			continue
		}
		if f.To != "" && r.CreatedAt > f.To {
			continue
		}
		filtered = append(filtered, r)
	}
	sortAccessLogsDesc(filtered)
	return paginate(filtered, f.Page, f.PerPage), nil
}

// ListUserAccessLogs implements Store.
func (m *MemoryStore) ListUserAccessLogs(_ context.Context, f UserAccessLogFilter) (Page[UserAccessLogRow], error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	filtered := make([]UserAccessLogRow, 0, len(m.userAccessLogs))
	for _, r := range m.userAccessLogs {
		if f.UserID != nil && r.UserID != *f.UserID {
			continue
		}
		if f.Action != "" && r.Action != f.Action {
			continue
		}
		if f.IPLike != "" && !likeContains(r.IP, f.IPLike) {
			continue
		}
		if f.UserNameLike != "" && !likeContains(r.UserName, f.UserNameLike) {
			continue
		}
		if f.Anonymized != nil && r.Anonymized != *f.Anonymized {
			continue
		}
		filtered = append(filtered, r)
	}
	sortUserAccessLogsDesc(filtered)
	return paginate(filtered, f.Page, f.PerPage), nil
}

// DeleteUserAccessLogs implements Store.
func (m *MemoryStore) DeleteUserAccessLogs(_ context.Context, target DeleteTarget) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int
	m.userAccessLogs, n = deleteUserAccessLogRows(m.userAccessLogs, target)
	return n, nil
}

// ListVisits implements Store.
func (m *MemoryStore) ListVisits(_ context.Context, f VisitFilter) (Page[VisitRow], error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	filtered := make([]VisitRow, 0, len(m.visits))
	for _, r := range m.visits {
		if f.UserID != nil && r.UserID != *f.UserID {
			continue
		}
		if f.Since != "" && r.CreatedAt < f.Since {
			continue
		}
		if f.RefererSet && !refererPrefixMatch(r.Referer, f.RefererBare) {
			continue
		}
		filtered = append(filtered, r)
	}
	sortVisitsDesc(filtered)
	return paginate(filtered, f.Page, f.PerPage), nil
}

// DeleteVisits implements Store.
func (m *MemoryStore) DeleteVisits(_ context.Context, target DeleteTarget) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int
	m.visits, n = deleteVisitRows(m.visits, target)
	return n, nil
}

// deleteUserAccessLogRows removes rows by IDs (or all) and returns the kept
// slice and the removed count.
func deleteUserAccessLogRows(rows []UserAccessLogRow, target DeleteTarget) ([]UserAccessLogRow, int) {
	if target.All {
		n := len(rows)
		return nil, n
	}
	idSet := make(map[int64]struct{}, len(target.IDs))
	for _, id := range target.IDs {
		idSet[id] = struct{}{}
	}
	out := make([]UserAccessLogRow, 0, len(rows))
	removed := 0
	for _, r := range rows {
		if _, del := idSet[r.ID]; del {
			removed++
			continue
		}
		out = append(out, r)
	}
	return out, removed
}

// deleteVisitRows removes rows by IDs (or all) and returns the kept slice and
// the removed count.
func deleteVisitRows(rows []VisitRow, target DeleteTarget) ([]VisitRow, int) {
	if target.All {
		n := len(rows)
		return nil, n
	}
	idSet := make(map[int64]struct{}, len(target.IDs))
	for _, id := range target.IDs {
		idSet[id] = struct{}{}
	}
	out := make([]VisitRow, 0, len(rows))
	removed := 0
	for _, r := range rows {
		if _, del := idSet[r.ID]; del {
			removed++
			continue
		}
		out = append(out, r)
	}
	return out, removed
}

// likeContains reports whether s contains the literal needle anywhere. needle
// is the LIKE-escaped form produced by escapeLike (!% !_ !!); it is unescaped
// first so a literal % or _ in the input matches itself, exactly like MySQL
// `s LIKE '%needle%' ESCAPE '!'` — not as a wildcard.
func likeContains(s, needle string) bool {
	return strings.Contains(s, unescapeLike(needle))
}

// refererPrefixMatch reports whether referer starts with "http://" or
// "https://" followed by the literal bare (v11 VisitAdminService::list
// whereRaw). bare is the LIKE-escaped, scheme-stripped needle; it is unescaped
// first so a literal % _ ! in the referer matches itself. When bare is empty
// the predicate is `referer LIKE 'http://%' OR 'https://%'` (v11's explicit
// empty-referer behaviour): any http(s)://-prefixed referer matches.
func refererPrefixMatch(referer, bare string) bool {
	lit := unescapeLike(bare)
	return strings.HasPrefix(referer, "http://"+lit) || strings.HasPrefix(referer, "https://"+lit)
}

// unescapeLike reverses escapeLike: `!` is the LIKE escape char, so
// `!!` → `!`, `!%` → `%`, `!_` → `_`. It is the inverse used by MemoryStore to
// turn an escaped needle back into the literal substring the
// `LIKE ... ESCAPE '!'` clause would match.
func unescapeLike(s string) string {
	if !strings.ContainsRune(s, '!') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '!' && i+1 < len(s) {
			i++
			b.WriteByte(s[i])
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// paginate slices items into page/perPage. An out-of-range page yields an empty
// (non-nil) Items.
func paginate[T any](items []T, page, perPage int) Page[T] {
	out := Page[T]{Items: []T{}, Total: len(items), Page: page, PerPage: perPage}
	offset := (page - 1) * perPage
	if offset >= len(items) {
		return out
	}
	end := offset + perPage
	if end > len(items) {
		end = len(items)
	}
	out.Items = items[offset:end]
	return out
}

func sortAccessLogsDesc(rows []AccessLogRow) {
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].ID > rows[j].ID })
}

func sortUserAccessLogsDesc(rows []UserAccessLogRow) {
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].ID > rows[j].ID })
}

func sortVisitsDesc(rows []VisitRow) {
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].ID > rows[j].ID })
}
