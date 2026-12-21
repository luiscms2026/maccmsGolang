package taxonomy

import (
	"context"
	"errors"
	"testing"
)

// testTable is a synthetic pinyin syllable table used to exercise the empty-en
// fallback deterministically. Values are synthetic only.
func testTable() map[rune]string {
	return map[rune]string{
		'动': "dong",
		'作': "zuo",
		'片': "pian",
		'篮': "lan",
		'球': "qiu",
	}
}

// newSvc builds a Service over a MemoryStore wired with the synthetic pinyin
// table.
func newSvc(seed ...Type) (*Service, *MemoryStore) {
	store := NewMemoryStore(seed...)
	return New(store, func(name string, maxLen int) string {
		return Pinyin(name, testTable(), maxLen)
	}), store
}

func ctx() context.Context { return context.Background() }

func TestPinyinKeepsAsciiDropsUnknownNonAscii(t *testing.T) {
	// v10 drops non-ASCII runes absent from the table, so "Café" -> "Caf".
	if got := Pinyin("Café", nil, 0); got != "Caf" {
		t.Fatalf("Pinyin(Café) = %q, want %q", got, "Caf")
	}
}

func TestPinyinRemovesSpaces(t *testing.T) {
	if got := Pinyin("a b", nil, 0); got != "ab" {
		t.Fatalf("Pinyin(a b) = %q, want %q", got, "ab")
	}
}

func TestPinyinDropsAsciiSymbols(t *testing.T) {
	if got := Pinyin("a+b/c", nil, 0); got != "abc" {
		t.Fatalf("Pinyin(a+b/c) = %q, want %q", got, "abc")
	}
}

// TestPinyinTableTransliteratesChinese locks P1-3: the embedded pinyin.dat
// table maps common Chinese names to their pinyin (张三 -> zhangsan).
func TestPinyinTableTransliteratesChinese(t *testing.T) {
	if got := Pinyin("张三", PinyinTable(), 60); got != "zhangsan" {
		t.Fatalf("Pinyin(张三) = %q, want zhangsan", got)
	}
}

func TestPinyinTableLookup(t *testing.T) {
	if got := Pinyin("动作片", testTable(), EnMaxLength); got != "dongzuopian" {
		t.Fatalf("Pinyin(动作片) = %q, want %q", got, "dongzuopian")
	}
}

func TestPinyinPreservesAsciiCase(t *testing.T) {
	if got := Pinyin("NBA篮球", testTable(), EnMaxLength); got != "NBAlanqiu" {
		t.Fatalf("Pinyin(NBA篮球) = %q, want %q", got, "NBAlanqiu")
	}
}

func TestPinyinTruncatesByRune(t *testing.T) {
	if got := Pinyin("动作片", testTable(), 5); got != "dongz" {
		t.Fatalf("Pinyin(动作片, maxLen=5) = %q, want %q", got, "dongz")
	}
}

func TestPinyinUsesPHPTrimCharset(t *testing.T) {
	// U+3000 is not in PHP trim()'s default charlist, so it reaches the table.
	table := map[rune]string{'\u3000': "sp", '动': "dong"}
	if got := Pinyin("\u3000动\u3000", table, 0); got != "spdongsp" {
		t.Fatalf("Pinyin(\u3000动\u3000) = %q, want %q", got, "spdongsp")
	}
}

func TestPinyinEmptyForSymbols(t *testing.T) {
	if got := Pinyin("!!!", nil, 0); got != "" {
		t.Fatalf("Pinyin(!!!) = %q, want empty", got)
	}
}

func TestCreateLowercasesManualEn(t *testing.T) {
	svc, _ := newSvc()
	got, err := svc.Create(ctx(), TypeCreateInput{Name: "Drama", En: "Drama", Mid: 1})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got.En != "drama" {
		t.Fatalf("manual en must be lower-cased, got %q", got.En)
	}
}

func TestCreateTrimsManualEn(t *testing.T) {
	svc, _ := newSvc()
	got, err := svc.Create(ctx(), TypeCreateInput{Name: "Drama", En: "  Drama  ", Mid: 1})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got.En != "drama" {
		t.Fatalf("manual en must be trimmed and lower-cased, got %q", got.En)
	}
}

func TestCreateManualEnUsesPHPTrimCharset(t *testing.T) {
	svc, _ := newSvc()
	got, err := svc.Create(ctx(), TypeCreateInput{Name: "Drama", En: " \u00a0Drama\u3000 ", Mid: 1})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	want := "\u00a0drama\u3000"
	if got.En != want {
		t.Fatalf("manual en trim must follow PHP trim charset: got %q, want %q", got.En, want)
	}
}

func TestCreateEmptyEnFallsBackToPinyin(t *testing.T) {
	svc, _ := newSvc()
	got, err := svc.Create(ctx(), TypeCreateInput{Name: "动作片", Mid: 1})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got.En != "dongzuopian" {
		t.Fatalf("empty en must fall back to pinyin, got %q", got.En)
	}
}

func TestCreateEmptyEnPureSymbolsFails(t *testing.T) {
	svc, _ := newSvc()
	_, err := svc.Create(ctx(), TypeCreateInput{Name: "!!!", Mid: 1})
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("expected ErrValidationFailed, got %v", err)
	}
	if Code(err) != CodeValidationFailed {
		t.Fatalf("expected code %q, got %q", CodeValidationFailed, Code(err))
	}
}

func TestCreateEnAsGeneratedPreservesCase(t *testing.T) {
	svc, _ := newSvc()
	got, err := svc.Create(ctx(), TypeCreateInput{Name: "NBA", En: "NBAlanqiu", Mid: 1, EnAsGenerated: true})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got.En != "NBAlanqiu" {
		t.Fatalf("generated en must preserve v10 casing, got %q", got.En)
	}
}

func TestCreateDuplicateEnFails(t *testing.T) {
	svc, _ := newSvc(Type{ID: 1, Name: "Drama", En: "drama", Mid: 1})
	_, err := svc.Create(ctx(), TypeCreateInput{Name: "Drama2", En: "drama", Mid: 1})
	if !errors.Is(err, ErrEnDuplicate) {
		t.Fatalf("expected ErrEnDuplicate, got %v", err)
	}
	if Code(err) != CodeTypeEnDuplicate {
		t.Fatalf("expected code %q, got %q", CodeTypeEnDuplicate, Code(err))
	}
}

func TestCreateDuplicateEnCaseInsensitive(t *testing.T) {
	// The seed stores the lower-case alias; the generated alias preserves v10
	// casing ("NBAlanqiu"). The store's case-insensitive lookup must still flag
	// the collision, mirroring the column collation.
	svc, _ := newSvc(Type{ID: 1, Name: "nba", En: "nbalanqiu", Mid: 1})
	_, err := svc.Create(ctx(), TypeCreateInput{Name: "NBA篮球", Mid: 1})
	if !errors.Is(err, ErrEnDuplicate) {
		t.Fatalf("expected ErrEnDuplicate for case-insensitive collision, got %v", err)
	}
}

func TestCreateTopLevel(t *testing.T) {
	svc, _ := newSvc()
	got, err := svc.Create(ctx(), TypeCreateInput{Name: "动作片", En: "dongzuopian", Mid: 1, Pid: 0})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got.Pid != 0 {
		t.Fatalf("top-level pid must stay 0, got %d", got.Pid)
	}
}

func TestCreateUnderValidParent(t *testing.T) {
	svc, _ := newSvc(Type{ID: 1, Name: "电影", En: "dianying", Mid: 1, Pid: 0})
	got, err := svc.Create(ctx(), TypeCreateInput{Name: "动作片", En: "dongzuopian", Mid: 1, Pid: 1})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got.Pid != 1 {
		t.Fatalf("expected pid 1, got %d", got.Pid)
	}
}

func TestCreateParentNotFound(t *testing.T) {
	svc, _ := newSvc()
	_, err := svc.Create(ctx(), TypeCreateInput{Name: "x", En: "x", Mid: 1, Pid: 99})
	if !errors.Is(err, ErrParentInvalid) {
		t.Fatalf("expected ErrParentInvalid, got %v", err)
	}
	if Code(err) != CodeTypeParentInvalid {
		t.Fatalf("expected code %q, got %q", CodeTypeParentInvalid, Code(err))
	}
}

func TestCreateParentIsChildRejectsThreeLevelNesting(t *testing.T) {
	// Parent 2 is itself a child (pid=3), so nesting under it would create a
	// third level.
	svc, _ := newSvc(
		Type{ID: 2, Name: "child", En: "child", Mid: 1, Pid: 3},
		Type{ID: 3, Name: "grandchild", En: "grandchild", Mid: 1, Pid: 0},
	)
	_, err := svc.Create(ctx(), TypeCreateInput{Name: "x", En: "x", Mid: 1, Pid: 2})
	if !errors.Is(err, ErrParentInvalid) {
		t.Fatalf("expected ErrParentInvalid for three-level nesting, got %v", err)
	}
}

func TestCreateParentMidMismatch(t *testing.T) {
	svc, _ := newSvc(Type{ID: 1, Name: "电影", En: "dianying", Mid: 1, Pid: 0})
	_, err := svc.Create(ctx(), TypeCreateInput{Name: "x", En: "x", Mid: 2, Pid: 1})
	if !errors.Is(err, ErrParentInvalid) {
		t.Fatalf("expected ErrParentInvalid for mid mismatch, got %v", err)
	}
}

func TestCreateParentCheckedBeforeEn(t *testing.T) {
	// A request that is both parent-invalid and a duplicate must fail on the
	// parent check first, matching TypeService::create ordering.
	svc, _ := newSvc(Type{ID: 1, Name: "电影", En: "drama", Mid: 1, Pid: 0})
	_, err := svc.Create(ctx(), TypeCreateInput{Name: "x", En: "drama", Mid: 1, Pid: 99})
	if !errors.Is(err, ErrParentInvalid) {
		t.Fatalf("expected ErrParentInvalid to take precedence, got %v", err)
	}
}

func TestValidateParentSelfReference(t *testing.T) {
	svc, _ := newSvc(Type{ID: 5, Name: "x", En: "x", Mid: 1, Pid: 0})
	self := int32(5)
	err := svc.ValidateParent(ctx(), 5, 1, &self)
	if !errors.Is(err, ErrParentInvalid) {
		t.Fatalf("expected ErrParentInvalid for self-reference, got %v", err)
	}
}

func TestValidateParentMovingTypeWithChildren(t *testing.T) {
	// Type 5 has child 6; moving 5 under parent 7 is rejected even though 7 is
	// a valid top-level parent.
	svc, _ := newSvc(
		Type{ID: 5, Name: "电影", En: "dianying", Mid: 1, Pid: 0},
		Type{ID: 6, Name: "动作", En: "dongzuo", Mid: 1, Pid: 5},
		Type{ID: 7, Name: "top", En: "top", Mid: 1, Pid: 0},
	)
	self := int32(5)
	err := svc.ValidateParent(ctx(), 7, 1, &self)
	if !errors.Is(err, ErrParentInvalid) {
		t.Fatalf("expected ErrParentInvalid when moving a type with children, got %v", err)
	}
}

func TestValidateParentAllowsUpdateWithoutChildren(t *testing.T) {
	// A leaf type (no children) may be moved under a valid top-level parent.
	svc, _ := newSvc(
		Type{ID: 5, Name: "电影", En: "dianying", Mid: 1, Pid: 0},
		Type{ID: 7, Name: "top", En: "top", Mid: 1, Pid: 0},
	)
	self := int32(5)
	if err := svc.ValidateParent(ctx(), 7, 1, &self); err != nil {
		t.Fatalf("ValidateParent(leaf move) = %v, want nil", err)
	}
}

func TestUpdateMovesLeafUnderValidParent(t *testing.T) {
	svc, store := newSvc(
		Type{ID: 5, Name: "电影", En: "dianying", Mid: 1, Pid: 0},
		Type{ID: 7, Name: "top", En: "top", Mid: 1, Pid: 0},
	)
	got, err := svc.Update(ctx(), 5, TypeUpdateInput{Name: "电影", En: "dianying", Mid: 1, Pid: 7})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got.Pid != 7 {
		t.Fatalf("expected pid 7 after move, got %d", got.Pid)
	}
	persisted, _ := store.Find(ctx(), 5)
	if persisted.Pid != 7 {
		t.Fatalf("persisted pid must be 7, got %d", persisted.Pid)
	}
}

func TestUpdateNotFound(t *testing.T) {
	svc, _ := newSvc()
	_, err := svc.Update(ctx(), 99, TypeUpdateInput{Name: "x", En: "x", Mid: 1})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if Code(err) != CodeNotFound {
		t.Fatalf("expected code %q, got %q", CodeNotFound, Code(err))
	}
}

func TestUpdateSelfReferenceFails(t *testing.T) {
	svc, _ := newSvc(Type{ID: 5, Name: "x", En: "x", Mid: 1, Pid: 0})
	_, err := svc.Update(ctx(), 5, TypeUpdateInput{Name: "x", En: "x", Mid: 1, Pid: 5})
	if !errors.Is(err, ErrParentInvalid) {
		t.Fatalf("expected ErrParentInvalid for self-reference, got %v", err)
	}
	if Code(err) != CodeTypeParentInvalid {
		t.Fatalf("expected code %q, got %q", CodeTypeParentInvalid, Code(err))
	}
}

func TestUpdateChangingMidWithChildrenFails(t *testing.T) {
	// v11 P2.11: changing a parent's own mid while it still has children is
	// rejected (pid stays 0, so ValidateParent would short-circuit and miss it).
	svc, _ := newSvc(
		Type{ID: 5, Name: "电影", En: "dianying", Mid: 1, Pid: 0},
		Type{ID: 6, Name: "动作", En: "dongzuo", Mid: 1, Pid: 5},
	)
	_, err := svc.Update(ctx(), 5, TypeUpdateInput{Name: "电影", En: "dianying", Mid: 2, Pid: 0})
	if !errors.Is(err, ErrParentInvalid) {
		t.Fatalf("expected ErrParentInvalid when changing mid with children, got %v", err)
	}
}

func TestUpdateChangingMidWithoutChildrenSucceeds(t *testing.T) {
	svc, _ := newSvc(Type{ID: 5, Name: "电影", En: "dianying", Mid: 1, Pid: 0})
	got, err := svc.Update(ctx(), 5, TypeUpdateInput{Name: "电影", En: "dianying", Mid: 2, Pid: 0})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got.Mid != 2 {
		t.Fatalf("expected mid 2, got %d", got.Mid)
	}
}

func TestUpdateTopLevelWithChildrenKeepsPid(t *testing.T) {
	// A top-level parent with children updating unrelated fields (pid stays 0)
	// must not hit the "has children but changes pid" rule, which only applies
	// when pid != 0 (ValidateParent short-circuits on pid == 0).
	svc, _ := newSvc(
		Type{ID: 5, Name: "电影", En: "dianying", Mid: 1, Pid: 0},
		Type{ID: 6, Name: "动作", En: "dongzuo", Mid: 1, Pid: 5},
	)
	got, err := svc.Update(ctx(), 5, TypeUpdateInput{Name: "电影新", En: "dianying", Mid: 1, Pid: 0})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got.Name != "电影新" || got.Pid != 0 {
		t.Fatalf("unexpected result: %+v", got)
	}
}

func TestUpdateLowercasesManualEn(t *testing.T) {
	svc, _ := newSvc(Type{ID: 5, Name: "Drama", En: "drama", Mid: 1, Pid: 0})
	got, err := svc.Update(ctx(), 5, TypeUpdateInput{Name: "Drama", En: "Drama", Mid: 1, Pid: 0})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got.En != "drama" {
		t.Fatalf("expected lower-cased en, got %q", got.En)
	}
}

func TestUpdateEmptyEnFallsBackToPinyin(t *testing.T) {
	svc, _ := newSvc(Type{ID: 5, Name: "电影", En: "dianying", Mid: 1, Pid: 0})
	got, err := svc.Update(ctx(), 5, TypeUpdateInput{Name: "动作片", Mid: 1, Pid: 0})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got.En != "dongzuopian" {
		t.Fatalf("empty en must fall back to pinyin, got %q", got.En)
	}
}

func TestUpdateKeepsOwnEnSucceeds(t *testing.T) {
	// The en uniqueness check must exclude the row being updated (self-exclusion).
	svc, _ := newSvc(Type{ID: 5, Name: "电影", En: "dianying", Mid: 1, Pid: 0})
	got, err := svc.Update(ctx(), 5, TypeUpdateInput{Name: "电影2", En: "dianying", Mid: 1, Pid: 0})
	if err != nil {
		t.Fatalf("Update must not flag own en as duplicate: %v", err)
	}
	if got.En != "dianying" {
		t.Fatalf("expected en preserved, got %q", got.En)
	}
}

func TestUpdateDuplicateEnFails(t *testing.T) {
	svc, _ := newSvc(
		Type{ID: 5, Name: "电影", En: "dianying", Mid: 1, Pid: 0},
		Type{ID: 7, Name: "top", En: "top", Mid: 1, Pid: 0},
	)
	_, err := svc.Update(ctx(), 5, TypeUpdateInput{Name: "电影", En: "top", Mid: 1, Pid: 0})
	if !errors.Is(err, ErrEnDuplicate) {
		t.Fatalf("expected ErrEnDuplicate, got %v", err)
	}
	if Code(err) != CodeTypeEnDuplicate {
		t.Fatalf("expected code %q, got %q", CodeTypeEnDuplicate, Code(err))
	}
}

func TestUpdateParentCheckedBeforeEn(t *testing.T) {
	// pid=99 is missing (parent invalid) and en="drama" is a duplicate of the
	// other row; the parent check must fire first, matching v11 update ordering.
	svc, _ := newSvc(
		Type{ID: 5, Name: "电影", En: "dianying", Mid: 1, Pid: 0},
		Type{ID: 7, Name: "top", En: "drama", Mid: 1, Pid: 0},
	)
	_, err := svc.Update(ctx(), 5, TypeUpdateInput{Name: "x", En: "drama", Mid: 1, Pid: 99})
	if !errors.Is(err, ErrParentInvalid) {
		t.Fatalf("expected ErrParentInvalid to take precedence, got %v", err)
	}
}

func TestUpdateParentChangeSyncsVodParentForMid1(t *testing.T) {
	svc, store := newSvc(
		Type{ID: 5, Name: "电影", En: "dianying", Mid: 1, Pid: 0},
		Type{ID: 7, Name: "top", En: "top", Mid: 1, Pid: 0},
	)
	got, err := svc.Update(ctx(), 5, TypeUpdateInput{Name: "电影", En: "dianying", Mid: 1, Pid: 7})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got.Pid != 7 {
		t.Fatalf("expected pid 7, got %d", got.Pid)
	}
	pid, ok := store.VodParent(5)
	if !ok || pid != 7 {
		t.Fatalf("vod parent sync = (%d, %v), want (7, true)", pid, ok)
	}
}

func TestUpdateParentChangeToTopSyncsVodParentToZero(t *testing.T) {
	svc, store := newSvc(
		Type{ID: 5, Name: "电影", En: "dianying", Mid: 1, Pid: 7},
		Type{ID: 7, Name: "top", En: "top", Mid: 1, Pid: 0},
	)
	got, err := svc.Update(ctx(), 5, TypeUpdateInput{Name: "电影", En: "dianying", Mid: 1, Pid: 0})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got.Pid != 0 {
		t.Fatalf("expected pid 0, got %d", got.Pid)
	}
	pid, ok := store.VodParent(5)
	if !ok || pid != 0 {
		t.Fatalf("vod parent sync = (%d, %v), want (0, true)", pid, ok)
	}
}

func TestUpdateSkipsVodParentSyncWhenNotVodOrPidUnchanged(t *testing.T) {
	t.Run("mid=2 parent change", func(t *testing.T) {
		svc, store := newSvc(
			Type{ID: 5, Name: "文章分类", En: "artcat", Mid: 2, Pid: 0},
			Type{ID: 7, Name: "top", En: "top", Mid: 2, Pid: 0},
		)
		if _, err := svc.Update(ctx(), 5, TypeUpdateInput{Name: "文章分类", En: "artcat", Mid: 2, Pid: 7}); err != nil {
			t.Fatalf("Update: %v", err)
		}
		if pid, ok := store.VodParent(5); ok {
			t.Fatalf("non-vod update must not sync vod parent, got (%d, true)", pid)
		}
	})

	t.Run("mid=1 pid unchanged", func(t *testing.T) {
		svc, store := newSvc(Type{ID: 5, Name: "电影", En: "dianying", Mid: 1, Pid: 0})
		if _, err := svc.Update(ctx(), 5, TypeUpdateInput{Name: "电影2", En: "dianying", Mid: 1, Pid: 0}); err != nil {
			t.Fatalf("Update: %v", err)
		}
		if pid, ok := store.VodParent(5); ok {
			t.Fatalf("unchanged pid must not sync vod parent, got (%d, true)", pid)
		}
	})

	t.Run("mid change 1 to 2", func(t *testing.T) {
		svc, store := newSvc(Type{ID: 5, Name: "电影", En: "dianying", Mid: 1, Pid: 0})
		if _, err := svc.Update(ctx(), 5, TypeUpdateInput{Name: "电影", En: "dianying", Mid: 2, Pid: 0}); err != nil {
			t.Fatalf("Update: %v", err)
		}
		if pid, ok := store.VodParent(5); ok {
			t.Fatalf("mid change must not sync vod parent, got (%d, true)", pid)
		}
	})
}
