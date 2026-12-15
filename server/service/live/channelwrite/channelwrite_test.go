package channelwrite

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/live/channels"
)

// syntheticSlug is a deterministic stand-in for v11 Pinyin::slug: lower-case,
// spaces become hyphens, bounded to maxLen runes.
func syntheticSlug(name string, maxLen int) string {
	s := strings.ToLower(name)
	s = strings.NewReplacer(" ", "-").Replace(s)
	r := []rune(s)
	if maxLen > 0 && len(r) > maxLen {
		r = r[:maxLen]
	}
	return string(r)
}

// escapePurify is a deterministic stand-in for v11 HtmlSanitizer::purify: it
// escapes angle brackets so the stored content is visibly different from the raw
// input (proving the injection is wired and applied).
func escapePurify(s string) string {
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	return s
}

// testStore builds a store with one category (id 5) and no channels.
func testStore() *MemoryStore {
	return NewMemoryStore([]uint32{5}, nil)
}

// wantValidation asserts err is a validation_failed rejection.
func wantValidation(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("err = nil, want validation_failed")
	}
	if got := ValidationCode(err); got != CodeValidationFailed {
		t.Fatalf("code = %q, want %q", got, CodeValidationFailed)
	}
}

// create runs Decode + Service.Create on the given JSON body.
func create(t *testing.T, s *Service, body string) (*Detail, error) {
	t.Helper()
	p, err := Decode(json.RawMessage(body))
	if err != nil {
		return nil, err
	}
	return s.Create(context.Background(), p)
}

func TestCreateCateIDNonexistentValidationFailed(t *testing.T) {
	s := New(testStore(), syntheticSlug, escapePurify, nil)
	_, err := create(t, s, `{"cate_id":999999,"name":"央视新闻","status":1}`)
	wantValidation(t, err)
}

func TestCreateCateIDMissingValidationFailed(t *testing.T) {
	s := New(testStore(), syntheticSlug, escapePurify, nil)
	_, err := create(t, s, `{"name":"央视新闻","status":1}`)
	wantValidation(t, err)
}

func TestCreateCateIDZeroNoCategory(t *testing.T) {
	store := testStore()
	s := New(store, syntheticSlug, escapePurify, nil)
	d, err := create(t, s, `{"cate_id":0,"name":"无分类频道","status":1}`)
	if err != nil {
		t.Fatalf("Create = %v, want nil", err)
	}
	if d.CateID != 0 || d.Name != "无分类频道" || d.Status != 1 {
		t.Fatalf("detail = %+v, want cate_id=0 name=无分类频道 status=1", d)
	}
}

func TestCreateURLsAllDefaultSortBecomesSequence(t *testing.T) {
	// D13 acceptance: urls 三条全缺省 sort → [1,2,3].
	store := testStore()
	s := New(store, syntheticSlug, escapePurify, nil)
	d, err := create(t, s, `{
		"cate_id":5,"name":"央视新闻","status":1,
		"urls":[
			{"quality":"标清","protocol":"hls","url":"https://e/1.m3u8"},
			{"quality":"高清","protocol":"hls","url":"https://e/2.m3u8"},
			{"quality":"超清","protocol":"hls","url":"https://e/3.m3u8"}
		]}`)
	if err != nil {
		t.Fatalf("Create = %v, want nil", err)
	}
	got := make([]int, 0, len(d.URLs))
	for _, u := range d.URLs {
		got = append(got, u.Sort)
	}
	if want := []int{1, 2, 3}; !reflect.DeepEqual(got, want) {
		t.Fatalf("sorts = %v, want %v", got, want)
	}
	if store.URLCount(d.ID) != 3 {
		t.Fatalf("URLCount = %d, want 3", store.URLCount(d.ID))
	}
}

func TestCreateURLsPreservesExplicitGap(t *testing.T) {
	// D13 acceptance: (1,3,7) 保号不压缩.
	store := testStore()
	s := New(store, syntheticSlug, escapePurify, nil)
	d, err := create(t, s, `{
		"cate_id":5,"name":"央视新闻","status":1,
		"urls":[
			{"sort":1,"quality":"标清","protocol":"hls","url":"https://e/1.m3u8"},
			{"sort":3,"quality":"高清","protocol":"flv","url":"https://e/3.flv"},
			{"sort":7,"quality":"超清","protocol":"rtmp","url":"rtmp://e/7"}
		]}`)
	if err != nil {
		t.Fatalf("Create = %v, want nil", err)
	}
	want := []URL{
		{Sort: 1, Quality: "标清", Protocol: "hls", URL: "https://e/1.m3u8"},
		{Sort: 3, Quality: "高清", Protocol: "flv", URL: "https://e/3.flv"},
		{Sort: 7, Quality: "超清", Protocol: "rtmp", URL: "rtmp://e/7"},
	}
	if !reflect.DeepEqual(d.URLs, want) {
		t.Fatalf("urls = %#v, want %#v", d.URLs, want)
	}
}

func TestCreateURLsProtocolDashValidationFailed(t *testing.T) {
	// D13 acceptance: protocol=dash → 422 (validation_failed).
	s := New(testStore(), syntheticSlug, escapePurify, nil)
	_, err := create(t, s, `{"cate_id":5,"name":"x","status":1,
		"urls":[{"quality":"q","protocol":"dash","url":"https://e/1.m3u8"}]}`)
	wantValidation(t, err)
}

func TestCreateUnknownTopLevelKeyValidationFailed(t *testing.T) {
	s := New(testStore(), syntheticSlug, escapePurify, nil)
	_, err := create(t, s, `{"cate_id":5,"name":"x","status":1,"hits":100}`)
	wantValidation(t, err)
}

func TestCreateContentPurified(t *testing.T) {
	store := testStore()
	s := New(store, syntheticSlug, escapePurify, nil)
	d, err := create(t, s, `{"cate_id":5,"name":"x","status":1,"content":"<p>简介</p><script>alert(1)</script>"}`)
	if err != nil {
		t.Fatalf("Create = %v, want nil", err)
	}
	want := "&lt;p&gt;简介&lt;/p&gt;&lt;script&gt;alert(1)&lt;/script&gt;"
	if d.Content != want {
		t.Fatalf("content = %q, want purified %q", d.Content, want)
	}
}

func TestCreateContentNotStringValidationFailed(t *testing.T) {
	s := New(testStore(), syntheticSlug, escapePurify, nil)
	_, err := create(t, s, `{"cate_id":5,"name":"x","status":1,"content":123}`)
	wantValidation(t, err)
}

func TestCreateContentTooLongValidationFailed(t *testing.T) {
	s := New(testStore(), syntheticSlug, escapePurify, nil)
	long := strings.Repeat("a", ContentMaxBytes+1)
	body := `{"cate_id":5,"name":"x","status":1,"content":"` + long + `"}`
	_, err := create(t, s, body)
	wantValidation(t, err)
}

func TestCreateEnSlugFallbackAndDefaultStatus(t *testing.T) {
	store := testStore()
	s := New(store, syntheticSlug, escapePurify, nil)
	d, err := create(t, s, `{"cate_id":5,"name":"央视 新闻"}`)
	if err != nil {
		t.Fatalf("Create = %v, want nil", err)
	}
	if d.En != "央视-新闻" {
		t.Fatalf("en = %q, want slug %q", d.En, "央视-新闻")
	}
	if d.Status != 1 {
		t.Fatalf("status = %d, want default 1", d.Status)
	}
	if d.Sort != 0 || d.IsLocked != 0 || d.Level != 0 {
		t.Fatalf("defaults = sort %d is_locked %d level %d, want all 0", d.Sort, d.IsLocked, d.Level)
	}
}

func TestCreatePicSchemeValidation(t *testing.T) {
	s := New(testStore(), syntheticSlug, escapePurify, nil)
	if _, err := create(t, s, `{"cate_id":5,"name":"x","pic":"https://e/p.jpg"}`); err != nil {
		t.Fatalf("https pic = %v, want nil", err)
	}
	_, err := create(t, s, `{"cate_id":5,"name":"x","pic":"javascript:alert(1)"}`)
	wantValidation(t, err)
}

func TestUpdateNotFound(t *testing.T) {
	s := New(testStore(), syntheticSlug, escapePurify, nil)
	p, err := Decode(json.RawMessage(`{"name":"x"}`))
	if err != nil {
		t.Fatalf("Decode = %v", err)
	}
	_, err = s.Update(context.Background(), 999999, p)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update = %v, want ErrNotFound", err)
	}
}

func TestUpdateURLsAbsentClears(t *testing.T) {
	store := NewMemoryStore([]uint32{5}, []Seed{{
		Channel: Channel{ID: 10, CateID: 5, Name: "旧名", Status: 1},
		URLs: []URL{
			{Sort: 1, Quality: "q", Protocol: "hls", URL: "https://e/1"},
			{Sort: 3, Quality: "q", Protocol: "hls", URL: "https://e/3"},
		},
	}})
	s := New(store, syntheticSlug, escapePurify, nil)
	p, err := Decode(json.RawMessage(`{"name":"新名"}`))
	if err != nil {
		t.Fatalf("Decode = %v", err)
	}
	d, err := s.Update(context.Background(), 10, p)
	if err != nil {
		t.Fatalf("Update = %v, want nil", err)
	}
	if d.Name != "新名" {
		t.Fatalf("name = %q, want 新名", d.Name)
	}
	if store.URLCount(10) != 0 {
		t.Fatalf("URLCount = %d, want 0 (urls absent clears)", store.URLCount(10))
	}
}

func TestUpdateKeepsI18nWhenAbsent(t *testing.T) {
	store := NewMemoryStore([]uint32{5}, []Seed{{
		Channel: Channel{ID: 10, CateID: 5, Name: "旧名", Status: 1},
		I18n:    []I18nEntry{{Lang: "en", Name: "Old Name"}},
	}})
	s := New(store, syntheticSlug, escapePurify, nil)
	p, err := Decode(json.RawMessage(`{"name":"新名"}`))
	if err != nil {
		t.Fatalf("Decode = %v", err)
	}
	if _, err := s.Update(context.Background(), 10, p); err != nil {
		t.Fatalf("Update = %v, want nil", err)
	}
	if store.I18nCount(10) != 1 {
		t.Fatalf("I18nCount = %d, want 1 (absent i18n keeps)", store.I18nCount(10))
	}
}

func TestCreateI18nWhitelistAndPurify(t *testing.T) {
	store := testStore()
	s := New(store, syntheticSlug, escapePurify, nil)
	d, err := create(t, s, `{
		"cate_id":5,"name":"央视新闻","status":1,
		"i18n":{
			"en":{"name":"CCTV News","sub":"sub","blurb":"blurb","content":"<p>desc</p>"},
			"zh-Hant":{"name":"央視新聞"}
		}}`)
	if err != nil {
		t.Fatalf("Create = %v, want nil", err)
	}
	got := store.I18n(d.ID)
	if len(got) != 2 {
		t.Fatalf("i18n rows = %d, want 2", len(got))
	}
	en := got[0]
	if en.Lang != "en" || en.Name != "CCTV News" || en.Content != "&lt;p&gt;desc&lt;/p&gt;" {
		t.Fatalf("en = %+v, want purified content", en)
	}
}

func TestCreateI18nUnknownFieldValidationFailed(t *testing.T) {
	s := New(testStore(), syntheticSlug, escapePurify, nil)
	_, err := create(t, s, `{"cate_id":5,"name":"x","status":1,"i18n":{"en":{"name":"n","status":1}}}`)
	wantValidation(t, err)
}

func TestCreateI18nNonObjectEntryValidationFailed(t *testing.T) {
	s := New(testStore(), syntheticSlug, escapePurify, nil)
	_, err := create(t, s, `{"cate_id":5,"name":"x","status":1,"i18n":{"en":[]}}`)
	wantValidation(t, err)
}

func TestUpdateI18nDeleteAndLangGate(t *testing.T) {
	store := NewMemoryStore([]uint32{5}, []Seed{{
		Channel: Channel{ID: 10, CateID: 5, Name: "旧名", Status: 1},
		I18n: []I18nEntry{
			{Lang: "en", Name: "Old"},
			{Lang: "ja", Name: "旧"},
		},
	}})

	// nil lang gate accepts all; explicit null deletes one language.
	s := New(store, syntheticSlug, escapePurify, nil)
	p, err := Decode(json.RawMessage(`{"name":"新名","i18n":{"en":null}}`))
	if err != nil {
		t.Fatalf("Decode = %v", err)
	}
	if _, err := s.Update(context.Background(), 10, p); err != nil {
		t.Fatalf("Update = %v, want nil", err)
	}
	got := store.I18n(10)
	if len(got) != 1 || got[0].Lang != "ja" {
		t.Fatalf("i18n = %+v, want only ja retained", got)
	}

	// A lang gate rejecting "ja" makes the same write fail validation_failed.
	gated := New(store, syntheticSlug, escapePurify, func(lang string) bool { return lang == "en" })
	p2, err := Decode(json.RawMessage(`{"name":"新名","i18n":{"ja":{"name":"x"}}}`))
	if err != nil {
		t.Fatalf("Decode = %v", err)
	}
	if _, err := gated.Update(context.Background(), 10, p2); err == nil {
		t.Fatal("Update with gated lang = nil, want validation_failed")
	} else {
		wantValidation(t, err)
	}
}

func TestDeleteCascadeMissingIDsIgnored(t *testing.T) {
	// D13 acceptance: DELETE ids=[x,999999] → deleted=1 且 live_url/live_i18n 归零.
	store := NewMemoryStore([]uint32{5}, []Seed{{
		Channel: Channel{ID: 42, CateID: 5, Name: "待删", Status: 1},
		URLs: []URL{
			{Sort: 1, Quality: "q", Protocol: "hls", URL: "https://e/1"},
			{Sort: 2, Quality: "q", Protocol: "hls", URL: "https://e/2"},
		},
		I18n: []I18nEntry{
			{Lang: "en", Name: "To Delete"},
			{Lang: "ja", Name: "削除"},
		},
	}})
	s := New(store, syntheticSlug, escapePurify, nil)
	deleted, err := s.Delete(context.Background(), []uint32{42, 999999})
	if err != nil {
		t.Fatalf("Delete = %v, want nil", err)
	}
	if deleted != 1 {
		t.Fatalf("deleted = %d, want 1", deleted)
	}
	if store.URLCount(42) != 0 {
		t.Fatalf("URLCount(42) = %d, want 0", store.URLCount(42))
	}
	if store.I18nCount(42) != 0 {
		t.Fatalf("I18nCount(42) = %d, want 0", store.I18nCount(42))
	}
	if _, ok := store.Live(42); ok {
		t.Fatal("Live(42) still present, want physically deleted")
	}
}

func TestDeleteDuplicateIDsCountOnce(t *testing.T) {
	store := NewMemoryStore([]uint32{5}, []Seed{{
		Channel: Channel{ID: 7, CateID: 5, Name: "x", Status: 1},
	}})
	s := New(store, syntheticSlug, escapePurify, nil)
	deleted, err := s.Delete(context.Background(), []uint32{7, 7})
	if err != nil {
		t.Fatalf("Delete = %v, want nil", err)
	}
	if deleted != 1 {
		t.Fatalf("deleted = %d, want 1 (duplicate ids count once)", deleted)
	}
}

func TestBatchWhitelistOnlyStatusIsLockedSortCateID(t *testing.T) {
	if _, _, err := DecodeBatch(json.RawMessage(`{"ids":[1],"set":{"name":"x"}}`)); err == nil {
		t.Fatal("DecodeBatch(set.name) = nil, want validation_failed")
	} else {
		wantValidation(t, err)
	}
	if _, _, err := DecodeBatch(json.RawMessage(`{"ids":[1],"set":{"status":1,"extra":1}}`)); err == nil {
		t.Fatal("DecodeBatch(set.extra) = nil, want validation_failed")
	} else {
		wantValidation(t, err)
	}
}

func TestBatchAppliesFieldsAndCateIDExistence(t *testing.T) {
	store := NewMemoryStore([]uint32{5, 6}, []Seed{
		{Channel: Channel{ID: 1, CateID: 5, Name: "a", Status: 1, IsLocked: 0, Sort: 10}},
		{Channel: Channel{ID: 2, CateID: 5, Name: "b", Status: 1, IsLocked: 0, Sort: 20}},
	})
	s := New(store, syntheticSlug, escapePurify, nil)

	ids, set, err := DecodeBatch(json.RawMessage(`{"ids":[1,2,999999],"set":{"status":0,"is_locked":1,"sort":7,"cate_id":6}}`))
	if err != nil {
		t.Fatalf("DecodeBatch = %v, want nil", err)
	}
	res, err := s.Batch(context.Background(), ids, set)
	if err != nil {
		t.Fatalf("Batch = %v, want nil", err)
	}
	if res.Matched != 3 || res.Updated != 3 {
		t.Fatalf("result = %+v, want matched=3 updated=3", res)
	}
	for _, id := range []uint32{1, 2} {
		ch, ok := store.Live(id)
		if !ok {
			t.Fatalf("Live(%d) missing", id)
		}
		if ch.Status != 0 || ch.IsLocked != 1 || ch.Sort != 7 || ch.CateID != 6 {
			t.Fatalf("Live(%d) = %+v, want status=0 is_locked=1 sort=7 cate_id=6", id, ch)
		}
	}

	// batch cate_id must exist (positive and hit live_category).
	_, setBad, err := DecodeBatch(json.RawMessage(`{"ids":[1],"set":{"cate_id":999999}}`))
	if err != nil {
		t.Fatalf("DecodeBatch = %v", err)
	}
	if _, err := s.Batch(context.Background(), []uint32{1}, setBad); err == nil {
		t.Fatal("Batch(cate_id=999999) = nil, want validation_failed")
	} else {
		wantValidation(t, err)
	}
}

func TestBatchIDsValidation(t *testing.T) {
	cases := []string{
		`{"ids":[],"set":{"status":1}}`,      // empty
		`{"ids":[0],"set":{"status":1}}`,     // not positive
		`{"ids":[1.5],"set":{"status":1}}`,   // float
		`{"ids":{"1":1},"set":{"status":1}}`, // not a list
		`{"ids":[1],"set":{}}`,               // empty set
		`{"ids":[1],"set":{"cate_id":0}}`,    // cate_id not positive
	}
	for _, c := range cases {
		if _, _, err := DecodeBatch(json.RawMessage(c)); err == nil {
			t.Fatalf("DecodeBatch(%s) = nil, want validation_failed", c)
		} else {
			wantValidation(t, err)
		}
	}
}

func TestCodeAndValidationCodeHelpers(t *testing.T) {
	if Code(&ValidationError{Code: CodeValidationFailed}) != CodeValidationFailed {
		t.Fatalf("Code(validation) = %q, want %q", Code(&ValidationError{Code: CodeValidationFailed}), CodeValidationFailed)
	}
	if Code(ErrNotFound) != CodeNotFound {
		t.Fatalf("Code(ErrNotFound) = %q, want %q", Code(ErrNotFound), CodeNotFound)
	}
	if Code(nil) != "" {
		t.Fatalf("Code(nil) = %q, want empty", Code(nil))
	}
	if channels.CodeValidationFailed != CodeValidationFailed {
		t.Fatalf("channels code %q != channelwrite code %q", channels.CodeValidationFailed, CodeValidationFailed)
	}
}
