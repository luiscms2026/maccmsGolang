package replaceflag

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newTestDB opens a temp-file SQLite database with the two vod source tables
// (vod_play_source / vod_down_source) created from the GORM models, so the test
// exercises the same column and unique-index contracts the models declare.
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "replaceflag.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.VodPlaySource{}, &entity.VodDownSource{}); err != nil {
		t.Fatalf("automigrate source tables: %v", err)
	}
	return db
}

// seedPlay inserts one vod_play_source row.
func seedPlay(t *testing.T, db *gorm.DB, vodID uint32, sid uint8, flag string) {
	t.Helper()
	if err := db.Create(&entity.VodPlaySource{VodID: vodID, SID: sid, Flag: flag}).Error; err != nil {
		t.Fatalf("seed play source: %v", err)
	}
}

// seedDown inserts one vod_down_source row.
func seedDown(t *testing.T, db *gorm.DB, vodID uint32, sid uint8, flag string) {
	t.Helper()
	if err := db.Create(&entity.VodDownSource{VodID: vodID, SID: sid, Flag: flag}).Error; err != nil {
		t.Fatalf("seed down source: %v", err)
	}
}

// flagCount returns how many rows in the model have the given flag.
func flagCount(t *testing.T, db *gorm.DB, model any, flag string) int64 {
	t.Helper()
	var n int64
	if err := db.Model(model).Where("flag = ?", flag).Count(&n).Error; err != nil {
		t.Fatalf("count flag=%q: %v", flag, err)
	}
	return n
}

// req decodes a JSON object literal into a Request.
func req(t *testing.T, body string) Request {
	t.Helper()
	var r Request
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		t.Fatalf("unmarshal %q: %v", body, err)
	}
	return r
}

// validate parses and validates a request body, returning the normalized Parsed.
func validate(t *testing.T, body string) *Parsed {
	t.Helper()
	p, err := Validate(req(t, body))
	if err != nil {
		t.Fatalf("Validate(%s) = %v, want nil", body, err)
	}
	return p
}

// wantCode asserts Validate returns a *ValidationError with the given code and
// (when field is non-empty) the given field.
func wantCode(t *testing.T, body, code, field string) {
	t.Helper()
	_, err := Validate(req(t, body))
	if err == nil {
		t.Fatalf("Validate(%s) = nil, want %q", body, code)
	}
	if got := ValidationCode(err); got != code {
		t.Fatalf("Validate(%s) code = %q, want %q", body, got, code)
	}
	var ve *ValidationError
	if !asValidation(err, &ve) {
		t.Fatalf("Validate(%s) error is not *ValidationError: %T", body, err)
	}
	if field != "" && ve.Field != field {
		t.Fatalf("Validate(%s) field = %q, want %q", body, ve.Field, field)
	}
}

func asValidation(err error, target **ValidationError) bool {
	for err != nil {
		if ve, ok := err.(*ValidationError); ok {
			*target = ve
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

// bumpRecorder counts the post-commit domain bump.
type bumpRecorder struct{ n int }

func (r *bumpRecorder) sink() PostCommit {
	return PostCommit{
		BumpDomain: func(_ context.Context, _ string) { r.n++ },
	}
}

// TestD02 is the domain-02 entry for this slice, grouping the replace-flag
// acceptance under stable sub-test names so `go test -run '^TestD02$'` selects
// them instead of silently matching zero tests.
func TestD02(t *testing.T) {
	t.Run("G06", func(t *testing.T) {
		t.Run("replace_flag_old_to_new", testReplaceFlagOldToNew)
		t.Run("old_equals_new_rejected", testOldEqualsNewRejected)
	})
}

// testReplaceFlagOldToNew is domains/02-vod.md G06 positive: replace-flag
// {old:"a",new:"b"} turns every flag=a row (play and down) into b, leaves other
// flags untouched, returns the per-table counts and bumps the cache domain once.
func testReplaceFlagOldToNew(t *testing.T) {
	db := newTestDB(t)
	seedPlay(t, db, 1, 1, "a")
	seedPlay(t, db, 1, 2, "a")
	seedPlay(t, db, 2, 1, "a")
	seedPlay(t, db, 3, 1, "b")
	seedPlay(t, db, 4, 1, "c")
	seedDown(t, db, 1, 1, "a")
	seedDown(t, db, 2, 1, "a")
	seedDown(t, db, 3, 1, "d")

	rec := &bumpRecorder{}
	svc := New(db, rec.sink())
	ctx := context.Background()

	res, err := svc.Replace(ctx, *validate(t, `{"old":"a","new":"b"}`))
	if err != nil {
		t.Fatalf("Replace(old=a,new=b) = %v, want nil", err)
	}
	if res.Play != 3 || res.Down != 2 {
		t.Fatalf("Replace result = %+v, want play=3 down=2", res)
	}

	if n := flagCount(t, db, &entity.VodPlaySource{}, "a"); n != 0 {
		t.Fatalf("play flag=a rows = %d, want 0", n)
	}
	if n := flagCount(t, db, &entity.VodPlaySource{}, "b"); n != 4 {
		t.Fatalf("play flag=b rows = %d, want 4 (3 replaced + 1 original)", n)
	}
	if n := flagCount(t, db, &entity.VodPlaySource{}, "c"); n != 1 {
		t.Fatalf("play flag=c rows = %d, want 1 (untouched)", n)
	}
	if n := flagCount(t, db, &entity.VodDownSource{}, "a"); n != 0 {
		t.Fatalf("down flag=a rows = %d, want 0", n)
	}
	if n := flagCount(t, db, &entity.VodDownSource{}, "b"); n != 2 {
		t.Fatalf("down flag=b rows = %d, want 2", n)
	}
	if n := flagCount(t, db, &entity.VodDownSource{}, "d"); n != 1 {
		t.Fatalf("down flag=d rows = %d, want 1 (untouched)", n)
	}

	if rec.n != 1 {
		t.Fatalf("BumpDomain calls = %d, want 1", rec.n)
	}
}

// testOldEqualsNewRejected is domains/02-vod.md G06 counter: old == new (also
// after normalization, e.g. pure digits) is rejected with validation_failed
// before touching storage. Validate is the gate; the HTTP adapter rejects 422
// without ever calling Replace.
func testOldEqualsNewRejected(t *testing.T) {
	cases := []string{
		`{"old":"a","new":"a"}`,
		`{"old":"a","new":"a","scope":"play"}`,
		// Pure-digit codes both normalize to "1_" and are therefore equal.
		`{"old":"1","new":"1"}`,
		// Whitespace-only difference collapses after trim.
		`{"old":" a ","new":"a"}`,
	}
	for _, c := range cases {
		wantCode(t, c, CodeValidationFailed, "")
	}
}

func TestValidateRejections(t *testing.T) {
	t.Run("unknown_key", func(t *testing.T) {
		wantCode(t, `{"old":"a","new":"b","bogus":1}`, CodeValidationFailed, "bogus")
		// A non-identifier key is not reflected back in field (issue #1719).
		_, err := Validate(req(t, `{"old":"a","new":"b","a b":1}`))
		if err == nil {
			t.Fatal("Validate() = nil, want validation_failed")
		}
		var ve *ValidationError
		if !asValidation(err, &ve) {
			t.Fatalf("error is not *ValidationError: %T", err)
		}
		if ve.Field != "" {
			t.Fatalf("field = %q, want empty (non-identifier key must not be reflected)", ve.Field)
		}
	})

	t.Run("old_new_required_and_non_null", func(t *testing.T) {
		cases := []string{
			`{}`,
			`{"old":"a"}`,
			`{"new":"b"}`,
			`{"old":null,"new":"b"}`,
			`{"old":"a","new":null}`,
			`{"old":"","new":"b"}`,   // empty after trim
			`{"old":"a","new":""}`,   // empty after trim
			`{"old":123,"new":"b"}`,  // non-string old
			`{"old":"a","new":true}`, // non-string new
		}
		for _, c := range cases {
			wantCode(t, c, CodeValidationFailed, "")
		}
	})

	t.Run("invalid_scope", func(t *testing.T) {
		cases := []string{
			`{"old":"a","new":"b","scope":"sideways"}`,
			`{"old":"a","new":"b","scope":1}`,
			`{"old":"a","new":"b","scope":true}`,
			`{"old":"a","new":"b","scope":{}}`,
		}
		for _, c := range cases {
			wantCode(t, c, CodeValidationFailed, "")
		}
	})

	t.Run("code_format", func(t *testing.T) {
		// 31-char code exceeds the {1,30} cap.
		wantCode(t, `{"old":"`+longCode(31)+`","new":"b"}`, CodeValidationFailed, "")
		wantCode(t, `{"old":"a","new":"`+longCode(31)+`"}`, CodeValidationFailed, "")
	})

	t.Run("scope_null_defaults_to_both", func(t *testing.T) {
		p := validate(t, `{"old":"a","new":"b","scope":null}`)
		if p.Scope != ScopeBoth {
			t.Fatalf("scope = %q, want both (null scope is absent)", p.Scope)
		}
	})
}

func TestNormalizePlayCodeDigits(t *testing.T) {
	// Pure-digit old/new gain a trailing "_", matching v11 normalizePlayCode, so
	// replace-flag {"old":"123","new":"b"} matches flag="123_" rows, not "123".
	p := validate(t, `{"old":"123","new":"b"}`)
	if p.Old != "123_" || p.New != "b" {
		t.Fatalf("normalized = old=%q new=%q, want old=123_ new=b", p.Old, p.New)
	}

	db := newTestDB(t)
	seedPlay(t, db, 1, 1, "123_")
	seedPlay(t, db, 2, 1, "123") // should NOT match (normalized old is "123_")
	rec := &bumpRecorder{}
	svc := New(db, rec.sink())

	res, err := svc.Replace(context.Background(), *p)
	if err != nil {
		t.Fatalf("Replace = %v, want nil", err)
	}
	if res.Play != 1 {
		t.Fatalf("Play = %d, want 1 (only the 123_ row matches)", res.Play)
	}
	if n := flagCount(t, db, &entity.VodPlaySource{}, "123_"); n != 0 {
		t.Fatalf("flag=123_ rows = %d, want 0", n)
	}
	if n := flagCount(t, db, &entity.VodPlaySource{}, "b"); n != 1 {
		t.Fatalf("flag=b rows = %d, want 1", n)
	}
	if n := flagCount(t, db, &entity.VodPlaySource{}, "123"); n != 1 {
		t.Fatalf("flag=123 rows = %d, want 1 (not replaced)", n)
	}
}

func TestScopePlayDownBoth(t *testing.T) {
	seed := func(t *testing.T, db *gorm.DB) {
		t.Helper()
		seedPlay(t, db, 1, 1, "a")
		seedPlay(t, db, 2, 1, "a")
		seedDown(t, db, 1, 1, "a")
		seedDown(t, db, 2, 1, "a")
	}

	t.Run("play_only", func(t *testing.T) {
		db := newTestDB(t)
		seed(t, db)
		svc := New(db, PostCommit{})
		res, err := svc.Replace(context.Background(), *validate(t, `{"old":"a","new":"b","scope":"play"}`))
		if err != nil {
			t.Fatalf("Replace = %v, want nil", err)
		}
		if res.Play != 2 || res.Down != 0 {
			t.Fatalf("result = %+v, want play=2 down=0", res)
		}
		if n := flagCount(t, db, &entity.VodDownSource{}, "a"); n != 2 {
			t.Fatalf("down flag=a rows = %d, want 2 (scope=play must not touch down)", n)
		}
	})

	t.Run("down_only", func(t *testing.T) {
		db := newTestDB(t)
		seed(t, db)
		svc := New(db, PostCommit{})
		res, err := svc.Replace(context.Background(), *validate(t, `{"old":"a","new":"b","scope":"down"}`))
		if err != nil {
			t.Fatalf("Replace = %v, want nil", err)
		}
		if res.Play != 0 || res.Down != 2 {
			t.Fatalf("result = %+v, want play=0 down=2", res)
		}
		if n := flagCount(t, db, &entity.VodPlaySource{}, "a"); n != 2 {
			t.Fatalf("play flag=a rows = %d, want 2 (scope=down must not touch play)", n)
		}
	})
}

func TestReplaceNoMatchDoesNotBump(t *testing.T) {
	db := newTestDB(t)
	seedPlay(t, db, 1, 1, "x")
	rec := &bumpRecorder{}
	svc := New(db, rec.sink())

	res, err := svc.Replace(context.Background(), *validate(t, `{"old":"a","new":"b"}`))
	if err != nil {
		t.Fatalf("Replace = %v, want nil", err)
	}
	if res.Play != 0 || res.Down != 0 {
		t.Fatalf("result = %+v, want play=0 down=0", res)
	}
	if rec.n != 0 {
		t.Fatalf("BumpDomain calls = %d, want 0 (no match → no bump)", rec.n)
	}
	if n := flagCount(t, db, &entity.VodPlaySource{}, "x"); n != 1 {
		t.Fatalf("flag=x rows = %d, want 1 (untouched)", n)
	}
}

func TestReplaceChunksAcrossBatchBoundary(t *testing.T) {
	// More rows than chunkSize (1000) exercise the id-ascending chunk loop: the
	// first chunk updates the first 1000 rows, the second chunk the remainder.
	db := newTestDB(t)
	const total = chunkSize + 5
	rows := make([]entity.VodPlaySource, total)
	for i := range rows {
		rows[i] = entity.VodPlaySource{VodID: uint32(i + 1), SID: 1, Flag: "a"}
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatalf("batch seed play sources: %v", err)
	}
	rec := &bumpRecorder{}
	svc := New(db, rec.sink())

	res, err := svc.Replace(context.Background(), *validate(t, `{"old":"a","new":"b"}`))
	if err != nil {
		t.Fatalf("Replace = %v, want nil", err)
	}
	if res.Play != total {
		t.Fatalf("Play = %d, want %d", res.Play, total)
	}
	if n := flagCount(t, db, &entity.VodPlaySource{}, "a"); n != 0 {
		t.Fatalf("flag=a rows = %d, want 0", n)
	}
	if n := flagCount(t, db, &entity.VodPlaySource{}, "b"); n != total {
		t.Fatalf("flag=b rows = %d, want %d", n, total)
	}
}

func longCode(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = 'a'
	}
	return string(b)
}
