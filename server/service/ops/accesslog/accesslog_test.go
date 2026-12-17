package accesslog

import (
	"context"
	"errors"
	"testing"
	"time"
)

func intp(i int) *int       { return &i }
func int64p(i int64) *int64 { return &i }
func boolp(b bool) *bool    { return &b }
func strp(s string) *string { return &s }

// stubAuthorizer is a deterministic Authorizer: it grants the permissions in
// allowed and denies everything else, recording every Assert call so tests can
// assert ordering (permission before store) and that exactly the expected
// permission point was consulted. err, when set, makes every Assert fail — the
// "broken permission lookup fails closed" case.
type stubAuthorizer struct {
	allowed map[Permission]bool
	calls   []Permission
	err     error
}

func newStubAuthorizer(allowed ...Permission) *stubAuthorizer {
	a := &stubAuthorizer{allowed: make(map[Permission]bool, len(allowed))}
	for _, p := range allowed {
		a.allowed[p] = true
	}
	return a
}

func (a *stubAuthorizer) Assert(_ context.Context, perm Permission) error {
	a.calls = append(a.calls, perm)
	if a.err != nil {
		return a.err
	}
	if a.allowed[perm] {
		return nil
	}
	return ErrForbidden
}

// spyStore wraps a MemoryStore and counts each persistence call, so tests can
// assert that a denied request never reaches the store (the "permission before
// sensitive read/write" invariant) and that a granted request performs exactly
// one access.
type spyStore struct {
	*MemoryStore
	listAccessLogs       int
	listUserAccessLogs   int
	deleteUserAccessLogs int
	listVisits           int
	deleteVisits         int
}

func newSpyStore() *spyStore { return &spyStore{MemoryStore: NewMemoryStore()} }

func (s *spyStore) ListAccessLogs(ctx context.Context, f AccessLogFilter) (Page[AccessLogRow], error) {
	s.listAccessLogs++
	return s.MemoryStore.ListAccessLogs(ctx, f)
}
func (s *spyStore) ListUserAccessLogs(ctx context.Context, f UserAccessLogFilter) (Page[UserAccessLogRow], error) {
	s.listUserAccessLogs++
	return s.MemoryStore.ListUserAccessLogs(ctx, f)
}
func (s *spyStore) DeleteUserAccessLogs(ctx context.Context, t DeleteTarget) (int, error) {
	s.deleteUserAccessLogs++
	return s.MemoryStore.DeleteUserAccessLogs(ctx, t)
}
func (s *spyStore) ListVisits(ctx context.Context, f VisitFilter) (Page[VisitRow], error) {
	s.listVisits++
	return s.MemoryStore.ListVisits(ctx, f)
}
func (s *spyStore) DeleteVisits(ctx context.Context, t DeleteTarget) (int, error) {
	s.deleteVisits++
	return s.MemoryStore.DeleteVisits(ctx, t)
}

// TestD15 is the domain-15 entry for this slice. Each sub-test is named after
// its trace.tsv method-line V id so `go test -run '^TestD15$'` selects the
// access-log / user-access-log / visit cases instead of silently matching zero
// tests.
func TestD15(t *testing.T) {
	t.Run("V45326", func(t *testing.T) {
		t.Run("access_log_readonly_list", testV45326ReadOnlyList)
		t.Run("access_log_filters", testV45326Filters)
		t.Run("access_log_range_pairing", testV45326RangePairing)
		t.Run("access_log_requires_permission", testV45326RequiresPermission)
	})
	t.Run("V24962", func(t *testing.T) {
		t.Run("user_access_log_list_filters", testV24962ListFilters)
		t.Run("user_access_log_banned_enrichment", testV24962BannedEnrichment)
		t.Run("user_access_log_enrichment_failure_surfaces", testV24962EnrichmentFailure)
		t.Run("user_access_log_requires_permission", testV24962RequiresPermission)
	})
	t.Run("V25023", func(t *testing.T) {
		t.Run("user_access_log_delete", testV25023Delete)
		t.Run("user_access_log_delete_validation", testV25023DeleteValidation)
		t.Run("user_access_log_delete_requires_permission", testV25023RequiresPermission)
	})
	t.Run("V31745", func(t *testing.T) {
		t.Run("visit_list_filters", testV31745ListFilters)
		t.Run("visit_mid_derivation", testV31745VisitMid)
		t.Run("visit_requires_permission", testV31745RequiresPermission)
	})
	t.Run("V31800", func(t *testing.T) {
		t.Run("visit_delete", testV31800Delete)
		t.Run("visit_delete_requires_permission", testV31800RequiresPermission)
	})
	t.Run("permission_mapping", testPermissionMapping)
	t.Run("decode_unknown_key", testDecodeUnknownKey)
	t.Run("like_literal_escape", testLikeLiteralEscape)
	t.Run("referer_empty_present", testRefererEmptyPresent)
}

func testPermissionMapping(t *testing.T) {
	cases := []struct {
		op   Operation
		want Permission
	}{
		{OpAccessLogList, PermAccessLogRead},
		{OpUserAccessLogList, PermUserAccessLogRead},
		{OpUserAccessLogDelete, PermUserAccessLogDelete},
		{OpVisitList, PermVisitRead},
		{OpVisitDelete, PermVisitDelete},
	}
	for _, c := range cases {
		if got := c.op.Permission(); got != c.want {
			t.Fatalf("Permission(%d) = %q, want %q", c.op, got, c.want)
		}
	}
	if Operation(99).Permission() != "" {
		t.Fatal("unknown operation must map to empty permission")
	}
}

func testDecodeUnknownKey(t *testing.T) {
	_, err := DecodeAccessLogQuery(map[string]string{"bogus": "x"})
	if !errors.Is(err, ErrUnknownKey) {
		t.Fatalf("unknown access-log key err = %v, want ErrUnknownKey", err)
	}
	if Code(err) != CodeValidationFailed || HTTPStatus(err) != 422 {
		t.Fatalf("Code/Status(%v) = %q/%d, want validation_failed/422", err, Code(err), HTTPStatus(err))
	}
	_, err = DecodeUserAccessLogQuery(map[string]string{"nope": "1"})
	if !errors.Is(err, ErrUnknownKey) {
		t.Fatalf("unknown user-access-log key err = %v, want ErrUnknownKey", err)
	}
	_, err = DecodeVisitQuery(map[string]string{"extra": "1"})
	if !errors.Is(err, ErrUnknownKey) {
		t.Fatalf("unknown visit key err = %v, want ErrUnknownKey", err)
	}
}

// --- access_log (V45326) ---

func seedAccessLogs(m *MemoryStore) {
	m.SeedAccessLog(AccessLogRow{ID: 1, Method: "GET", Path: "/api/pv", StatusCode: 200, IP: "10.0.0.1", IsAdmin: false, CreatedAt: "2026-12-01 08:00:00"})
	m.SeedAccessLog(AccessLogRow{ID: 2, Method: "POST", Path: "/admin/config", StatusCode: 403, IP: "10.0.0.2", IsAdmin: true, CreatedAt: "2026-12-02 09:00:00"})
	m.SeedAccessLog(AccessLogRow{ID: 3, Method: "GET", Path: "/admin/admins", StatusCode: 500, IP: "10.0.0.3", IsAdmin: true, CreatedAt: "2026-12-03 10:00:00"})
	m.SeedAccessLog(AccessLogRow{ID: 4, Method: "PUT", Path: "/admin/config", StatusCode: 200, IP: "10.0.0.4", IsAdmin: true, CreatedAt: "2026-12-04 11:00:00"})
}

func testV45326ReadOnlyList(t *testing.T) {
	store := NewMemoryStore()
	seedAccessLogs(store)
	svc := NewAccessLogService(store, newStubAuthorizer(PermAccessLogRead))
	ctx := context.Background()

	pg, err := svc.List(ctx, AccessLogQuery{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if pg.Total != 4 {
		t.Fatalf("total = %d, want 4", pg.Total)
	}
	if pg.Page != 1 || pg.PerPage != DefaultPerPage {
		t.Fatalf("page defaults = %d/%d, want 1/%d", pg.Page, pg.PerPage, DefaultPerPage)
	}
	// Newest first.
	for i := 0; i < len(pg.Items)-1; i++ {
		if pg.Items[i].ID < pg.Items[i+1].ID {
			t.Fatalf("items not id-desc: %d before %d", pg.Items[i].ID, pg.Items[i+1].ID)
		}
	}

	// Pagination: page 2 with per_page 3 yields the single oldest row.
	pg2, err := svc.List(ctx, AccessLogQuery{Page: intp(2), PerPage: intp(3)})
	if err != nil {
		t.Fatalf("List page 2: %v", err)
	}
	if pg2.Total != 4 || len(pg2.Items) != 1 || pg2.Items[0].ID != 1 {
		t.Fatalf("page 2 = total %d items %+v, want total 4 and [id=1]", pg2.Total, pg2.Items)
	}
}

func testV45326Filters(t *testing.T) {
	store := NewMemoryStore()
	seedAccessLogs(store)
	svc := NewAccessLogService(store, newStubAuthorizer(PermAccessLogRead))
	ctx := context.Background()

	// method filter
	pg, err := svc.List(ctx, AccessLogQuery{Method: "POST"})
	if err != nil {
		t.Fatalf("method filter: %v", err)
	}
	if pg.Total != 1 || pg.Items[0].ID != 2 {
		t.Fatalf("method=POST total = %d, want 1 (id 2)", pg.Total)
	}

	// status_code filter
	pg, err = svc.List(ctx, AccessLogQuery{StatusCode: intp(200)})
	if err != nil {
		t.Fatalf("status_code filter: %v", err)
	}
	if pg.Total != 2 {
		t.Fatalf("status_code=200 total = %d, want 2", pg.Total)
	}

	// is_admin filter
	pg, err = svc.List(ctx, AccessLogQuery{IsAdmin: boolp(true)})
	if err != nil {
		t.Fatalf("is_admin filter: %v", err)
	}
	if pg.Total != 3 {
		t.Fatalf("is_admin=true total = %d, want 3", pg.Total)
	}

	// combined filters
	pg, err = svc.List(ctx, AccessLogQuery{Method: "GET", IsAdmin: boolp(true)})
	if err != nil {
		t.Fatalf("combined filter: %v", err)
	}
	if pg.Total != 1 || pg.Items[0].ID != 3 {
		t.Fatalf("GET+admin total = %d, want 1 (id 3)", pg.Total)
	}
}

func testV45326RangePairing(t *testing.T) {
	store := NewMemoryStore()
	seedAccessLogs(store)
	svc := NewAccessLogService(store, newStubAuthorizer(PermAccessLogRead))
	ctx := context.Background()

	// from without to → 422 validation_failed.
	if _, err := svc.List(ctx, AccessLogQuery{From: "2026-12-01"}); !errors.Is(err, ErrBadRange) {
		t.Fatalf("from-without-to err = %v, want ErrBadRange", err)
	}
	if _, err := svc.List(ctx, AccessLogQuery{To: "2026-12-02"}); !errors.Is(err, ErrBadRange) {
		t.Fatalf("to-without-from err = %v, want ErrBadRange", err)
	}
	// span > 7 days → 422.
	if _, err := svc.List(ctx, AccessLogQuery{From: "2026-12-01", To: "2026-12-09"}); !errors.Is(err, ErrBadRange) {
		t.Fatalf("8-day span err = %v, want ErrBadRange", err)
	}
	// reversed → 422.
	if _, err := svc.List(ctx, AccessLogQuery{From: "2026-12-03", To: "2026-12-01"}); !errors.Is(err, ErrBadRange) {
		t.Fatalf("reversed span err = %v, want ErrBadRange", err)
	}

	// exactly 7 days is allowed (v11 MAX_RANGE_SECONDS).
	pg, err := svc.List(ctx, AccessLogQuery{From: "2026-12-01", To: "2026-12-08"})
	if err != nil {
		t.Fatalf("7-day span: %v", err)
	}
	if pg.Total != 4 {
		t.Fatalf("7-day span total = %d, want 4", pg.Total)
	}

	// range filters by created_at. The date-only `to` bound is compared as a
	// string (v11 whereBetween casts it to midnight), so 12-03 10:00:00 is
	// after the 12-03 upper bound and is excluded — only id 2 (12-02 09:00:00)
	// falls inside [12-02 00:00:00, 12-03 00:00:00].
	pg, err = svc.List(ctx, AccessLogQuery{From: "2026-12-02", To: "2026-12-03"})
	if err != nil {
		t.Fatalf("narrow span: %v", err)
	}
	if pg.Total != 1 || pg.Items[0].ID != 2 {
		t.Fatalf("12-02..12-03 = %+v, want ids [2]", pg.Items)
	}
}

func testV45326RequiresPermission(t *testing.T) {
	ctx := context.Background()

	t.Run("denied_reaches_no_store", func(t *testing.T) {
		store := newSpyStore()
		seedAccessLogs(store.MemoryStore)
		auth := newStubAuthorizer() // no access_log.read granted
		svc := NewAccessLogService(store, auth)

		_, err := svc.List(ctx, AccessLogQuery{})
		if !errors.Is(err, ErrForbidden) || Code(err) != CodeForbidden || HTTPStatus(err) != 403 {
			t.Fatalf("denied List = %v code %q status %d, want forbidden/403", err, Code(err), HTTPStatus(err))
		}
		if store.listAccessLogs != 0 {
			t.Fatalf("denied List reached the store (%d calls), want 0", store.listAccessLogs)
		}
		if len(auth.calls) != 1 || auth.calls[0] != PermAccessLogRead {
			t.Fatalf("authorizer calls = %v, want exactly [access_log.read]", auth.calls)
		}
	})

	t.Run("nil_authorizer_denies", func(t *testing.T) {
		store := newSpyStore()
		seedAccessLogs(store.MemoryStore)
		svc := NewAccessLogService(store, nil)
		if _, err := svc.List(ctx, AccessLogQuery{}); !errors.Is(err, ErrForbidden) {
			t.Fatalf("nil authorizer List = %v, want ErrForbidden", err)
		}
		if store.listAccessLogs != 0 {
			t.Fatalf("nil authorizer reached the store, want 0")
		}
	})

	t.Run("authorizer_error_fails_closed", func(t *testing.T) {
		store := newSpyStore()
		seedAccessLogs(store.MemoryStore)
		svc := NewAccessLogService(store, &stubAuthorizer{err: errors.New("casbin down")})
		if _, err := svc.List(ctx, AccessLogQuery{}); !errors.Is(err, ErrForbidden) {
			t.Fatalf("erroring authorizer List = %v, want ErrForbidden", err)
		}
		if store.listAccessLogs != 0 {
			t.Fatalf("erroring authorizer reached the store, want 0")
		}
	})
}

// --- user_access_log (V24962 / V25023) ---

func seedUserAccessLogs(m *MemoryStore) {
	m.SeedUserAccessLog(UserAccessLogRow{ID: 1, UserID: 0, UserName: "", Action: "login_fail", IP: "1.2.3.4", UA: "ua1", Anonymized: 0, CreatedAt: strp("2026-12-01 08:00:00")})
	m.SeedUserAccessLog(UserAccessLogRow{ID: 2, UserID: 7, UserName: "alice", Action: "login", IP: "5.6.7.8", UA: "ua2", Anonymized: 0, CreatedAt: strp("2026-12-02 09:00:00")})
	m.SeedUserAccessLog(UserAccessLogRow{ID: 3, UserID: 8, UserName: "bob", Action: "play", IP: "9.10.11.12", UA: "ua3", Anonymized: 1, CreatedAt: nil})
}

func testV24962ListFilters(t *testing.T) {
	store := NewMemoryStore()
	seedUserAccessLogs(store)
	svc := NewUserAccessLogService(store, newStubAuthorizer(PermUserAccessLogRead), nil)
	ctx := context.Background()

	pg, err := svc.List(ctx, UserAccessLogQuery{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if pg.Total != 3 {
		t.Fatalf("total = %d, want 3", pg.Total)
	}

	// user_id filter
	pg, err = svc.List(ctx, UserAccessLogQuery{UserID: int64p(7)})
	if err != nil {
		t.Fatalf("user_id filter: %v", err)
	}
	if pg.Total != 1 || pg.Items[0].ID != 2 {
		t.Fatalf("user_id=7 total = %d, want 1 (id 2)", pg.Total)
	}

	// action filter
	pg, err = svc.List(ctx, UserAccessLogQuery{Action: "login"})
	if err != nil {
		t.Fatalf("action filter: %v", err)
	}
	if pg.Total != 1 || pg.Items[0].ID != 2 {
		t.Fatalf("action=login total = %d, want 1", pg.Total)
	}

	// ip LIKE filter (substring, wildcards escaped)
	pg, err = svc.List(ctx, UserAccessLogQuery{IP: "2.3"})
	if err != nil {
		t.Fatalf("ip filter: %v", err)
	}
	if pg.Total != 1 || pg.Items[0].ID != 1 {
		t.Fatalf("ip LIKE 2.3 total = %d, want 1 (id 1)", pg.Total)
	}

	// user_name LIKE filter
	pg, err = svc.List(ctx, UserAccessLogQuery{UserName: "ali"})
	if err != nil {
		t.Fatalf("user_name filter: %v", err)
	}
	if pg.Total != 1 || pg.Items[0].ID != 2 {
		t.Fatalf("user_name LIKE ali total = %d, want 1 (id 2)", pg.Total)
	}

	// anonymized filter
	pg, err = svc.List(ctx, UserAccessLogQuery{Anonymized: intp(1)})
	if err != nil {
		t.Fatalf("anonymized filter: %v", err)
	}
	if pg.Total != 1 || pg.Items[0].ID != 3 {
		t.Fatalf("anonymized=1 total = %d, want 1 (id 3)", pg.Total)
	}
}

func testV24962BannedEnrichment(t *testing.T) {
	store := NewMemoryStore()
	seedUserAccessLogs(store)
	ctx := context.Background()

	// Hook: IP 5.6.7.8 → block id 42; IP 1.2.3.4 → block id 7.
	hook := func(_ context.Context, ips []string) (map[string]int64, error) {
		m := map[string]int64{}
		for _, ip := range ips {
			switch ip {
			case "5.6.7.8":
				m[ip] = 42
			case "1.2.3.4":
				m[ip] = 7
			}
		}
		return m, nil
	}

	svc := NewUserAccessLogService(store, newStubAuthorizer(PermUserAccessLogRead), hook)
	pg, err := svc.List(ctx, UserAccessLogQuery{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	byID := map[int64]UserAccessLogRow{}
	for _, it := range pg.Items {
		byID[it.ID] = it
	}
	if !byID[2].IsBanned || byID[2].IPBlockID == nil || *byID[2].IPBlockID != 42 {
		t.Fatalf("id 2 enrichment = %+v, want banned with block 42", byID[2])
	}
	if !byID[1].IsBanned || *byID[1].IPBlockID != 7 {
		t.Fatalf("id 1 enrichment = %+v, want banned with block 7", byID[1])
	}
	if byID[3].IsBanned || byID[3].IPBlockID != nil {
		t.Fatalf("id 3 enrichment = %+v, want unbanned", byID[3])
	}
}

// testV24962EnrichmentFailure is a fault injection: when the ActiveBlockIDs
// hook fails (e.g. the ip_block table read errors), List must surface the
// error rather than silently returning every row as unbanned — silently
// dropping the block data would let an operator misread a banned IP as clean.
func testV24962EnrichmentFailure(t *testing.T) {
	store := NewMemoryStore()
	seedUserAccessLogs(store)
	ctx := context.Background()

	boom := errors.New("ip_block read failed")
	svc := NewUserAccessLogService(store, newStubAuthorizer(PermUserAccessLogRead), func(context.Context, []string) (map[string]int64, error) {
		return nil, boom
	})
	if _, err := svc.List(ctx, UserAccessLogQuery{}); !errors.Is(err, boom) {
		t.Fatalf("List err = %v, want the hook error to propagate", err)
	}
}

func testV24962RequiresPermission(t *testing.T) {
	ctx := context.Background()
	store := newSpyStore()
	seedUserAccessLogs(store.MemoryStore)
	auth := newStubAuthorizer() // no security.read
	svc := NewUserAccessLogService(store, auth, nil)

	_, err := svc.List(ctx, UserAccessLogQuery{})
	if !errors.Is(err, ErrForbidden) || Code(err) != CodeForbidden || HTTPStatus(err) != 403 {
		t.Fatalf("denied List = %v code %q status %d, want forbidden/403", err, Code(err), HTTPStatus(err))
	}
	if store.listUserAccessLogs != 0 {
		t.Fatalf("denied List reached the store (%d calls), want 0", store.listUserAccessLogs)
	}
	if len(auth.calls) != 1 || auth.calls[0] != PermUserAccessLogRead {
		t.Fatalf("authorizer calls = %v, want exactly [security.read]", auth.calls)
	}
}

func testV25023Delete(t *testing.T) {
	store := NewMemoryStore()
	seedUserAccessLogs(store)
	svc := NewUserAccessLogService(store, newStubAuthorizer(PermUserAccessLogDelete), nil)
	ctx := context.Background()

	n, err := svc.Delete(ctx, DeleteTarget{IDs: []int64{1, 2}})
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if n != 2 {
		t.Fatalf("deleted = %d, want 2", n)
	}
	pg, _ := NewUserAccessLogService(store, newStubAuthorizer(PermUserAccessLogRead), nil).List(ctx, UserAccessLogQuery{})
	if pg.Total != 1 || pg.Items[0].ID != 3 {
		t.Fatalf("after delete total = %d, want 1 (id 3)", pg.Total)
	}

	// all
	n, err = svc.Delete(ctx, DeleteTarget{All: true})
	if err != nil {
		t.Fatalf("Delete all: %v", err)
	}
	if n != 1 {
		t.Fatalf("delete all = %d, want 1", n)
	}
	pg, _ = NewUserAccessLogService(store, newStubAuthorizer(PermUserAccessLogRead), nil).List(ctx, UserAccessLogQuery{})
	if pg.Total != 0 {
		t.Fatalf("after delete-all total = %d, want 0", pg.Total)
	}
}

func testV25023DeleteValidation(t *testing.T) {
	bad := []struct {
		name string
		raw  []byte
		want error
	}{
		{"not object", []byte(`[1,2]`), ErrDeleteNotObject},
		{"empty keys", []byte(`{}`), ErrDeleteKeys},
		{"both keys", []byte(`{"ids":[1],"all":true}`), ErrDeleteKeys},
		{"unknown key", []byte(`{"foo":1}`), ErrDeleteKeys},
		{"all false", []byte(`{"all":false}`), ErrDeleteAll},
		{"all string", []byte(`{"all":"true"}`), ErrDeleteAll},
		{"ids empty", []byte(`{"ids":[]}`), ErrDeleteIDs},
		{"ids object", []byte(`{"ids":{"a":1}}`), ErrDeleteIDs},
		{"ids float", []byte(`{"ids":[1.5]}`), ErrDeleteIDs},
		{"ids zero", []byte(`{"ids":[0]}`), ErrDeleteIDs},
		{"ids negative", []byte(`{"ids":[-1]}`), ErrDeleteIDs},
		{"ids string", []byte(`{"ids":["1"]}`), ErrDeleteIDs},
	}
	for _, c := range bad {
		_, err := DecodeDeleteTarget(c.raw)
		if !errors.Is(err, c.want) {
			t.Fatalf("%s: err = %v, want %v", c.name, err, c.want)
		}
	}

	// Valid ids, dedup + order preserved.
	target, err := DecodeDeleteTarget([]byte(`{"ids":[3,1,3,2]}`))
	if err != nil {
		t.Fatalf("valid ids: %v", err)
	}
	if target.All || len(target.IDs) != 3 || target.IDs[0] != 3 || target.IDs[1] != 1 || target.IDs[2] != 2 {
		t.Fatalf("valid ids target = %+v, want [3 1 2]", target)
	}

	// Valid all.
	target, err = DecodeDeleteTarget([]byte(`{"all":true}`))
	if err != nil || !target.All || len(target.IDs) != 0 {
		t.Fatalf("valid all target = %+v err=%v", target, err)
	}
}

func testV25023RequiresPermission(t *testing.T) {
	ctx := context.Background()
	store := newSpyStore()
	seedUserAccessLogs(store.MemoryStore)
	auth := newStubAuthorizer() // no security.update
	svc := NewUserAccessLogService(store, auth, nil)

	n, err := svc.Delete(ctx, DeleteTarget{IDs: []int64{1}})
	if !errors.Is(err, ErrForbidden) || n != 0 {
		t.Fatalf("denied Delete = %d/%v, want 0/ErrForbidden", n, err)
	}
	if store.deleteUserAccessLogs != 0 {
		t.Fatalf("denied Delete reached the store (%d calls), want 0", store.deleteUserAccessLogs)
	}
	if len(auth.calls) != 1 || auth.calls[0] != PermUserAccessLogDelete {
		t.Fatalf("authorizer calls = %v, want exactly [security.update]", auth.calls)
	}
}

// --- visit (V31745 / V31800) ---

func seedVisits(m *MemoryStore) {
	m.SeedVisit(VisitRow{ID: 1, UserID: 0, IP: "10.0.0.1", Referer: "http://a.example/x", CreatedAt: "2026-12-01 08:00:00"})
	m.SeedVisit(VisitRow{ID: 2, UserID: 5, IP: "10.0.0.2", Referer: "https://b.example/y", CreatedAt: "2026-12-03 09:00:00"})
	m.SeedVisit(VisitRow{ID: 3, UserID: 0, IP: "10.0.0.3", Referer: "", CreatedAt: "2026-12-05 10:00:00"})
}

func testV31745ListFilters(t *testing.T) {
	store := NewMemoryStore()
	seedVisits(store)
	// Fix "today" at 2026-12-06 so days=2 → since 2026-12-04 00:00:00.
	now := func() time.Time { return time.Date(2026, 12, 6, 15, 0, 0, 0, time.Local) }
	svc := NewVisitService(store, newStubAuthorizer(PermVisitRead), now)
	ctx := context.Background()

	pg, err := svc.List(ctx, VisitQuery{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if pg.Total != 3 {
		t.Fatalf("total = %d, want 3", pg.Total)
	}

	// user_id filter
	pg, err = svc.List(ctx, VisitQuery{UserID: int64p(5)})
	if err != nil {
		t.Fatalf("user_id filter: %v", err)
	}
	if pg.Total != 1 || pg.Items[0].ID != 2 {
		t.Fatalf("user_id=5 total = %d, want 1 (id 2)", pg.Total)
	}

	// days filter: days=2 → since 12-04, keeps id 3 only.
	pg, err = svc.List(ctx, VisitQuery{Days: intp(2)})
	if err != nil {
		t.Fatalf("days filter: %v", err)
	}
	if pg.Total != 1 || pg.Items[0].ID != 3 {
		t.Fatalf("days=2 total = %d, want 1 (id 3)", pg.Total)
	}

	// referer filter: bare "a.example" matches http://a.example/x only.
	pg, err = svc.List(ctx, VisitQuery{Referer: "http://a.example/x", RefererSet: true})
	if err != nil {
		t.Fatalf("referer filter: %v", err)
	}
	if pg.Total != 1 || pg.Items[0].ID != 1 {
		t.Fatalf("referer filter total = %d, want 1 (id 1)", pg.Total)
	}

	// referer with scheme stripped: "b.example" matches https://b.example/y.
	pg, err = svc.List(ctx, VisitQuery{Referer: "b.example", RefererSet: true})
	if err != nil {
		t.Fatalf("referer bare filter: %v", err)
	}
	if pg.Total != 1 || pg.Items[0].ID != 2 {
		t.Fatalf("referer bare total = %d, want 1 (id 2)", pg.Total)
	}
}

func testV31745VisitMid(t *testing.T) {
	store := NewMemoryStore()
	seedVisits(store)
	svc := NewVisitService(store, newStubAuthorizer(PermVisitRead), nil)
	ctx := context.Background()

	pg, err := svc.List(ctx, VisitQuery{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	byID := map[int64]VisitRow{}
	for _, it := range pg.Items {
		byID[it.ID] = it
	}
	if byID[1].VisitMid != 11 || byID[3].VisitMid != 11 {
		t.Fatalf("guest visit_mid = %d/%d, want 11/11", byID[1].VisitMid, byID[3].VisitMid)
	}
	if byID[2].VisitMid != 6 {
		t.Fatalf("member visit_mid = %d, want 6", byID[2].VisitMid)
	}
}

func testV31745RequiresPermission(t *testing.T) {
	ctx := context.Background()
	store := newSpyStore()
	seedVisits(store.MemoryStore)
	auth := newStubAuthorizer() // no visit.read
	svc := NewVisitService(store, auth, nil)

	_, err := svc.List(ctx, VisitQuery{})
	if !errors.Is(err, ErrForbidden) || Code(err) != CodeForbidden || HTTPStatus(err) != 403 {
		t.Fatalf("denied List = %v code %q status %d, want forbidden/403", err, Code(err), HTTPStatus(err))
	}
	if store.listVisits != 0 {
		t.Fatalf("denied List reached the store (%d calls), want 0", store.listVisits)
	}
	if len(auth.calls) != 1 || auth.calls[0] != PermVisitRead {
		t.Fatalf("authorizer calls = %v, want exactly [visit.read]", auth.calls)
	}
}

func testV31800Delete(t *testing.T) {
	store := NewMemoryStore()
	seedVisits(store)
	svc := NewVisitService(store, newStubAuthorizer(PermVisitDelete), nil)
	ctx := context.Background()

	n, err := svc.Delete(ctx, DeleteTarget{IDs: []int64{1}})
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if n != 1 {
		t.Fatalf("deleted = %d, want 1", n)
	}

	n, err = svc.Delete(ctx, DeleteTarget{All: true})
	if err != nil {
		t.Fatalf("Delete all: %v", err)
	}
	if n != 2 {
		t.Fatalf("delete all = %d, want 2", n)
	}
	pg, _ := NewVisitService(store, newStubAuthorizer(PermVisitRead), nil).List(ctx, VisitQuery{})
	if pg.Total != 0 {
		t.Fatalf("after delete-all total = %d, want 0", pg.Total)
	}
}

func testV31800RequiresPermission(t *testing.T) {
	ctx := context.Background()
	store := newSpyStore()
	seedVisits(store.MemoryStore)
	auth := newStubAuthorizer() // no visit.delete
	svc := NewVisitService(store, auth, nil)

	n, err := svc.Delete(ctx, DeleteTarget{IDs: []int64{1}})
	if !errors.Is(err, ErrForbidden) || n != 0 {
		t.Fatalf("denied Delete = %d/%v, want 0/ErrForbidden", n, err)
	}
	if store.deleteVisits != 0 {
		t.Fatalf("denied Delete reached the store (%d calls), want 0", store.deleteVisits)
	}
	if len(auth.calls) != 1 || auth.calls[0] != PermVisitDelete {
		t.Fatalf("authorizer calls = %v, want exactly [visit.delete]", auth.calls)
	}
}

// --- regression: literal % _ ! in LIKE filters ---

func testLikeLiteralEscape(t *testing.T) {
	ctx := context.Background()

	store := NewMemoryStore()
	store.SeedUserAccessLog(UserAccessLogRow{ID: 1, UserID: 1, UserName: "a_b", Action: "login", IP: "1.2.3.4"})
	store.SeedUserAccessLog(UserAccessLogRow{ID: 2, UserID: 2, UserName: "aXb", Action: "login", IP: "1.2.3.5"})
	store.SeedUserAccessLog(UserAccessLogRow{ID: 3, UserID: 3, UserName: "a%b", Action: "login", IP: "1.2.3.6"})
	store.SeedUserAccessLog(UserAccessLogRow{ID: 4, UserID: 4, UserName: "a!b", Action: "login", IP: "1.2.3.7"})
	svc := NewUserAccessLogService(store, newStubAuthorizer(PermUserAccessLogRead), nil)

	// `_` must match literally, not as a single-char wildcard.
	pg, err := svc.List(ctx, UserAccessLogQuery{UserName: "a_b"})
	if err != nil {
		t.Fatalf("underscore filter: %v", err)
	}
	if pg.Total != 1 || pg.Items[0].ID != 1 {
		t.Fatalf("user_name=a_b total = %d, want 1 (id 1)", pg.Total)
	}

	// `%` must match literally, not as a multi-char wildcard.
	pg, err = svc.List(ctx, UserAccessLogQuery{UserName: "a%b"})
	if err != nil {
		t.Fatalf("percent filter: %v", err)
	}
	if pg.Total != 1 || pg.Items[0].ID != 3 {
		t.Fatalf("user_name=a%%b total = %d, want 1 (id 3)", pg.Total)
	}

	// `!` is the explicit ESCAPE char and must match itself literally.
	pg, err = svc.List(ctx, UserAccessLogQuery{UserName: "a!b"})
	if err != nil {
		t.Fatalf("bang filter: %v", err)
	}
	if pg.Total != 1 || pg.Items[0].ID != 4 {
		t.Fatalf("user_name=a!b total = %d, want 1 (id 4)", pg.Total)
	}

	// referer containing a percent-encoded path must be prefix-matched literally.
	vstore := NewMemoryStore()
	vstore.SeedVisit(VisitRow{ID: 1, UserID: 0, IP: "x", Referer: "https://a.example/%E4%B8%AD", CreatedAt: "2026-12-01 00:00:00"})
	vstore.SeedVisit(VisitRow{ID: 2, UserID: 0, IP: "y", Referer: "https://a.example/abc", CreatedAt: "2026-12-01 00:00:00"})
	vsvc := NewVisitService(vstore, newStubAuthorizer(PermVisitRead), nil)
	vpg, err := vsvc.List(ctx, VisitQuery{Referer: "https://a.example/%E4", RefererSet: true})
	if err != nil {
		t.Fatalf("referer percent filter: %v", err)
	}
	if vpg.Total != 1 || vpg.Items[0].ID != 1 {
		t.Fatalf("referer percent total = %d, want 1 (id 1)", vpg.Total)
	}
}

// --- P2 regression: referer present but empty ---

func testRefererEmptyPresent(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	seedVisits(store) // id 1 http://, id 2 https://, id 3 "" referer
	svc := NewVisitService(store, newStubAuthorizer(PermVisitRead), nil)

	// v11 array_key_exists: an empty referer still adds the http(s)://% prefix
	// condition, so only scheme-prefixed referers (ids 1,2) match; id 3's empty
	// referer is excluded.
	pg, err := svc.List(ctx, VisitQuery{Referer: "", RefererSet: true})
	if err != nil {
		t.Fatalf("empty referer: %v", err)
	}
	if pg.Total != 2 {
		t.Fatalf("empty referer total = %d, want 2 (ids 1,2)", pg.Total)
	}
	for _, it := range pg.Items {
		if it.ID == 3 {
			t.Fatalf("empty referer filter returned the empty-referer row id 3")
		}
	}

	// Absent referer (RefererSet=false) must NOT filter: all 3 rows return.
	pg, err = svc.List(ctx, VisitQuery{})
	if err != nil {
		t.Fatalf("absent referer: %v", err)
	}
	if pg.Total != 3 {
		t.Fatalf("absent referer total = %d, want 3", pg.Total)
	}

	// DecodeVisitQuery must set RefererSet for a present-but-empty key.
	q, err := DecodeVisitQuery(map[string]string{"referer": ""})
	if err != nil {
		t.Fatalf("decode empty referer: %v", err)
	}
	if !q.RefererSet || q.Referer != "" {
		t.Fatalf("decode empty referer = %+v, want RefererSet=true Referer=\"\"", q)
	}
	q, err = DecodeVisitQuery(map[string]string{})
	if err != nil {
		t.Fatalf("decode absent referer: %v", err)
	}
	if q.RefererSet {
		t.Fatalf("decode absent referer = %+v, want RefererSet=false", q)
	}
}
