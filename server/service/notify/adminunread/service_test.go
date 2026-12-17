package adminunread

import (
	"context"
	"errors"
	"testing"
	"time"
)

// fixedTime is the deterministic "now" for the service under test. FIRST_RUN
// is fixedTime minus FirstRunWindow.
var fixedTime = time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)

const (
	sinceStr  = "2026-01-03 12:00:00" // fixedTime - 7 days
	nowStr    = "2026-01-10 12:00:00" // fixedTime
	oldDate   = "2026-01-01 00:00:00" // older than 7 days
	recentDay = "2026-01-09 00:00:00" // within 7 days
)

var errDenied = errors.New("denied")

// stubAuth is a deterministic Authorizer that grants explicit permission points
// per admin id and denies (or errors) everything else.
type stubAuth struct {
	grants map[int64]map[Permission]bool
}

func newStubAuth() *stubAuth {
	return &stubAuth{grants: map[int64]map[Permission]bool{}}
}

func (a *stubAuth) grant(adminID int64, perms ...Permission) {
	m := a.grants[adminID]
	if m == nil {
		m = map[Permission]bool{}
		a.grants[adminID] = m
	}
	for _, p := range perms {
		m[p] = true
	}
}

func (a *stubAuth) Assert(_ context.Context, adminID int64, perm Permission) error {
	if a.grants[adminID][perm] {
		return nil
	}
	return errDenied
}

// errorAuth always fails, modelling a broken permission lookup (fail closed).
type errorAuth struct{}

func (errorAuth) Assert(context.Context, int64, Permission) error { return errors.New("boom") }

func newTestService(store Store, auth Authorizer) *Service {
	svc := New(store, auth)
	svc.now = func() time.Time { return fixedTime }
	return svc
}

// TestD12 is the D12 domain acceptance entry for the admin-unread slice. It
// groups the V14966 (GET /admin/unread counts) and V15009
// (POST /admin/unread/read) acceptance cases under stable sub-test names so
// `go test -run '^TestD12$'` selects every case.
func TestD12(t *testing.T) {
	t.Run("V14966/counts_filters_by_permission", testCountsFiltersByPermission)
	t.Run("V14966/counts_first_touch_week_window", testCountsFirstTouchWindow)
	t.Run("V14966/counts_gbook_report_split", testCountsGbookReportSplit)
	t.Run("V14966/counts_gbook_report_interleaved_seed", testCountsGbookReportInterleavedSeed)
	t.Run("V14966/counts_playfail_time_based", testCountsPlayFailTimeBased)
	t.Run("V14966/counts_independent_per_admin", testCountsIndependentPerAdmin)
	t.Run("V15009/read_invalid_kind_validation", testMarkReadInvalidKind)
	t.Run("V15009/read_no_permission_forbidden", testMarkReadNoPermission)
	t.Run("V15009/read_advances_cursor_and_returns_counts", testMarkReadAdvancesCursor)
	t.Run("V15009/read_gbook_report_split_cursor", testMarkReadGbookReportSplitCursor)
	t.Run("V15009/read_playfail_advances_watermark", testMarkReadPlayFail)
	t.Run("V15009/read_playfail_refails_after_read", testMarkReadPlayFailRefails)
}

func TestCodeAndHTTPStatus(t *testing.T) {
	cases := []struct {
		err    error
		code   string
		status int
	}{
		{ErrValidationFailed, CodeValidationFailed, 422},
		{ErrForbidden, CodeForbidden, 403},
		{context.Canceled, "", 0},
		{errors.New("other"), "", 0},
		{nil, "", 0},
	}
	for _, c := range cases {
		if got := Code(c.err); got != c.code {
			t.Errorf("Code(%v) = %q, want %q", c.err, got, c.code)
		}
		if got := HTTPStatus(c.err); got != c.status {
			t.Errorf("HTTPStatus(%v) = %d, want %d", c.err, got, c.status)
		}
	}
}

func TestKindsAndPermissions(t *testing.T) {
	want := []string{KindComment, KindGbook, KindReport, KindPlayFail}
	if len(KINDS) != len(want) {
		t.Fatalf("len(KINDS) = %d, want %d", len(KINDS), len(want))
	}
	for i, k := range want {
		if KINDS[i] != k {
			t.Fatalf("KINDS[%d] = %q, want %q", i, KINDS[i], k)
		}
		if !isKind(k) {
			t.Errorf("isKind(%q) = false, want true", k)
		}
	}
	for _, bad := range []string{"", "Comment", "report ", "play_fail", "unknown"} {
		if isKind(bad) {
			t.Errorf("isKind(%q) = true, want false", bad)
		}
	}

	if got := kindPermission(KindComment); got != PermCommentRead {
		t.Errorf("kindPermission(comment) = %q, want comment.read", got)
	}
	if got := kindPermission(KindGbook); got != PermGbookRead {
		t.Errorf("kindPermission(gbook) = %q, want gbook.read", got)
	}
	if got := kindPermission(KindReport); got != PermGbookRead {
		t.Errorf("kindPermission(report) = %q, want gbook.read", got)
	}
	if got := kindPermission(KindPlayFail); got != PermPlayFailRead {
		t.Errorf("kindPermission(playfail) = %q, want playfail.read", got)
	}

	for _, k := range []string{KindComment, KindGbook, KindReport} {
		if !isPrimaryKind(k) {
			t.Errorf("isPrimaryKind(%q) = false, want true", k)
		}
	}
	if isPrimaryKind(KindPlayFail) {
		t.Error("isPrimaryKind(playfail) = true, want false")
	}
}

func testCountsFiltersByPermission(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.AddComment(1, recentDay)
	store.AddGbook(1, 0, recentDay)
	store.AddGbook(2, 5, recentDay) // a report
	store.AddPlayFail(recentDay)

	auth := newStubAuth()
	auth.grant(7, PermCommentRead) // only comment.read
	svc := newTestService(store, auth)

	res, err := svc.Counts(ctx, 7)
	if err != nil {
		t.Fatalf("Counts: %v", err)
	}
	if res.Total != 1 {
		t.Fatalf("Total = %d, want 1 (only comment visible)", res.Total)
	}
	if len(res.Counts) != 1 {
		t.Fatalf("Counts = %v, want exactly the comment category", res.Counts)
	}
	if res.Counts[KindComment] != 1 {
		t.Errorf("Counts[comment] = %d, want 1", res.Counts[KindComment])
	}
	if _, ok := res.Counts[KindGbook]; ok {
		t.Errorf("gbook leaked into Counts despite no gbook.read: %v", res.Counts)
	}
	if _, ok := res.Counts[KindReport]; ok {
		t.Errorf("report leaked into Counts despite no gbook.read: %v", res.Counts)
	}
	if _, ok := res.Counts[KindPlayFail]; ok {
		t.Errorf("playfail leaked into Counts despite no playfail.read: %v", res.Counts)
	}
}

func testCountsFirstTouchWindow(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.AddComment(1, oldDate)   // older than 7 days → excluded by the seed
	store.AddComment(2, recentDay) // within 7 days → counted

	auth := newStubAuth()
	auth.grant(7, PermCommentRead)
	svc := newTestService(store, auth)

	res, err := svc.Counts(ctx, 7)
	if err != nil {
		t.Fatalf("Counts: %v", err)
	}
	if res.Counts[KindComment] != 1 {
		t.Fatalf("Counts[comment] = %d, want 1 (only the recent row, id=2 > seeded last_id=1)", res.Counts[KindComment])
	}
	// The first touch must have seeded a cursor at id=1 (the max id older than
	// 7 days), not id=0.
	cursors := store.CursorSnapshot()
	if len(cursors) != 1 {
		t.Fatalf("cursors = %v, want exactly one seeded cursor", cursors)
	}
	if cursors[0].LastID != 1 || cursors[0].Kind != KindComment || cursors[0].AdminID != 7 {
		t.Errorf("seeded cursor = %+v, want {7 comment last_id=1}", cursors[0])
	}
}

func testCountsGbookReportSplit(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.AddGbook(1, 0, recentDay) // gbook (普通留言)
	store.AddGbook(2, 9, recentDay) // report (视频报错)
	store.AddGbook(3, 0, recentDay) // another gbook

	auth := newStubAuth()
	auth.grant(7, PermGbookRead) // one point grants both gbook and report
	svc := newTestService(store, auth)

	res, err := svc.Counts(ctx, 7)
	if err != nil {
		t.Fatalf("Counts: %v", err)
	}
	if res.Counts[KindGbook] != 2 {
		t.Errorf("Counts[gbook] = %d, want 2 (rid=0 rows id 1,3)", res.Counts[KindGbook])
	}
	if res.Counts[KindReport] != 1 {
		t.Errorf("Counts[report] = %d, want 1 (rid>0 row id 2)", res.Counts[KindReport])
	}
	if res.Total != 3 {
		t.Errorf("Total = %d, want 3", res.Total)
	}
}

// testCountsGbookReportInterleavedSeed is the P1 regression: interleaved
// gbook/report rows of mixed rid and age must seed each source's cursor
// independently. A report row's higher id must never inflate the gbook cursor
// (and vice versa).
func testCountsGbookReportInterleavedSeed(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.AddGbook(1, 0, oldDate)   // gbook old
	store.AddGbook(10, 42, oldDate) // report old (higher id than gbook old)
	store.AddGbook(5, 0, recentDay) // gbook recent
	store.AddGbook(11, 0, recentDay)

	auth := newStubAuth()
	auth.grant(7, PermGbookRead)
	svc := newTestService(store, auth)

	res, err := svc.Counts(ctx, 7)
	if err != nil {
		t.Fatalf("Counts: %v", err)
	}
	if res.Counts[KindGbook] != 2 {
		t.Errorf("Counts[gbook] = %d, want 2 (rid=0 ids 5,11 above the rid=0 seed id=1)", res.Counts[KindGbook])
	}
	if res.Counts[KindReport] != 0 {
		t.Errorf("Counts[report] = %d, want 0 (only old report id=10, seeded at id=10)", res.Counts[KindReport])
	}

	// The first-touch seeds must be scoped per source: gbook=1 (max rid=0 old),
	// report=10 (max rid>0 old) — never 10 for gbook.
	cursors := store.CursorSnapshot()
	gbookCursor := findCursor(t, cursors, 7, KindGbook)
	reportCursor := findCursor(t, cursors, 7, KindReport)
	if gbookCursor.LastID != 1 {
		t.Errorf("gbook seed last_id = %d, want 1 (report id 10 must not leak)", gbookCursor.LastID)
	}
	if reportCursor.LastID != 10 {
		t.Errorf("report seed last_id = %d, want 10", reportCursor.LastID)
	}
}

func testCountsPlayFailTimeBased(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.AddPlayFail(oldDate)   // older than the 7-day watermark → not counted
	store.AddPlayFail(recentDay) // within 7 days → counted

	auth := newStubAuth()
	auth.grant(7, PermPlayFailRead)
	svc := newTestService(store, auth)

	res, err := svc.Counts(ctx, 7)
	if err != nil {
		t.Fatalf("Counts: %v", err)
	}
	if res.Counts[KindPlayFail] != 1 {
		t.Fatalf("Counts[playfail] = %d, want 1 (last_fail_at > %s)", res.Counts[KindPlayFail], sinceStr)
	}
	cursors := store.CursorSnapshot()
	if len(cursors) != 1 {
		t.Fatalf("cursors = %v, want exactly one seeded cursor", cursors)
	}
	if cursors[0].LastID != 0 || cursors[0].LastReadAt != sinceStr {
		t.Errorf("seeded playfail cursor = %+v, want {last_id=0 last_read_at=%s}", cursors[0], sinceStr)
	}
}

// testCountsIndependentPerAdmin verifies the cursor is keyed by admin id: one
// admin marking a category read must not affect another admin's unread count.
func testCountsIndependentPerAdmin(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.AddComment(1, recentDay)
	store.AddComment(2, recentDay)

	auth := newStubAuth()
	auth.grant(7, PermCommentRead)
	auth.grant(8, PermCommentRead)
	svc := newTestService(store, auth)

	if _, err := svc.MarkRead(ctx, 7, KindComment); err != nil {
		t.Fatalf("MarkRead(7): %v", err)
	}

	res, err := svc.Counts(ctx, 8)
	if err != nil {
		t.Fatalf("Counts(8): %v", err)
	}
	if res.Counts[KindComment] != 2 {
		t.Errorf("admin 8 Counts[comment] = %d, want 2 (admin 7's read must not affect admin 8)", res.Counts[KindComment])
	}

	cursors := store.CursorSnapshot()
	c7 := findCursor(t, cursors, 7, KindComment)
	c8 := findCursor(t, cursors, 8, KindComment)
	if c7.LastID != 2 {
		t.Errorf("admin 7 cursor last_id = %d, want 2", c7.LastID)
	}
	if c8.LastID != 0 {
		t.Errorf("admin 8 cursor last_id = %d, want 0 (its own first-touch seed)", c8.LastID)
	}
}

func testMarkReadInvalidKind(t *testing.T) {
	ctx := context.Background()
	auth := newStubAuth()
	auth.grant(7, PermCommentRead, PermGbookRead, PermPlayFailRead)
	svc := newTestService(NewMemoryStore(), auth)

	for _, bad := range []string{"", "Comment", "unknown", "report "} {
		_, err := svc.MarkRead(ctx, 7, bad)
		if !errors.Is(err, ErrValidationFailed) {
			t.Errorf("MarkRead(%q) err = %v, want ErrValidationFailed (422)", bad, err)
		}
		if Code(err) != CodeValidationFailed || HTTPStatus(err) != 422 {
			t.Errorf("MarkRead(%q) code/status = %q/%d, want validation_failed/422", bad, Code(err), HTTPStatus(err))
		}
	}
}

func testMarkReadNoPermission(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.AddGbook(1, 0, recentDay)

	auth := newStubAuth()
	auth.grant(7, PermCommentRead) // has comment, not gbook/playfail
	svc := newTestService(store, auth)

	for _, kind := range []string{KindGbook, KindReport, KindPlayFail} {
		_, err := svc.MarkRead(ctx, 7, kind)
		if !errors.Is(err, ErrForbidden) {
			t.Errorf("MarkRead(%q) err = %v, want ErrForbidden (403)", kind, err)
		}
		if Code(err) != CodeForbidden || HTTPStatus(err) != 403 {
			t.Errorf("MarkRead(%q) code/status = %q/%d, want forbidden/403", kind, Code(err), HTTPStatus(err))
		}
	}
}

func testMarkReadAdvancesCursor(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.AddComment(1, recentDay)
	store.AddComment(2, recentDay)

	auth := newStubAuth()
	auth.grant(7, PermCommentRead)
	svc := newTestService(store, auth)

	if res, err := svc.Counts(ctx, 7); err != nil || res.Counts[KindComment] != 2 {
		t.Fatalf("pre-read Counts = %+v, err=%v; want comment=2", res, err)
	}

	res, err := svc.MarkRead(ctx, 7, KindComment)
	if err != nil {
		t.Fatalf("MarkRead: %v", err)
	}
	if res.Counts[KindComment] != 0 {
		t.Errorf("post-read Counts[comment] = %d, want 0", res.Counts[KindComment])
	}
	if res.Total != 0 {
		t.Errorf("post-read Total = %d, want 0", res.Total)
	}

	// The cursor must now be at max id 2.
	cursors := store.CursorSnapshot()
	if len(cursors) != 1 || cursors[0].LastID != 2 {
		t.Errorf("cursor after MarkRead = %+v, want last_id=2", cursors)
	}
}

// testMarkReadGbookReportSplitCursor is the P1 regression on the mark-read
// path: MarkRead advances the cursor to the max id of the category's OWN source
// (gbook rid=0), never a report row's higher id.
func testMarkReadGbookReportSplitCursor(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.AddGbook(1, 0, oldDate)   // gbook old (seed id=1)
	store.AddGbook(5, 0, recentDay) // gbook recent
	store.AddGbook(50, 7, oldDate)  // report old (id 50 must not leak into gbook)

	auth := newStubAuth()
	auth.grant(7, PermGbookRead)
	svc := newTestService(store, auth)

	if _, err := svc.Counts(ctx, 7); err != nil {
		t.Fatalf("Counts: %v", err)
	}

	res, err := svc.MarkRead(ctx, 7, KindGbook)
	if err != nil {
		t.Fatalf("MarkRead(gbook): %v", err)
	}
	if res.Counts[KindGbook] != 0 {
		t.Errorf("post-read Counts[gbook] = %d, want 0", res.Counts[KindGbook])
	}
	gbookCursor := findCursor(t, store.CursorSnapshot(), 7, KindGbook)
	if gbookCursor.LastID != 5 {
		t.Errorf("gbook cursor last_id = %d, want 5 (max rid=0 id; report id 50 must not leak)", gbookCursor.LastID)
	}

	// A later gbook row with id 20 (between the gbook max 5 and the report id
	// 50) must surface: the cursor is 5, not the leaked 50.
	store.AddGbook(20, 0, recentDay)
	res, err = svc.Counts(ctx, 7)
	if err != nil {
		t.Fatalf("Counts after new gbook: %v", err)
	}
	if res.Counts[KindGbook] != 1 {
		t.Errorf("Counts[gbook] after new id=20 = %d, want 1 (cursor must be 5, not the report id 50)", res.Counts[KindGbook])
	}
}

func testMarkReadPlayFail(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.AddPlayFail(recentDay)

	auth := newStubAuth()
	auth.grant(7, PermPlayFailRead)
	svc := newTestService(store, auth)

	if res, err := svc.Counts(ctx, 7); err != nil || res.Counts[KindPlayFail] != 1 {
		t.Fatalf("pre-read Counts = %+v, err=%v; want playfail=1", res, err)
	}

	res, err := svc.MarkRead(ctx, 7, KindPlayFail)
	if err != nil {
		t.Fatalf("MarkRead: %v", err)
	}
	if res.Counts[KindPlayFail] != 0 {
		t.Errorf("post-read Counts[playfail] = %d, want 0", res.Counts[KindPlayFail])
	}
	cursors := store.CursorSnapshot()
	if len(cursors) != 1 || cursors[0].LastReadAt != nowStr {
		t.Errorf("playfail cursor after MarkRead = %+v, want last_read_at=%s", cursors, nowStr)
	}
}

// testMarkReadPlayFailRefails verifies playfail is judged by time, not id: the
// same line failing again after a read must re-light the category.
func testMarkReadPlayFailRefails(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.AddPlayFail(recentDay)

	auth := newStubAuth()
	auth.grant(7, PermPlayFailRead)
	svc := newTestService(store, auth)

	if res, err := svc.Counts(ctx, 7); err != nil || res.Counts[KindPlayFail] != 1 {
		t.Fatalf("pre-read Counts = %+v, err=%v; want playfail=1", res, err)
	}
	if _, err := svc.MarkRead(ctx, 7, KindPlayFail); err != nil {
		t.Fatalf("MarkRead(playfail): %v", err)
	}
	if res, _ := svc.Counts(ctx, 7); res.Counts[KindPlayFail] != 0 {
		t.Fatalf("post-read Counts[playfail] = %d, want 0", res.Counts[KindPlayFail])
	}

	// The same line failing again (a later last_fail_at) must re-light the
	// category: playfail is judged by last_fail_at > last_read_at, not id.
	later := "2026-01-10 13:00:00"
	store.AddPlayFail(later)
	res, err := svc.Counts(ctx, 7)
	if err != nil {
		t.Fatalf("Counts after re-fail: %v", err)
	}
	if res.Counts[KindPlayFail] != 1 {
		t.Errorf("Counts[playfail] after re-fail = %d, want 1 (last_fail_at %s > last_read_at %s)", res.Counts[KindPlayFail], later, nowStr)
	}
}

// TestCountsNilAuthorizer verifies the default-deny behaviour: a nil authorizer
// yields an empty result (no category is readable), never a panic.
func TestCountsNilAuthorizer(t *testing.T) {
	svc := newTestService(NewMemoryStore(), nil)
	res, err := svc.Counts(context.Background(), 1)
	if err != nil {
		t.Fatalf("Counts: %v", err)
	}
	if res.Total != 0 || len(res.Counts) != 0 {
		t.Errorf("Counts with nil authorizer = %+v, want empty", res)
	}
	if _, err := svc.MarkRead(context.Background(), 1, KindComment); !errors.Is(err, ErrForbidden) {
		t.Errorf("MarkRead with nil authorizer err = %v, want ErrForbidden", err)
	}
}

// TestCountsAuthorizerErrorFailClosed verifies that a broken permission lookup
// omits every category (fail closed), never leaking a category.
func TestCountsAuthorizerErrorFailClosed(t *testing.T) {
	store := NewMemoryStore()
	store.AddComment(1, recentDay)
	svc := newTestService(store, errorAuth{})

	res, err := svc.Counts(context.Background(), 1)
	if err != nil {
		t.Fatalf("Counts: %v", err)
	}
	if res.Total != 0 || len(res.Counts) != 0 {
		t.Errorf("Counts with broken authorizer = %+v, want empty", res)
	}
	if _, err := svc.MarkRead(context.Background(), 1, KindComment); !errors.Is(err, ErrForbidden) {
		t.Errorf("MarkRead with broken authorizer err = %v, want ErrForbidden", err)
	}
}

// TestMarkReadMonotonicCursor verifies the store GREATEST semantics: an advance
// never rolls the cursor backwards (a late/replayed request is harmless).
func TestMarkReadMonotonicCursor(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()

	if err := store.MarkPrimaryRead(ctx, 1, KindComment, 10); err != nil {
		t.Fatalf("MarkPrimaryRead(10): %v", err)
	}
	if err := store.MarkPrimaryRead(ctx, 1, KindComment, 5); err != nil {
		t.Fatalf("MarkPrimaryRead(5): %v", err)
	}
	rows, _ := store.ReadCursors(ctx, 1, []string{KindComment})
	if rows[KindComment].LastID != 10 {
		t.Errorf("primary cursor after backwards advance = %d, want 10 (monotonic)", rows[KindComment].LastID)
	}

	if err := store.MarkPlayFailRead(ctx, 1, KindPlayFail, nowStr); err != nil {
		t.Fatalf("MarkPlayFailRead(now): %v", err)
	}
	if err := store.MarkPlayFailRead(ctx, 1, KindPlayFail, oldDate); err != nil {
		t.Fatalf("MarkPlayFailRead(old): %v", err)
	}
	rows, _ = store.ReadCursors(ctx, 1, []string{KindPlayFail})
	if rows[KindPlayFail].LastReadAt != nowStr {
		t.Errorf("playfail cursor after backwards advance = %q, want %q (monotonic)", rows[KindPlayFail].LastReadAt, nowStr)
	}
}

// failingStore wraps a real Store but fails a chosen method, modelling a
// store dependency outage for fault injection.
type failingStore struct {
	Store
	failRead   bool
	failInsert bool
}

func (f *failingStore) ReadCursors(ctx context.Context, adminID int64, kinds []string) (map[string]Cursor, error) {
	if f.failRead {
		return nil, errors.New("store read down")
	}
	return f.Store.ReadCursors(ctx, adminID, kinds)
}

func (f *failingStore) InsertCursor(ctx context.Context, c Cursor) error {
	if f.failInsert {
		return errors.New("store insert down")
	}
	return f.Store.InsertCursor(ctx, c)
}

// TestCountsStoreFailurePropagates verifies the service surfaces a store
// dependency outage instead of swallowing it or panicking (fail visible, not
// silently empty).
func TestCountsStoreFailurePropagates(t *testing.T) {
	ctx := context.Background()
	auth := newStubAuth()
	auth.grant(7, PermCommentRead)

	base := NewMemoryStore()
	base.AddComment(1, recentDay)
	svc := newTestService(&failingStore{Store: base, failRead: true}, auth)

	if _, err := svc.Counts(ctx, 7); err == nil {
		t.Fatal("Counts with a failing store returned nil error, want the store error")
	}

	// First touch seed insert failure must also surface.
	svc2 := newTestService(&failingStore{Store: NewMemoryStore(), failInsert: true}, auth)
	if _, err := svc2.Counts(ctx, 7); err == nil {
		t.Fatal("Counts with a failing cursor insert returned nil error, want the store error")
	}
}

// TestInsertCursorIgnoresDuplicate verifies the INSERT IGNORE first-touch
// semantics: a second insert does not overwrite an existing cursor.
func TestInsertCursorIgnoresDuplicate(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()

	first := Cursor{AdminID: 1, Kind: KindComment, LastID: 3, LastReadAt: sinceStr}
	if err := store.InsertCursor(ctx, first); err != nil {
		t.Fatalf("InsertCursor: %v", err)
	}
	second := Cursor{AdminID: 1, Kind: KindComment, LastID: 99, LastReadAt: nowStr}
	if err := store.InsertCursor(ctx, second); err != nil {
		t.Fatalf("InsertCursor(duplicate): %v", err)
	}
	rows, _ := store.ReadCursors(ctx, 1, []string{KindComment})
	if rows[KindComment].LastID != 3 {
		t.Errorf("cursor after duplicate insert = %+v, want last_id=3 (unchanged)", rows[KindComment])
	}
}

// findCursor returns the cursor row for (adminID, kind) from a CursorSnapshot,
// failing the test if it is absent.
func findCursor(t *testing.T, cursors []Cursor, adminID int64, kind string) Cursor {
	t.Helper()
	for _, c := range cursors {
		if c.AdminID == adminID && c.Kind == kind {
			return c
		}
	}
	t.Fatalf("cursor (admin=%d kind=%q) not found in %+v", adminID, kind, cursors)
	return Cursor{}
}
