package auditrule

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/publish"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// fixedNow is a deterministic clock shared by the create/update/flush tests so
// timestamps agree.
var fixedNow = time.Date(2024, time.June, 5, 12, 0, 0, 0, time.UTC)

// newFixture opens a temp-file SQLite database and auto-migrates the two tables
// this slice owns, then builds the Service / HitService / Flusher over the same
// db and in-memory buffer, all pinned to fixedNow. All data is synthetic.
func newFixture(t *testing.T) (*gorm.DB, *Service, *HitService, *Flusher, *MemoryBuffer) {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "auditrule.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)

	if err := db.AutoMigrate(&Rule{}, &Hit{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}

	svc := New(db)
	svc.now = func() time.Time { return fixedNow }

	buf := NewMemoryBuffer()
	hits := NewHitService(db, buf)

	fl := NewFlusher(db)
	fl.now = func() time.Time { return fixedNow }

	return db, svc, hits, fl, buf
}

func strptr(s string) *string { return &s }
func intptr(i int) *int       { return &i }

// countRules / countHits are the DB-truth helpers.
func countRules(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&Rule{}).Count(&n).Error; err != nil {
		t.Fatalf("count rules: %v", err)
	}
	return n
}

func countHits(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&Hit{}).Count(&n).Error; err != nil {
		t.Fatalf("count hits: %v", err)
	}
	return n
}

func wantValidation(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("err = nil, want validation_failed (422)")
	}
	if Code(err) != CodeValidationFailed {
		t.Fatalf("Code(err) = %q, want %q (err=%v)", Code(err), CodeValidationFailed, err)
	}
}

func wantNotFound(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("err = nil, want not_found (404)")
	}
	if Code(err) != CodeNotFound {
		t.Fatalf("Code(err) = %q, want %q (err=%v)", Code(err), CodeNotFound, err)
	}
}

// TestD02 is the domain-02 entry for this slice. It owns the V13021–V13249
// business logic (the six vod-audit-rules / audit-hits endpoints' service half):
// rule CRUD with type/action enum validation, the enabled-rule assembly that
// feeds publish.ApplyAudit, and the asynchronous buffered hit write with its
// per-rule / cross-rule reads. It is selected by `go test -run '^TestD02$'`.
func TestD02(t *testing.T) {
	t.Run("V13021_List", testList)
	t.Run("V13076_Create", testCreate)
	t.Run("V13124_Update", testUpdate)
	t.Run("V13166_Delete", testDelete)
	t.Run("V13196_HitsForRule", testHitsForRule)
	t.Run("V13249_ListHits", testListHits)
	t.Run("EnabledRules", testEnabledRules)
	t.Run("RecordIsBufferedAndFlushWrites", testRecordIsBufferedAndFlushWrites)
}

func testCreate(t *testing.T) {
	ctx := context.Background()
	db, svc, _, _, _ := newFixture(t)

	// Valid create with defaults: name + type=pic_empty (empty pattern allowed)
	// → action=2, status=1, sort=0, remark/pattern default to empty.
	rule, err := svc.Create(ctx, Input{Name: strptr("测试规则"), Type: strptr("pic_empty")})
	if err != nil {
		t.Fatalf("Create err = %v, want nil", err)
	}
	if rule.Type != string(publish.RulePicEmpty) || rule.Action != 2 || rule.Status != 1 || rule.Sort != 0 {
		t.Fatalf("Create defaults = type=%q action=%d status=%d sort=%d, want pic_empty/2/1/0",
			rule.Type, rule.Action, rule.Status, rule.Sort)
	}

	// Valid explicit fields.
	rule2, err := svc.Create(ctx, Input{
		Name:    strptr("驳回含敏感词"),
		Type:    strptr("title_keyword"),
		Pattern: strptr("敏感词"),
		Action:  intptr(2),
		Remark:  strptr("命中敏感词"),
		Status:  intptr(1),
		Sort:    intptr(-5),
	})
	if err != nil {
		t.Fatalf("Create explicit err = %v, want nil", err)
	}
	if rule2.Sort != -5 || rule2.Remark != "命中敏感词" {
		t.Fatalf("Create explicit = sort=%d remark=%q", rule2.Sort, rule2.Remark)
	}

	// Negative: type outside the three values → 422, no row written.
	before := countRules(t, db)
	_, err = svc.Create(ctx, Input{Name: strptr("x"), Type: strptr("foo")})
	wantValidation(t, err)
	if got := countRules(t, db); got != before {
		t.Fatalf("invalid type wrote a row: count %d -> %d", before, got)
	}

	// Negative: action outside 0/1/2 → 422, no row written.
	_, err = svc.Create(ctx, Input{Name: strptr("x"), Action: intptr(3)})
	wantValidation(t, err)
	if got := countRules(t, db); got != before {
		t.Fatalf("invalid action wrote a row: count %d -> %d", before, got)
	}
	_, err = svc.Create(ctx, Input{Name: strptr("x"), Action: intptr(-1)})
	wantValidation(t, err)

	// Negative: empty name → 422.
	_, err = svc.Create(ctx, Input{Name: strptr("   ")})
	wantValidation(t, err)

	// Negative: title_keyword with empty pattern → 422.
	_, err = svc.Create(ctx, Input{Name: strptr("x"), Type: strptr("title_keyword"), Pattern: strptr("  ")})
	wantValidation(t, err)

	// Negative: invalid status (outside 0/1) → 422.
	_, err = svc.Create(ctx, Input{Name: strptr("x"), Status: intptr(2)})
	wantValidation(t, err)

	// Negative: name with a control char → 422 (FormatCharGuard).
	_, err = svc.Create(ctx, Input{Name: strptr("bad\nname")})
	wantValidation(t, err)

	if got := countRules(t, db); got != 2 {
		t.Fatalf("after negatives count = %d, want 2 (only the two valid creates)", got)
	}
}

// TestEnumRangeValidationBeforeNarrowing locks the P1 fix from the first
// review: action/status/sort must be validated on the raw submitted int BEFORE
// any uint8/int32 cast. The previous implementation narrowed first, so
// 258→2, 256→0, 2147483648→-2147483648 slipped through the enum/range checks
// and were written. All of these must now be 422 with zero rows written.
func TestEnumRangeValidationBeforeNarrowing(t *testing.T) {
	ctx := context.Background()
	db, svc, _, _, _ := newFixture(t)

	overflowAction := []int{256, 257, 258, 255, -1, 3}
	overflowStatus := []int{256, 257, 2, -1}
	overflowSort := []int{2147483648, 4294967296, -2147483649}

	for _, v := range overflowAction {
		_, err := svc.Create(ctx, Input{Name: strptr("x"), Action: intptr(v)})
		wantValidation(t, err)
	}
	for _, v := range overflowStatus {
		_, err := svc.Create(ctx, Input{Name: strptr("x"), Status: intptr(v)})
		wantValidation(t, err)
	}
	for _, v := range overflowSort {
		_, err := svc.Create(ctx, Input{Name: strptr("x"), Sort: intptr(v)})
		wantValidation(t, err)
	}
	if got := countRules(t, db); got != 0 {
		t.Fatalf("overflow inputs wrote %d rows, want 0", got)
	}

	// Boundary values that must still be accepted.
	okSort, err := svc.Create(ctx, Input{Name: strptr("边界"), Type: strptr("pic_empty"), Sort: intptr(2147483647)})
	if err != nil {
		t.Fatalf("sort=2147483647 rejected: %v, want accepted", err)
	}
	if okSort.Sort != 2147483647 {
		t.Fatalf("sort=2147483647 stored as %d", okSort.Sort)
	}
	okAction, err := svc.Create(ctx, Input{Name: strptr("待审"), Type: strptr("pic_empty"), Action: intptr(0)})
	if err != nil || okAction.Action != 0 {
		t.Fatalf("action=0 rejected/stored wrong: err=%v action=%d", err, okAction.Action)
	}

	// The same narrowing must not happen on the update path: an overflow
	// submitted value is 422 and the stored row is left untouched.
	rule, err := svc.Create(ctx, Input{Name: strptr("原值"), Type: strptr("pic_empty"), Action: intptr(1), Sort: intptr(7)})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	for _, v := range overflowAction {
		if _, err := svc.Update(ctx, rule.ID, Input{Action: intptr(v)}); err == nil {
			t.Fatalf("Update(action=%d) accepted, want 422", v)
		}
	}
	for _, v := range overflowStatus {
		if _, err := svc.Update(ctx, rule.ID, Input{Status: intptr(v)}); err == nil {
			t.Fatalf("Update(status=%d) accepted, want 422", v)
		}
	}
	for _, v := range overflowSort {
		if _, err := svc.Update(ctx, rule.ID, Input{Sort: intptr(v)}); err == nil {
			t.Fatalf("Update(sort=%d) accepted, want 422", v)
		}
	}
	var row Rule
	if err := db.First(&row, rule.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if row.Action != 1 || row.Sort != 7 {
		t.Fatalf("row mutated by overflow updates: action=%d sort=%d, want 1/7", row.Action, row.Sort)
	}
}

// TestWithOnChange verifies the invalidation seam is actually reachable: the
// callback fires after each write (create/update/delete), exactly once per op.
func TestWithOnChange(t *testing.T) {
	ctx := context.Background()
	db, _, _, _, _ := newFixture(t)

	calls := 0
	svc := New(db, WithOnChange(func(context.Context) { calls++ }))
	svc.now = func() time.Time { return fixedNow }

	r, err := svc.Create(ctx, Input{Name: strptr("a"), Type: strptr("pic_empty")})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := svc.Update(ctx, r.ID, Input{Name: strptr("b")}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if err := svc.Delete(ctx, r.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if calls != 3 {
		t.Fatalf("onChange calls = %d, want 3 (one per write)", calls)
	}
}

func testUpdate(t *testing.T) {
	ctx := context.Background()
	_, svc, _, _, _ := newFixture(t)

	rule, err := svc.Create(ctx, Input{
		Name:    strptr("原名"),
		Type:    strptr("pic_empty"),
		Pattern: strptr(""),
		Action:  intptr(1),
		Remark:  strptr("旧备注"),
		Status:  intptr(1),
		Sort:    intptr(3),
	})
	if err != nil {
		t.Fatalf("Create err = %v", err)
	}

	// Partial update: only name submitted → other fields keep stored values.
	updated, err := svc.Update(ctx, rule.ID, Input{Name: strptr("新名")})
	if err != nil {
		t.Fatalf("Update err = %v", err)
	}
	if updated.Name != "新名" || updated.Type != "pic_empty" || updated.Action != 1 || updated.Remark != "旧备注" || updated.Sort != 3 {
		t.Fatalf("partial update = %+v, want merged values", updated)
	}

	// Negative: invalid type → 422 and value unchanged.
	_, err = svc.Update(ctx, rule.ID, Input{Type: strptr("nope")})
	wantValidation(t, err)

	// Negative: invalid action → 422 and value unchanged.
	_, err = svc.Update(ctx, rule.ID, Input{Action: intptr(9)})
	wantValidation(t, err)

	// Negative: missing id → 404.
	_, err = svc.Update(ctx, 999999, Input{Name: strptr("x")})
	wantNotFound(t, err)

	// The stored value is still the merged "新名".
	var row Rule
	if err := svc.db.First(&row, rule.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if row.Name != "新名" || row.Type != "pic_empty" || row.Action != 1 {
		t.Fatalf("after invalid updates row = %+v, want name=新名 type=pic_empty action=1", row)
	}
}

func testDelete(t *testing.T) {
	ctx := context.Background()
	db, svc, _, _, _ := newFixture(t)

	rule, err := svc.Create(ctx, Input{Name: strptr("待删"), Type: strptr("pic_empty")})
	if err != nil {
		t.Fatalf("Create err = %v", err)
	}

	if err := svc.Delete(ctx, rule.ID); err != nil {
		t.Fatalf("Delete err = %v", err)
	}
	if got := countRules(t, db); got != 0 {
		t.Fatalf("after delete count = %d, want 0", got)
	}

	// Deleting a missing id → 404.
	wantNotFound(t, svc.Delete(ctx, rule.ID))
}

func testList(t *testing.T) {
	ctx := context.Background()
	_, svc, _, _, _ := newFixture(t)

	// Three rules with different sort/status/type, inserted out of order.
	mk := func(name, typ string, action, status, sort int) uint32 {
		r, err := svc.Create(ctx, Input{
			Name: strptr(name), Type: strptr(typ), Pattern: strptr("kw"),
			Action: intptr(action), Status: intptr(status), Sort: intptr(sort),
		})
		if err != nil {
			t.Fatalf("Create %s: %v", name, err)
		}
		return r.ID
	}
	mk("c规则", "pic_empty", 1, 1, 10)
	mk("a规则", "title_keyword", 2, 1, 1)
	mk("b规则", "pic_invalid", 0, 0, 5)

	// Unfiltered: sort ASC (a=1, b=5, c=10).
	page, err := svc.List(ctx, 1, 10, ListFilter{})
	if err != nil {
		t.Fatalf("List err = %v", err)
	}
	if page.Total != 3 {
		t.Fatalf("List total = %d, want 3", page.Total)
	}
	if len(page.Items) != 3 || page.Items[0].Name != "a规则" || page.Items[1].Name != "b规则" || page.Items[2].Name != "c规则" {
		t.Fatalf("List order = %+v, want a规则,b规则,c规则 by sort asc", names(page.Items))
	}

	// status=0 filter → only b规则.
	page, err = svc.List(ctx, 1, 10, ListFilter{Status: intptr(0)})
	if err != nil {
		t.Fatalf("List status=0 err = %v", err)
	}
	if page.Total != 1 || page.Items[0].Name != "b规则" {
		t.Fatalf("List status=0 = %v, want only b规则", names(page.Items))
	}

	// type filter → only pic_empty (c规则).
	page, err = svc.List(ctx, 1, 10, ListFilter{Type: strptr("pic_empty")})
	if err != nil {
		t.Fatalf("List type err = %v", err)
	}
	if page.Total != 1 || page.Items[0].Name != "c规则" {
		t.Fatalf("List type=pic_empty = %v, want only c规则", names(page.Items))
	}

	// wd filter over pattern → all three (patterns are all 'kw').
	page, err = svc.List(ctx, 1, 10, ListFilter{WD: strptr("kw")})
	if err != nil {
		t.Fatalf("List wd err = %v", err)
	}
	if page.Total != 3 {
		t.Fatalf("List wd total = %d, want 3 (all patterns are 'kw')", page.Total)
	}

	// Pagination: page 1 per_page 2 → first two (a规则,b规则).
	page, err = svc.List(ctx, 1, 2, ListFilter{})
	if err != nil {
		t.Fatalf("List page1 err = %v", err)
	}
	if page.Total != 3 || len(page.Items) != 2 || page.Items[0].Name != "a规则" {
		t.Fatalf("List page1 = %v (total=%d), want a规则,b规则", names(page.Items), page.Total)
	}
}

// TestListWDIsLiteral locks the MySQL-8.4 P1 fix: the wd filter must treat the
// LIKE wildcards %/_ (and the escape char !) as literals, and the generated SQL
// must use a portable escape clause (ESCAPE '!', not ESCAPE '\' which MySQL 8.4
// rejects as a 1064 syntax error). Rows whose name/pattern/remark contain a
// literal %/_/! must only match when the search term contains the same literal,
// never as a wildcard.
func TestListWDIsLiteral(t *testing.T) {
	ctx := context.Background()
	_, svc, _, _, _ := newFixture(t)

	mk := func(name, pattern string) {
		if _, err := svc.Create(ctx, Input{
			Name: strptr(name), Type: strptr("title_keyword"), Pattern: strptr(pattern),
			Action: intptr(2), Status: intptr(1), Sort: intptr(0),
		}); err != nil {
			t.Fatalf("Create %q: %v", name, err)
		}
	}
	mk("百分号%规则", "普通词")
	mk("下划线_规则", "普通词")
	mk("感叹号!规则", "普通词")
	mk("反斜杠\\规则", "普通词")
	mk("普通规则", "普通词")

	// A literal "%" search must match only the row containing a literal %.
	page, err := svc.List(ctx, 1, 10, ListFilter{WD: strptr("%")})
	if err != nil {
		t.Fatalf("List wd=%% err = %v", err)
	}
	if page.Total != 1 || page.Items[0].Name != "百分号%规则" {
		t.Fatalf("List wd=%% = %v (total=%d), want only 百分号%%规则", names(page.Items), page.Total)
	}

	// A literal "_" search must match only the row containing a literal _.
	page, err = svc.List(ctx, 1, 10, ListFilter{WD: strptr("_")})
	if err != nil {
		t.Fatalf("List wd=_ err = %v", err)
	}
	if page.Total != 1 || page.Items[0].Name != "下划线_规则" {
		t.Fatalf("List wd=_ = %v (total=%d), want only 下划线_规则", names(page.Items), page.Total)
	}

	// A literal "!" search must match only the row containing a literal !.
	page, err = svc.List(ctx, 1, 10, ListFilter{WD: strptr("!")})
	if err != nil {
		t.Fatalf("List wd=! err = %v", err)
	}
	if page.Total != 1 || page.Items[0].Name != "感叹号!规则" {
		t.Fatalf("List wd=! = %v (total=%d), want only 感叹号!规则", names(page.Items), page.Total)
	}

	// A literal "\" search must match only the row containing a literal \.
	page, err = svc.List(ctx, 1, 10, ListFilter{WD: strptr("\\")})
	if err != nil {
		t.Fatalf("List wd=\\ err = %v", err)
	}
	if page.Total != 1 || page.Items[0].Name != "反斜杠\\规则" {
		t.Fatalf("List wd=\\ = %v (total=%d), want only 反斜杠\\规则", names(page.Items), page.Total)
	}

	// A plain term still matches substrings (the fuzzy behavior is preserved).
	page, err = svc.List(ctx, 1, 10, ListFilter{WD: strptr("普通")})
	if err != nil {
		t.Fatalf("List wd=普通 err = %v", err)
	}
	if page.Total != 5 {
		t.Fatalf("List wd=普通 total = %d, want 5", page.Total)
	}
}

func names(rows []Rule) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Name
	}
	return out
}

func testEnabledRules(t *testing.T) {
	ctx := context.Background()
	_, svc, _, _, _ := newFixture(t)

	mk := func(name string, status, sort int) uint32 {
		r, err := svc.Create(ctx, Input{
			Name: strptr(name), Type: strptr("title_keyword"), Pattern: strptr("kw"),
			Action: intptr(2), Status: intptr(status), Sort: intptr(sort),
		})
		if err != nil {
			t.Fatalf("Create %s: %v", name, err)
		}
		return r.ID
	}
	mk("disabled", 0, 1)         // status=0 → excluded
	mk("first", 1, 2)            // sort 2 → first
	idLast := mk("second", 1, 2) // same sort, higher id → second

	rules, err := svc.EnabledRules(ctx)
	if err != nil {
		t.Fatalf("EnabledRules err = %v", err)
	}
	if len(rules) != 2 {
		t.Fatalf("EnabledRules len = %d, want 2 (status=1 only)", len(rules))
	}
	if rules[0].Name != "first" || rules[1].Name != "second" || rules[1].ID != int(idLast) {
		t.Fatalf("EnabledRules order = %v, want first then second (sort asc, id asc)", rules)
	}
	// The assembly feeds publish.ApplyAudit: the converted slice carries the
	// same fields and ordering, and ApplyAudit matches the first rule.
	pubRules := ToPublish(rules)
	if len(pubRules) != 2 || pubRules[0].Type != publish.RuleTitleKeyword {
		t.Fatalf("ToPublish = %+v, want 2 rules with type title_keyword", pubRules)
	}
	res := publish.ApplyAudit(publish.StatusPending, "", true, pubRules, "含kw的标题", "", "", "")
	if res.Status != publish.StatusRejected || res.RuleID != rules[0].ID {
		t.Fatalf("ApplyAudit = status=%v ruleID=%d, want rejected by rule %d", res.Status, res.RuleID, rules[0].ID)
	}
}

func testRecordIsBufferedAndFlushWrites(t *testing.T) {
	ctx := context.Background()
	db, svc, hits, fl, _ := newFixture(t)

	rule, err := svc.Create(ctx, Input{
		Name: strptr("含|竖线|的规则"), Type: strptr("title_keyword"), Pattern: strptr("kw"),
		Action: intptr(2), Status: intptr(1), Sort: intptr(0),
	})
	if err != nil {
		t.Fatalf("Create err = %v", err)
	}

	in := HitInput{RuleID: rule.ID, RuleName: rule.Name, Action: 2, VodID: 42, VodName: "影片|名", Remark: "命中备注"}
	if err := hits.Record(ctx, in); err != nil {
		t.Fatalf("Record err = %v", err)
	}

	// Acceptance: the hit is buffered, not yet in the table — the save is not
	// blocked by a hit write.
	if got := countHits(t, db); got != 0 {
		t.Fatalf("after Record, hits table = %d rows, want 0 (still buffered)", got)
	}

	res, err := fl.Flush(ctx, hits.buf)
	if err != nil {
		t.Fatalf("Flush err = %v", err)
	}
	if res.Members != 1 || res.Rows != 1 {
		t.Fatalf("Flush result = %+v, want Members=1 Rows=1", res)
	}
	if got := countHits(t, db); got != 1 {
		t.Fatalf("after Flush, hits table = %d rows, want 1", got)
	}

	// The flushed row is visible through the per-rule and cross-rule reads.
	var row Hit
	if err := db.First(&row).Error; err != nil {
		t.Fatalf("load hit: %v", err)
	}
	if row.RuleID != rule.ID || row.RuleName != "含|竖线|的规则" || row.VodName != "影片|名" || row.Action != 2 {
		t.Fatalf("hit row = %+v, want the recorded snapshots", row)
	}
	if row.CreatedAt == nil || !row.CreatedAt.Equal(fixedNow) {
		t.Fatalf("hit created_at = %v, want flush time %v", row.CreatedAt, fixedNow)
	}

	// Second flush over the same (drained) buffer is a no-op.
	res2, err := fl.Flush(ctx, hits.buf)
	if err != nil {
		t.Fatalf("second Flush err = %v", err)
	}
	if res2.Members != 0 || res2.Rows != 0 {
		t.Fatalf("second Flush result = %+v, want zero (idempotent)", res2)
	}
	if got := countHits(t, db); got != 1 {
		t.Fatalf("after second Flush, hits table = %d rows, want 1 (no double insert)", got)
	}

	// Same member recorded twice expands to two rows (one per count).
	if err := hits.Record(ctx, in); err != nil {
		t.Fatal(err)
	}
	if err := hits.Record(ctx, in); err != nil {
		t.Fatal(err)
	}
	if _, err := fl.Flush(ctx, hits.buf); err != nil {
		t.Fatalf("Flush(2x) err = %v", err)
	}
	if got := countHits(t, db); got != 3 {
		t.Fatalf("after 2x flush, hits table = %d rows, want 3", got)
	}
}

func testHitsForRule(t *testing.T) {
	ctx := context.Background()
	_, svc, hits, fl, _ := newFixture(t)

	r1, _ := svc.Create(ctx, Input{Name: strptr("规则A"), Type: strptr("title_keyword"), Pattern: strptr("a"), Action: intptr(2)})
	r2, _ := svc.Create(ctx, Input{Name: strptr("规则B"), Type: strptr("pic_empty"), Action: intptr(1)})

	for i := 0; i < 3; i++ {
		if err := hits.Record(ctx, HitInput{RuleID: r1.ID, RuleName: "规则A", Action: 2, VodID: uint32(i), VodName: "片", Remark: "r"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := hits.Record(ctx, HitInput{RuleID: r2.ID, RuleName: "规则B", Action: 1, VodID: 7, VodName: "片", Remark: "r"}); err != nil {
		t.Fatal(err)
	}
	if _, err := fl.Flush(ctx, hits.buf); err != nil {
		t.Fatalf("Flush err = %v", err)
	}

	rh, err := hits.HitsForRule(ctx, r1.ID, nil)
	if err != nil {
		t.Fatalf("HitsForRule err = %v", err)
	}
	if rh.Hits != 3 || len(rh.Samples) != 3 {
		t.Fatalf("HitsForRule = hits=%d samples=%d, want 3/3", rh.Hits, len(rh.Samples))
	}
	// Samples are id DESC → the last-recorded vod_id (2) first.
	if rh.Samples[0].VodID != 2 {
		t.Fatalf("samples[0].vod_id = %d, want 2 (id desc)", rh.Samples[0].VodID)
	}

	// limit caps the samples.
	rh, err = hits.HitsForRule(ctx, r1.ID, intptr(1))
	if err != nil {
		t.Fatalf("HitsForRule limit err = %v", err)
	}
	if rh.Hits != 3 || len(rh.Samples) != 1 {
		t.Fatalf("HitsForRule limit = hits=%d samples=%d, want 3/1", rh.Hits, len(rh.Samples))
	}

	// limit is validated 1..100 (v11 VodAuditRuleHitsValidate): out-of-range
	// values are a 422, not a silent unbounded query.
	for _, bad := range []int{0, -1, 101} {
		if _, err := hits.HitsForRule(ctx, r1.ID, intptr(bad)); err == nil {
			t.Fatalf("HitsForRule(limit=%d) accepted, want 422", bad)
		} else if Code(err) != CodeValidationFailed {
			t.Fatalf("HitsForRule(limit=%d) code = %q, want %q", bad, Code(err), CodeValidationFailed)
		}
	}

	// Missing rule → 404.
	_, err = hits.HitsForRule(ctx, 999999, nil)
	wantNotFound(t, err)
}

func testListHits(t *testing.T) {
	ctx := context.Background()
	_, svc, hits, fl, _ := newFixture(t)

	r1, _ := svc.Create(ctx, Input{Name: strptr("规则A"), Type: strptr("title_keyword"), Pattern: strptr("a"), Action: intptr(2)})
	r2, _ := svc.Create(ctx, Input{Name: strptr("规则B"), Type: strptr("pic_empty"), Action: intptr(1)})

	for i := 0; i < 3; i++ {
		if err := hits.Record(ctx, HitInput{RuleID: r1.ID, RuleName: "规则A", Action: 2, VodID: uint32(i), VodName: "片", Remark: "r"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := hits.Record(ctx, HitInput{RuleID: r2.ID, RuleName: "规则B", Action: 1, VodID: 7, VodName: "片", Remark: "r"}); err != nil {
		t.Fatal(err)
	}
	if _, err := fl.Flush(ctx, hits.buf); err != nil {
		t.Fatalf("Flush err = %v", err)
	}

	// Cross-rule list.
	page, err := hits.ListHits(ctx, 1, 10, nil)
	if err != nil {
		t.Fatalf("ListHits err = %v", err)
	}
	if page.Total != 4 || len(page.Items) != 4 {
		t.Fatalf("ListHits = total=%d items=%d, want 4/4", page.Total, len(page.Items))
	}

	// Filter by rule_id → only r2's single hit.
	page, err = hits.ListHits(ctx, 1, 10, &r2.ID)
	if err != nil {
		t.Fatalf("ListHits rule_id err = %v", err)
	}
	if page.Total != 1 || page.Items[0].RuleID != r2.ID || page.Items[0].Action != 1 {
		t.Fatalf("ListHits rule_id = total=%d items=%+v, want only ruleB", page.Total, page.Items)
	}

	// Pagination.
	page, err = hits.ListHits(ctx, 1, 2, nil)
	if err != nil {
		t.Fatalf("ListHits page err = %v", err)
	}
	if page.Total != 4 || len(page.Items) != 2 {
		t.Fatalf("ListHits page1 = total=%d items=%d, want 4/2", page.Total, len(page.Items))
	}
}

// failBuffer is a Buffer whose every method returns errBoom — the fault
// injection for the Record path: a buffer failure must surface (never be
// swallowed), so the caller decides the degradation policy.
type failBuffer struct{ err error }

func (f *failBuffer) Incr(context.Context, string, string, string, uint32) error { return f.err }
func (f *failBuffer) Peek(context.Context, string, string, string) (uint32, error) {
	return 0, f.err
}
func (f *failBuffer) Drain(context.Context, string) (Pending, error) { return nil, f.err }

// TestRecordSurfacesBufferError proves Record does not swallow a buffer failure.
func TestRecordSurfacesBufferError(t *testing.T) {
	db, _, _, _, _ := newFixture(t)
	_ = db
	errBoom := &codeError{Code: CodeNotFound}
	hits := NewHitService(db, &failBuffer{err: errBoom})
	if err := hits.Record(context.Background(), HitInput{RuleID: 1}); err == nil {
		t.Fatal("Record with a failing buffer returned nil, want the buffer error")
	}
}

// TestFlushDropsMalformedMember is the fault injection for the flush path: a
// malformed member (wrong segment count or non-numeric ids) must be dropped
// defensively without breaking the rest of the chunk, exactly like v11's
// `count($parts) !== 6 → continue`.
func TestFlushDropsMalformedMember(t *testing.T) {
	ctx := context.Background()
	db, _, _, fl, buf := newFixture(t)

	// A valid member (Record-produced) plus two malformed members injected
	// straight into the buffer, bypassing Record.
	if err := buf.Incr(ctx, NameHit, encodeMember(HitInput{RuleID: 1, RuleName: "ok", Action: 2, VodID: 9, VodName: "v", Remark: "r"}), FieldHit, 1); err != nil {
		t.Fatal(err)
	}
	if err := buf.Incr(ctx, NameHit, "1|2|3|only|four", FieldHit, 1); err != nil {
		t.Fatal(err)
	}
	if err := buf.Incr(ctx, NameHit, "a|2|3|eA==|eA==|eA==", FieldHit, 1); err != nil {
		t.Fatal(err)
	}

	res, err := fl.Flush(ctx, buf)
	if err != nil {
		t.Fatalf("Flush with malformed members err = %v, want nil (defensive drop)", err)
	}
	if res.Rows != 1 {
		t.Fatalf("Flush rows = %d, want 1 (only the valid member)", res.Rows)
	}
	var row Hit
	if err := db.First(&row).Error; err != nil {
		t.Fatalf("load hit: %v", err)
	}
	if row.RuleName != "ok" {
		t.Fatalf("hit rule_name = %q, want ok", row.RuleName)
	}
}

// TestMemberRoundTrip verifies the member encoding is reversible and that
// free-text fields containing `|` survive (base64) and are truncated to their
// column widths.
func TestMemberRoundTrip(t *testing.T) {
	in := HitInput{RuleID: 1, RuleName: "a|b|c", Action: 2, VodID: 7, VodName: "x|y", Remark: "r|s"}
	member := encodeMember(in)
	if member != "1|7|2|YXxifGM=|eHx5|cnxz" {
		t.Fatalf("encodeMember = %q", member)
	}
	hit, ok := decodeMember(member)
	if !ok {
		t.Fatal("decodeMember ok = false, want true")
	}
	if hit.RuleID != 1 || hit.VodID != 7 || hit.Action != 2 || hit.RuleName != "a|b|c" || hit.VodName != "x|y" || hit.Remark != "r|s" {
		t.Fatalf("round trip = %+v", hit)
	}

	// Truncation to column widths (100 / 255 runes).
	longName := strings.Repeat("名", 120)
	hit, ok = decodeMember(encodeMember(HitInput{RuleID: 1, RuleName: longName, VodID: 2, VodName: "v", Remark: "r"}))
	if !ok || len([]rune(hit.RuleName)) != nameMaxRunes {
		t.Fatalf("truncated rule_name runes = %d, want %d", len([]rune(hit.RuleName)), nameMaxRunes)
	}

	// Malformed members are rejected.
	if _, ok := decodeMember("1|2|3|only|four"); ok {
		t.Fatal("malformed member (5 segments) decoded ok, want false")
	}
	if _, ok := decodeMember("a|2|3|eA==|eA==|eA=="); ok {
		t.Fatal("non-numeric ids decoded ok, want false")
	}
	// Invalid base64 in a free-text field falls back to '' (v11 strict decode
	// returns false → record-side casts to ''), it does not drop the member.
	hit, ok = decodeMember("1|2|3|!!!|eA==|eA==")
	if !ok || hit.RuleName != "" {
		t.Fatalf("invalid base64 rule_name = ok=%v ruleName=%q, want ok=true and empty fallback", ok, hit.RuleName)
	}
}
