package category

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
)

// testSlug is a synthetic transliteration used to exercise the en fallback
// deterministically: lower-case, spaces become hyphens, non-ASCII is dropped.
func testSlug(name string, maxLen int) string {
	s := strings.ToLower(name)
	s = strings.NewReplacer(" ", "-").Replace(s)
	if maxLen > 0 && len([]rune(s)) > maxLen {
		s = string([]rune(s)[:maxLen])
	}
	return s
}

func newSvc(cats []Category, chs []Channel) (*Service, *MemoryStore) {
	store := NewMemoryStore(cats, chs)
	return New(store, testSlug), store
}

func ctx() context.Context { return context.Background() }

func decode(t *testing.T, raw string) Patch {
	t.Helper()
	p, err := Decode(json.RawMessage(raw))
	if err != nil {
		t.Fatalf("Decode(%s) unexpected error: %v", raw, err)
	}
	return p
}

func decodeErr(t *testing.T, raw string) error {
	t.Helper()
	_, err := Decode(json.RawMessage(raw))
	if err == nil {
		t.Fatalf("Decode(%s) expected error, got nil", raw)
	}
	if Code(err) != CodeValidationFailed {
		t.Fatalf("Decode(%s) code = %q, want %q", raw, Code(err), CodeValidationFailed)
	}
	return err
}

func TestDecodeFullPatch(t *testing.T) {
	p := decode(t, `{"name":"央视","en":"cctv","pic":"https://a.example/p.png","sort":5,"status":1}`)
	if p.Name == nil || *p.Name != "央视" {
		t.Fatalf("name = %v, want 央视", p.Name)
	}
	if p.En == nil || *p.En != "cctv" {
		t.Fatalf("en = %v, want cctv", p.En)
	}
	if p.Pic == nil || *p.Pic != "https://a.example/p.png" {
		t.Fatalf("pic = %v", p.Pic)
	}
	if p.Sort == nil || *p.Sort != 5 {
		t.Fatalf("sort = %v, want 5", p.Sort)
	}
	if p.Status == nil || *p.Status != 1 {
		t.Fatalf("status = %v, want 1", p.Status)
	}
}

func TestDecodeAbsentFieldsAreNil(t *testing.T) {
	p := decode(t, `{"name":"央视"}`)
	if p.Name == nil || *p.Name != "央视" {
		t.Fatalf("name = %v", p.Name)
	}
	if p.En != nil || p.Pic != nil || p.Sort != nil || p.Status != nil {
		t.Fatalf("absent fields must be nil: %+v", p)
	}
}

func TestDecodeEmptyObject(t *testing.T) {
	p := decode(t, `{}`)
	if p.Name != nil || p.En != nil || p.Pic != nil || p.Sort != nil || p.Status != nil {
		t.Fatalf("empty object must yield nil fields: %+v", p)
	}
}

func TestDecodeUnknownKeyRejected(t *testing.T) {
	for _, raw := range []string{
		`{"name":"央视","pid":1}`,
		`{"name":"央视","mid":1}`,
		`{"name":"央视","id":5}`,
		`{"name":"央视","hits":3}`,
		`{"name":"央视","extra":true}`,
	} {
		decodeErr(t, raw)
	}
}

func TestDecodeNonObjectRejected(t *testing.T) {
	for _, raw := range []string{
		`[]`,
		`"央视"`,
		`null`,
		`5`,
		`true`,
	} {
		decodeErr(t, raw)
	}
}

func TestDecodeNameRules(t *testing.T) {
	// blank after PHP trim → rejected.
	decodeErr(t, `{"name":"   "}`)
	decodeErr(t, `{"name":"\t\n"}`)
	// over column width (101 runes).
	decodeErr(t, `{"name":"`+strings.Repeat("a", 101)+`"}`)
	// a control/format character (valid JSON escapes).
	decodeErr(t, `{"name":"央\u0000视"}`) // NUL control char
	decodeErr(t, `{"name":"央\u200B视"}`) // zero-width space (Cf)
	// non-string shape.
	decodeErr(t, `{"name":5}`)
	decodeErr(t, `{"name":null}`)
	decodeErr(t, `{"name":["央视"]}`)

	// PHP trim charlist does not strip U+3000, so it survives.
	p := decode(t, `{"name":"\u3000央视\u3000"}`)
	if *p.Name != "\u3000央视\u3000" {
		t.Fatalf("name = %q, want U+3000 preserved", *p.Name)
	}
	// 100 runes is exactly allowed.
	p = decode(t, `{"name":"`+strings.Repeat("a", 100)+`"}`)
	if p.Name == nil || len([]rune(*p.Name)) != 100 {
		t.Fatalf("100-rune name must be accepted")
	}
}

func TestDecodeEnRules(t *testing.T) {
	// empty en is allowed (falls back to slug at the service layer).
	p := decode(t, `{"name":"央视","en":""}`)
	if p.En == nil || *p.En != "" {
		t.Fatalf("en = %v, want empty", p.En)
	}
	// over 100 runes rejected.
	decodeErr(t, `{"en":"`+strings.Repeat("a", 101)+`"}`)
	decodeErr(t, `{"en":5}`)
	decodeErr(t, `{"en":null}`)
}

func TestDecodePicSchemeRules(t *testing.T) {
	// http/https/mac allowed.
	for _, pic := range []string{
		`https://a.example/p.png`,
		`http://a.example/p.png`,
		`mac:abc123`,
	} {
		p := decode(t, `{"pic":`+strconv.Quote(pic)+`}`)
		if p.Pic == nil || *p.Pic != pic {
			t.Fatalf("pic = %v, want %q", p.Pic, pic)
		}
	}
	// empty pic allowed (no picture).
	p := decode(t, `{"pic":""}`)
	if p.Pic == nil || *p.Pic != "" {
		t.Fatalf("pic = %v, want empty", p.Pic)
	}
	// disallowed / evasive schemes rejected (mirrors UrlSchemeGuard).
	for _, pic := range []string{
		`javascript:alert(1)`,
		`javascript&#58;alert(1)`,
		`javascript%3Aalert(1)`,
		`ftp://a.example/p.png`,
		`data:text/html,<script>`,
	} {
		decodeErr(t, `{"pic":`+strconv.Quote(pic)+`}`)
	}
	// non-string / over 1024 runes rejected.
	decodeErr(t, `{"pic":5}`)
	decodeErr(t, `{"pic":null}`)
	decodeErr(t, `{"pic":"`+strings.Repeat("a", 1025)+`"}`)
}

func TestDecodeSortStrictUint(t *testing.T) {
	// native integer and digit-string (no leading zero) accepted.
	for _, raw := range []string{
		`{"sort":0}`,
		`{"sort":65535}`,
		`{"sort":"5"}`,
		`{"sort":"0"}`,
	} {
		if _, err := Decode(json.RawMessage(raw)); err != nil {
			t.Fatalf("Decode(%s) = %v, want nil", raw, err)
		}
	}
	// rejected shapes (mirroring ConcernsStrictIntegers::strictUint).
	for _, raw := range []string{
		`{"sort":65536}`,      // over column width
		`{"sort":-1}`,         // negative
		`{"sort":1.5}`,        // float
		`{"sort":"1e3"}`,      // exponent string
		`{"sort":"007"}`,      // leading zero
		`{"sort":""}`,         // empty string
		`{"sort":null}`,       // null
		`{"sort":true}`,       // boolean
		`{"sort":[1]}`,        // array
		`{"sort":4294967296}`, // over uint32
	} {
		decodeErr(t, raw)
	}
}

func TestDecodeStatusStrictUint(t *testing.T) {
	for _, raw := range []string{
		`{"status":0}`,
		`{"status":1}`,
		`{"status":"0"}`,
		`{"status":"1"}`,
	} {
		p, err := Decode(json.RawMessage(raw))
		if err != nil {
			t.Fatalf("Decode(%s) = %v, want nil", raw, err)
		}
		if p.Status == nil {
			t.Fatalf("Decode(%s) status = nil", raw)
		}
	}
	// status is 0/1 only.
	for _, raw := range []string{
		`{"status":2}`,
		`{"status":"2"}`,
		`{"status":-1}`,
		`{"status":1.5}`,
		`{"status":"007"}`,
	} {
		decodeErr(t, raw)
	}
}

func TestStrictUintEdges(t *testing.T) {
	cases := []struct {
		raw  string
		max  uint32
		want uint32
		ok   bool
	}{
		{`0`, 65535, 0, true},
		{`"0"`, 65535, 0, true},
		{`"00"`, 65535, 0, false},
		{`"5"`, 65535, 5, true},
		{`5`, 65535, 5, true},
		{`1.5`, 65535, 0, false},
		{`-1`, 65535, 0, false},
		{`"1e3"`, 65535, 0, false},
		{`true`, 65535, 0, false},
		{`null`, 65535, 0, false},
		{`65536`, 65535, 0, false},
		{`"65536"`, 65535, 0, false},
	}
	for _, c := range cases {
		got, ok := strictUint(json.RawMessage(c.raw), c.max)
		if ok != c.ok || got != c.want {
			t.Errorf("strictUint(%s, %d) = (%d, %v), want (%d, %v)", c.raw, c.max, got, ok, c.want, c.ok)
		}
	}
}

func TestCreateDefaultsAndSlugFallback(t *testing.T) {
	svc, store := newSvc(nil, nil)
	got, err := svc.Create(ctx(), decode(t, `{"name":"央视"}`))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got.ID != 1 {
		t.Fatalf("id = %d, want 1", got.ID)
	}
	if got.En != "央视" {
		t.Fatalf("slug fallback en = %q, want %q (synthetic slug keeps 央视)", got.En, "央视")
	}
	if got.Sort != 0 {
		t.Fatalf("default sort = %d, want 0", got.Sort)
	}
	if got.Status != 1 {
		t.Fatalf("default status = %d, want 1", got.Status)
	}
	persisted, _ := store.Find(ctx(), 1)
	if persisted == nil || persisted.Name != "央视" {
		t.Fatalf("persisted row missing or wrong: %+v", persisted)
	}
}

func TestCreateSlugFallbackHyphenates(t *testing.T) {
	svc, _ := newSvc(nil, nil)
	got, err := svc.Create(ctx(), decode(t, `{"name":"CCTV News"}`))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got.En != "cctv-news" {
		t.Fatalf("slug fallback en = %q, want %q", got.En, "cctv-news")
	}
}

func TestCreateExplicitEnPreserved(t *testing.T) {
	svc, _ := newSvc(nil, nil)
	got, err := svc.Create(ctx(), decode(t, `{"name":"央视","en":"cctv"}`))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got.En != "cctv" {
		t.Fatalf("explicit en must be preserved, got %q", got.En)
	}
}

func TestCreateRequiresName(t *testing.T) {
	svc, _ := newSvc(nil, nil)
	// Absent name: patch has no Name, service must reject with validation_failed.
	_, err := svc.Create(ctx(), Patch{})
	if err == nil || Code(err) != CodeValidationFailed {
		t.Fatalf("Create(empty patch) = %v, want validation_failed", err)
	}
}

func TestCreateNilSlugLeavesEmptyEn(t *testing.T) {
	// When the transliteration dependency is not wired (nil slug), an empty en
	// stays empty — v11 resolveEn has no hash fallback for live_category.
	store := NewMemoryStore(nil, nil)
	svc := New(store, nil)
	got, err := svc.Create(ctx(), decode(t, `{"name":"央视"}`))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got.En != "" {
		t.Fatalf("nil slug en = %q, want empty", got.En)
	}
}

func TestUpdateKeepsAbsentFields(t *testing.T) {
	svc, _ := newSvc([]Category{
		{ID: 7, Name: "央视", En: "cctv", Pic: "https://a/p.png", Sort: 9, Status: 1},
	}, nil)
	got, err := svc.Update(ctx(), 7, decode(t, `{"name":"央视新"}`))
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got.Name != "央视新" {
		t.Fatalf("name = %q, want 央视新", got.Name)
	}
	if got.En != "cctv" || got.Pic != "https://a/p.png" || got.Sort != 9 || got.Status != 1 {
		t.Fatalf("absent fields must keep existing: %+v", got)
	}
}

func TestUpdateEnEmptyFallsBackToSlugOfNewName(t *testing.T) {
	svc, _ := newSvc([]Category{
		{ID: 7, Name: "央视", En: "cctv", Status: 1},
	}, nil)
	got, err := svc.Update(ctx(), 7, decode(t, `{"name":"CCTV News","en":""}`))
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got.En != "cctv-news" {
		t.Fatalf("en = %q, want %q", got.En, "cctv-news")
	}
}

func TestUpdateNotFound(t *testing.T) {
	svc, _ := newSvc(nil, nil)
	_, err := svc.Update(ctx(), 99, decode(t, `{"name":"x"}`))
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if Code(err) != CodeNotFound {
		t.Fatalf("code = %q, want %q", Code(err), CodeNotFound)
	}
}

func TestDetail(t *testing.T) {
	svc, _ := newSvc([]Category{{ID: 3, Name: "卫视", En: "weishi", Status: 1}}, nil)
	got, err := svc.Detail(ctx(), 3)
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}
	if got.Name != "卫视" {
		t.Fatalf("name = %q, want 卫视", got.Name)
	}
	_, err = svc.Detail(ctx(), 99)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Detail(99) = %v, want ErrNotFound", err)
	}
}

func TestDeleteMovesChannelsToUncategorized(t *testing.T) {
	svc, store := newSvc(
		[]Category{{ID: 5, Name: "央视", En: "cctv", Status: 1}},
		[]Channel{
			{ID: 1, CateID: 5},
			{ID: 2, CateID: 5},
			{ID: 3, CateID: 6}, // another category, untouched
		},
	)
	moved, err := svc.Delete(ctx(), 5)
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if moved != 2 {
		t.Fatalf("moved = %d, want 2", moved)
	}
	for _, id := range []uint32{1, 2} {
		ch, ok := store.Channel(id)
		if !ok || ch.CateID != 0 {
			t.Fatalf("channel %d cate_id = %v, want 0", id, ch)
		}
	}
	ch3, _ := store.Channel(3)
	if ch3.CateID != 6 {
		t.Fatalf("unrelated channel 3 cate_id = %d, want 6 (untouched)", ch3.CateID)
	}
	if _, err := store.Find(ctx(), 5); err != nil {
		t.Fatalf("Find after delete: %v", err)
	} else if c, _ := store.Find(ctx(), 5); c != nil {
		t.Fatalf("category 5 must be deleted, got %+v", c)
	}
}

func TestDeleteNoChannelsMovedZero(t *testing.T) {
	svc, _ := newSvc([]Category{{ID: 5, Name: "央视", En: "cctv", Status: 1}}, nil)
	moved, err := svc.Delete(ctx(), 5)
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if moved != 0 {
		t.Fatalf("moved = %d, want 0", moved)
	}
}

func TestDeleteNotFound(t *testing.T) {
	svc, _ := newSvc(nil, nil)
	_, err := svc.Delete(ctx(), 99)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Delete(99) = %v, want ErrNotFound", err)
	}
	if Code(err) != CodeNotFound {
		t.Fatalf("code = %q, want %q", Code(err), CodeNotFound)
	}
}

func TestListOrderingAndPagination(t *testing.T) {
	svc, _ := newSvc([]Category{
		{ID: 1, Name: "地方", En: "difang", Sort: 20, Status: 1},
		{ID: 2, Name: "央视", En: "cctv", Sort: 10, Status: 1},
		{ID: 3, Name: "卫视", En: "weishi", Sort: 10, Status: 1},
	}, nil)
	items, total, err := svc.List(ctx(), 1, 100)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if total != 3 {
		t.Fatalf("total = %d, want 3", total)
	}
	// sort ASC, then id ASC: 央视(10,2), 卫视(10,3), 地方(20,1).
	wantOrder := []string{"央视", "卫视", "地方"}
	for i, want := range wantOrder {
		if items[i].Name != want {
			t.Fatalf("items[%d] = %q, want %q", i, items[i].Name, want)
		}
	}

	page2, total2, err := svc.List(ctx(), 2, 2)
	if err != nil {
		t.Fatalf("List page2: %v", err)
	}
	if total2 != 3 || len(page2) != 1 || page2[0].Name != "地方" {
		t.Fatalf("page2 = %+v (total %d), want [地方] (total 3)", page2, total2)
	}
}

func TestCodeHelper(t *testing.T) {
	if Code(&ValidationError{Code: CodeValidationFailed}) != CodeValidationFailed {
		t.Fatalf("Code(validation) mismatch")
	}
	if Code(ErrNotFound) != CodeNotFound {
		t.Fatalf("Code(not_found) mismatch")
	}
	if Code(errors.New("other")) != "" {
		t.Fatalf("Code(other) must be empty")
	}
}

// scriptedStore lets a test script each Store method's result, to exercise the
// Service error-propagation branches that MemoryStore never hits (it never
// fails and never returns a nil update). It is test-only; every field is set by
// the tests below.
type scriptedStore struct {
	find   func(id uint32) (*Category, error)
	create func(c *Category) (*Category, error)
	update func(c *Category) (*Category, error)
	del    func(id uint32) (int, bool, error)
	list   func(page, perPage int) ([]Category, int, error)
}

func (s *scriptedStore) Find(_ context.Context, id uint32) (*Category, error) {
	return s.find(id)
}

func (s *scriptedStore) Create(_ context.Context, c *Category) (*Category, error) {
	return s.create(c)
}

func (s *scriptedStore) Update(_ context.Context, c *Category) (*Category, error) {
	return s.update(c)
}

func (s *scriptedStore) DeleteMigratesChannels(_ context.Context, id uint32) (int, bool, error) {
	return s.del(id)
}

func (s *scriptedStore) List(_ context.Context, page, perPage int) ([]Category, int, error) {
	return s.list(page, perPage)
}

// TestServicePropagatesStoreErrors pins the failure-path contract that a store
// (infrastructure) error is propagated unchanged and is NOT mis-mapped to
// validation_failed (422) or not_found (404): the HTTP adapter relies on
// Code(err) == "" to surface a 500. MemoryStore never fails, so this path is
// otherwise unexercised.
func TestServicePropagatesStoreErrors(t *testing.T) {
	sentinel := errors.New("storage: write failed")
	s := &scriptedStore{
		find:   func(uint32) (*Category, error) { return nil, sentinel },
		create: func(*Category) (*Category, error) { return nil, sentinel },
		update: func(*Category) (*Category, error) { return nil, sentinel },
		del:    func(uint32) (int, bool, error) { return 0, false, sentinel },
		list:   func(int, int) ([]Category, int, error) { return nil, 0, sentinel },
	}
	svc := New(s, testSlug)
	c := ctx()

	calls := []struct {
		name string
		call func() error
	}{
		{"Detail", func() error { _, err := svc.Detail(c, 1); return err }},
		{"List", func() error { _, _, err := svc.List(c, 1, 10); return err }},
		{"Delete", func() error { _, err := svc.Delete(c, 1); return err }},
		{"Create", func() error { _, err := svc.Create(c, decode(t, `{"name":"央视"}`)); return err }},
		{"Update/Find", func() error { _, err := svc.Update(c, 1, decode(t, `{"name":"x"}`)); return err }},
	}
	for _, tc := range calls {
		if err := tc.call(); !errors.Is(err, sentinel) {
			t.Errorf("%s: err = %v, want sentinel", tc.name, err)
		} else if Code(err) != "" {
			t.Errorf("%s: Code(err) = %q, want empty (must stay 500, not 404/422)", tc.name, Code(err))
		}
	}

	// Update whose Find succeeds but whose store.Update fails still propagates
	// the store error (it reaches the Update branch after the merge step).
	s.find = func(uint32) (*Category, error) {
		return &Category{ID: 1, Name: "x", Status: 1}, nil
	}
	if _, err := svc.Update(c, 1, decode(t, `{"name":"y"}`)); !errors.Is(err, sentinel) {
		t.Errorf("Update/store: err = %v, want sentinel", err)
	} else if Code(err) != "" {
		t.Errorf("Update/store: Code(err) = %q, want empty", Code(err))
	}
}

// TestUpdateStoreReturnsNilAfterFindIsNotFound pins the lost-update failure
// path: Find succeeds but the row is gone by the time Update runs, so the
// service must surface ErrNotFound (404) rather than a silent nil result
// (v11 `lock(true)` guarantees the row exists, so a nil update is a 404).
func TestUpdateStoreReturnsNilAfterFindIsNotFound(t *testing.T) {
	s := &scriptedStore{
		find: func(uint32) (*Category, error) {
			return &Category{ID: 7, Name: "x", Status: 1}, nil
		},
		update: func(*Category) (*Category, error) { return nil, nil },
	}
	svc := New(s, testSlug)

	_, err := svc.Update(ctx(), 7, decode(t, `{"name":"y"}`))
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update = %v, want ErrNotFound", err)
	}
	if Code(err) != CodeNotFound {
		t.Fatalf("Code = %q, want %q", Code(err), CodeNotFound)
	}
}
