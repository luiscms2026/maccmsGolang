package collectcfg

import (
	"context"
	"errors"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/dedupe"
)

// --- pointer helpers for test payloads ---

func intp(v int) *int            { return &v }
func strp(v string) *string      { return &v }
func strs(v ...string) *[]string { return &v }
func ints(v ...int) *[]int       { return &v }

// validVodWrite returns a minimal valid payload for a vod (mid=1) source.
func validVodWrite() Write {
	return Write{
		Name: strp("测试源"),
		URL:  strp("http://api.example.com/api.php/provide/vod/?ac=list"),
		Type: intp(TypeJSON),
		Mid:  intp(int(dedupe.MidVod)),
	}
}

func newService() (*Service, *MemoryStore) {
	store := NewMemoryStore()
	return New(store, Options{}), store
}

// 验收：非法 mid 各自 422（validation_failed）。
func TestCreateInvalidMid(t *testing.T) {
	svc, _ := newService()
	ctx := context.Background()

	for _, mid := range []int{0, 3, 7, 10, 13, 100, -1} {
		w := validVodWrite()
		w.Mid = intp(mid)
		_, err := svc.Create(ctx, w)
		if err == nil {
			t.Fatalf("mid=%d: Create err = nil, want validation error", mid)
		}
		if !errors.Is(err, ErrValidation) {
			t.Fatalf("mid=%d: err = %v, want ErrValidation", mid, err)
		}
		if Code(err) != CodeValidation {
			t.Fatalf("mid=%d: Code = %q, want %q", mid, Code(err), CodeValidation)
		}
	}
}

// 验收：非法 type 各自 422。
func TestCreateInvalidType(t *testing.T) {
	svc, _ := newService()
	ctx := context.Background()

	for _, typ := range []int{0, 3, 4, -1} {
		w := validVodWrite()
		w.Type = intp(typ)
		_, err := svc.Create(ctx, w)
		if err == nil {
			t.Fatalf("type=%d: Create err = nil, want validation error", typ)
		}
		if Code(err) != CodeValidation {
			t.Fatalf("type=%d: Code = %q, want %q", typ, Code(err), CodeValidation)
		}
	}
}

// 验收：非法 url 各自 422（非绝对 http(s)）。
func TestCreateInvalidURL(t *testing.T) {
	svc, _ := newService()
	ctx := context.Background()

	for _, u := range []string{
		"",
		"relative/path",
		"/vod/42.html",
		"//host/path",
		"ftp://api.example.com/x",
		"javascript:alert(1)",
		"data:text/html,hi",
		"example.com/api", // no scheme
	} {
		w := validVodWrite()
		w.URL = strp(u)
		_, err := svc.Create(ctx, w)
		if err == nil {
			t.Fatalf("url=%q: Create err = nil, want validation error", u)
		}
		if Code(err) != CodeValidation {
			t.Fatalf("url=%q: Code = %q, want %q", u, Code(err), CodeValidation)
		}
	}
}

// 验收：非法规则字母各自 422（按 mid 各一套）。
func TestCreateInvalidRuleLetters(t *testing.T) {
	svc, _ := newService()
	ctx := context.Background()

	// vod inrule only a-h; "z" and "x" are illegal.
	w := validVodWrite()
	w.InRule = strs("a", "z")
	if _, err := svc.Create(ctx, w); Code(err) != CodeValidation {
		t.Fatalf("vod inrule [a z]: Code = %q, want %q (err=%v)", Code(err), CodeValidation, err)
	}

	// vod uprule only a-w; "x" is illegal.
	w = validVodWrite()
	w.UpRule = strs("a", "x")
	if _, err := svc.Create(ctx, w); Code(err) != CodeValidation {
		t.Fatalf("vod uprule [a x]: Code = %q, want %q (err=%v)", Code(err), CodeValidation, err)
	}

	// manga (mid=12) uprule only "a"; "b" is illegal even though vod allows it.
	w = validVodWrite()
	w.Mid = intp(int(dedupe.MidManga))
	w.UpRule = strs("b")
	if _, err := svc.Create(ctx, w); Code(err) != CodeValidation {
		t.Fatalf("manga uprule [b]: Code = %q, want %q (err=%v)", Code(err), CodeValidation, err)
	}

	// role (mid=9) inrule only a-d; "g" (legal for vod) is illegal here.
	w = validVodWrite()
	w.Mid = intp(int(dedupe.MidRole))
	w.InRule = strs("a", "g")
	if _, err := svc.Create(ctx, w); Code(err) != CodeValidation {
		t.Fatalf("role inrule [a g]: Code = %q, want %q (err=%v)", Code(err), CodeValidation, err)
	}

	// duplicates are rejected.
	w = validVodWrite()
	w.InRule = strs("a", "a")
	if _, err := svc.Create(ctx, w); Code(err) != CodeValidation {
		t.Fatalf("duplicate inrule: Code = %q, want %q (err=%v)", Code(err), CodeValidation, err)
	}
}

// 验收：filter_from 白名单非法 422。
func TestCreateInvalidFilterFromFlags(t *testing.T) {
	svc, _ := newService()
	ctx := context.Background()

	for _, flag := range []string{"", "bad flag", "a/b", "超长flag_", "x!y"} {
		w := validVodWrite()
		w.FilterFrom = strs(flag)
		if _, err := svc.Create(ctx, w); Code(err) != CodeValidation {
			t.Fatalf("filter_from=%q: Code = %q, want %q (err=%v)", flag, Code(err), CodeValidation, err)
		}
	}

	// a valid flag is accepted and round-trips.
	w := validVodWrite()
	w.FilterFrom = strs("m3u8", "a_b-c")
	it, err := svc.Create(ctx, w)
	if err != nil {
		t.Fatalf("valid filter_from: Create err = %v, want nil", err)
	}
	if len(it.FilterFrom) != 2 || it.FilterFrom[0] != "m3u8" {
		t.Fatalf("FilterFrom = %v, want [m3u8 a_b-c]", it.FilterFrom)
	}
}

// 验收：appkey 输出掩码、占位串回写不覆盖原值。
func TestAppKeyMaskedAndPlaceholderNonOverwrite(t *testing.T) {
	svc, store := newService()
	ctx := context.Background()

	w := validVodWrite()
	w.AppKey = strp("secret-key-123")
	it, err := svc.Create(ctx, w)
	if err != nil {
		t.Fatalf("Create err = %v, want nil", err)
	}
	if it.AppKey != SecretMask {
		t.Fatalf("detail AppKey = %q, want mask %q", it.AppKey, SecretMask)
	}

	// The admin form writes the placeholder back: it must be treated as
	// "unchanged", never overwriting the stored secret with eight asterisks.
	mask := SecretMask
	if _, err := svc.Update(ctx, it.ID, Write{AppKey: &mask}); err != nil {
		t.Fatalf("Update with placeholder err = %v, want nil", err)
	}
	raw, err := store.Find(ctx, it.ID)
	if err != nil {
		t.Fatalf("Find err = %v, want nil", err)
	}
	if raw.AppKey != "secret-key-123" {
		t.Fatalf("stored appkey = %q, want original %q", raw.AppKey, "secret-key-123")
	}

	// Detail still masks after the placeholder write.
	it2, err := svc.Detail(ctx, it.ID)
	if err != nil {
		t.Fatalf("Detail err = %v, want nil", err)
	}
	if it2.AppKey != SecretMask {
		t.Fatalf("detail AppKey after placeholder write = %q, want %q", it2.AppKey, SecretMask)
	}

	// An empty appkey write (not the placeholder) still clears the secret.
	empty := ""
	if _, err := svc.Update(ctx, it.ID, Write{AppKey: &empty}); err != nil {
		t.Fatalf("Update with empty appkey err = %v, want nil", err)
	}
	raw, _ = store.Find(ctx, it.ID)
	if raw.AppKey != "" {
		t.Fatalf("stored appkey after empty write = %q, want empty", raw.AppKey)
	}
}

// 验收：扩展类型保存后 filter_* 全空（type 强制 1，filter/filter_from/
// filter_year/urlrole 清空）。
func TestExtendedMidClearsFilterFields(t *testing.T) {
	svc, store := newService()
	ctx := context.Background()

	for _, mid := range []int{int(dedupe.MidActor), int(dedupe.MidRole), int(dedupe.MidWebsite)} {
		w := validVodWrite()
		w.Mid = intp(mid)
		w.Type = intp(TypeJSON)
		// Submit non-empty filter_* values: they must be ignored and reset.
		w.Filter = intp(3)
		w.FilterFrom = strs("m3u8")
		w.FilterYear = ints(2020, 2021)
		w.URLRole = intp(1)

		it, err := svc.Create(ctx, w)
		if err != nil {
			t.Fatalf("mid=%d: Create err = %v, want nil", mid, err)
		}
		if it.Filter != 0 {
			t.Fatalf("mid=%d: Filter = %d, want 0", mid, it.Filter)
		}
		if len(it.FilterFrom) != 0 {
			t.Fatalf("mid=%d: FilterFrom = %v, want empty", mid, it.FilterFrom)
		}
		if len(it.FilterYear) != 0 {
			t.Fatalf("mid=%d: FilterYear = %v, want empty", mid, it.FilterYear)
		}
		if it.URLRole != 0 {
			t.Fatalf("mid=%d: URLRole = %d, want 0", mid, it.URLRole)
		}

		// Update with non-empty filter_* must also reset them to empty.
		f := 2
		if _, err := svc.Update(ctx, it.ID, Write{Filter: &f, FilterFrom: strs("x"), FilterYear: ints(1990)}); err != nil {
			t.Fatalf("mid=%d: Update err = %v, want nil", mid, err)
		}
		raw, _ := store.Find(ctx, it.ID)
		if raw.Filter != 0 || len(raw.FilterFrom) != 0 || len(raw.FilterYear) != 0 || raw.URLRole != 0 {
			t.Fatalf("mid=%d: after update Filter=%d FilterFrom=%v FilterYear=%v URLRole=%d, want all empty",
				mid, raw.Filter, raw.FilterFrom, raw.FilterYear, raw.URLRole)
		}
	}
}

// 扩展类型强制 type=1：type=2 保存直接 422。
func TestExtendedMidRequiresJSONType(t *testing.T) {
	svc, _ := newService()
	ctx := context.Background()

	for _, mid := range []int{int(dedupe.MidActor), int(dedupe.MidRole), int(dedupe.MidWebsite)} {
		w := validVodWrite()
		w.Mid = intp(mid)
		w.Type = intp(TypeXML)
		if _, err := svc.Create(ctx, w); Code(err) != CodeValidation {
			t.Fatalf("mid=%d type=2: Code = %q, want %q (err=%v)", mid, Code(err), CodeValidation, err)
		}
	}
}

// 局部更新语义：只改提交字段，其余保持原值。
func TestPartialUpdateKeepsUntouchedFields(t *testing.T) {
	svc, store := newService()
	ctx := context.Background()

	w := validVodWrite()
	w.AppKey = strp("k")
	w.Filter = intp(2)
	w.FilterFrom = strs("m3u8")
	w.FilterYear = ints(2020)
	w.Opt = intp(1)
	w.InRule = strs("a", "b")
	w.UpRule = strs("a", "g")
	it, err := svc.Create(ctx, w)
	if err != nil {
		t.Fatalf("Create err = %v, want nil", err)
	}

	newName := "改名源"
	if _, err := svc.Update(ctx, it.ID, Write{Name: &newName}); err != nil {
		t.Fatalf("Update err = %v, want nil", err)
	}

	raw, _ := store.Find(ctx, it.ID)
	if raw.Name != newName {
		t.Fatalf("Name = %q, want %q", raw.Name, newName)
	}
	if raw.AppKey != "k" {
		t.Fatalf("AppKey = %q, want %q (unchanged)", raw.AppKey, "k")
	}
	if raw.Filter != 2 || len(raw.FilterFrom) != 1 || raw.FilterFrom[0] != "m3u8" {
		t.Fatalf("filter fields changed: Filter=%d FilterFrom=%v", raw.Filter, raw.FilterFrom)
	}
	if len(raw.FilterYear) != 1 || raw.FilterYear[0] != 2020 {
		t.Fatalf("FilterYear = %v, want [2020]", raw.FilterYear)
	}
	if raw.Opt != 1 {
		t.Fatalf("Opt = %d, want 1", raw.Opt)
	}
	if len(raw.InRule) != 2 || len(raw.UpRule) != 2 {
		t.Fatalf("rules changed: InRule=%v UpRule=%v", raw.InRule, raw.UpRule)
	}
}

// mid 变更时用新字母表重校验已存规则。
func TestMidChangeRevalidatesStoredRules(t *testing.T) {
	svc, _ := newService()
	ctx := context.Background()

	// vod (mid=1) inrule may be [a..h]; "g" is legal for vod but illegal for
	// actor (mid=8, inrule a-c).
	w := validVodWrite()
	w.InRule = strs("a", "g")
	it, err := svc.Create(ctx, w)
	if err != nil {
		t.Fatalf("Create err = %v, want nil", err)
	}

	// Change mid to actor without resubmitting inrule: the stored [a g] must
	// be revalidated against the actor table and rejected (g is illegal).
	mid := intp(int(dedupe.MidActor))
	if _, err := svc.Update(ctx, it.ID, Write{Mid: mid}); Code(err) != CodeValidation {
		t.Fatalf("mid change: Code = %q, want %q (err=%v)", Code(err), CodeValidation, err)
	}

	// A mid change with a valid revalidation succeeds.
	w2 := validVodWrite()
	w2.InRule = strs("a", "b")
	it2, err := svc.Create(ctx, w2)
	if err != nil {
		t.Fatalf("Create err = %v, want nil", err)
	}
	if _, err := svc.Update(ctx, it2.ID, Write{Mid: mid}); err != nil {
		t.Fatalf("mid change valid: err = %v, want nil", err)
	}
}

// 缺失行：Detail/Update/Delete 返回 not_found。
func TestNotFound(t *testing.T) {
	svc, _ := newService()
	ctx := context.Background()

	if _, err := svc.Detail(ctx, 999); Code(err) != CodeNotFound {
		t.Fatalf("Detail missing: Code = %q, want %q (err=%v)", Code(err), CodeNotFound, err)
	}
	name := "x"
	if _, err := svc.Update(ctx, 999, Write{Name: &name}); Code(err) != CodeNotFound {
		t.Fatalf("Update missing: Code = %q, want %q (err=%v)", Code(err), CodeNotFound, err)
	}
	if err := svc.Delete(ctx, 999); Code(err) != CodeNotFound {
		t.Fatalf("Delete missing: Code = %q, want %q (err=%v)", Code(err), CodeNotFound, err)
	}
}

// 删除成功；之后 Detail 返回 not_found。
func TestDelete(t *testing.T) {
	svc, _ := newService()
	ctx := context.Background()

	it, err := svc.Create(ctx, validVodWrite())
	if err != nil {
		t.Fatalf("Create err = %v, want nil", err)
	}
	if err := svc.Delete(ctx, it.ID); err != nil {
		t.Fatalf("Delete err = %v, want nil", err)
	}
	if _, err := svc.Detail(ctx, it.ID); Code(err) != CodeNotFound {
		t.Fatalf("Detail after delete: Code = %q, want %q (err=%v)", Code(err), CodeNotFound, err)
	}
}

// 列表按 id 倒序且 appkey 掩码。
func TestListNewestFirstAndMasked(t *testing.T) {
	svc, _ := newService()
	ctx := context.Background()

	w := validVodWrite()
	w.AppKey = strp("k")
	if _, err := svc.Create(ctx, w); err != nil {
		t.Fatalf("Create err = %v, want nil", err)
	}
	w2 := validVodWrite()
	w2.Name = strp("第二个源")
	w2.AppKey = strp("second-key")
	if _, err := svc.Create(ctx, w2); err != nil {
		t.Fatalf("Create err = %v, want nil", err)
	}

	page, err := svc.List(ctx, 1, 10)
	if err != nil {
		t.Fatalf("List err = %v, want nil", err)
	}
	if page.Total != 2 || len(page.Items) != 2 {
		t.Fatalf("Total=%d len=%d, want 2/2", page.Total, len(page.Items))
	}
	if page.Items[0].Name != "第二个源" {
		t.Fatalf("first item Name = %q, want newest first", page.Items[0].Name)
	}
	if page.Items[0].AppKey != SecretMask {
		t.Fatalf("list AppKey = %q, want mask %q", page.Items[0].AppKey, SecretMask)
	}
}

// 未知错误不映射为已知 code。
func TestCodeUnknownError(t *testing.T) {
	if Code(errors.New("other")) != "" {
		t.Fatal("Code(other) = non-empty, want empty")
	}
	if Code(nil) != "" {
		t.Fatal("Code(nil) = non-empty, want empty")
	}
}
