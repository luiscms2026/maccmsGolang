package tree

import (
	"context"
	"errors"
	"testing"
)

func ctx() context.Context { return context.Background() }

// typ builds a synthetic type row with sane defaults for the read-model tests.
func typ(id int32, name, en string, mid int8, pid int32, sort int16) Type {
	return Type{ID: id, Name: name, En: en, Mid: mid, Pid: pid, Sort: sort, Status: 1}
}

// item builds a synthetic content row with sane defaults.
func item(id, typeID, typeID1 int32, name, en string) ContentItem {
	return ContentItem{ID: id, TypeID: typeID, TypeID1: typeID1, Name: name, En: en, Status: 1}
}

func midPtr(m int8) *int8 { return &m }

func TestTreeTwoLevelWithContentCounts(t *testing.T) {
	// Two-level taxonomy: a vod parent with a child, an art parent with a child,
	// and an empty vod category. Synthetic values only.
	store := NewMemoryStore(
		typ(1, "剧集", "ju", MIDVod, 0, 0),           // P: vod top-level
		typ(2, "动作片", "dongzuopian", MIDVod, 1, 0), // C: vod child of P
		typ(3, "文章", "wenzhang", MIDArt, 0, 0),     // A: art top-level
		typ(4, "杂谈", "zatan", MIDArt, 3, 0),        // AC: art child of A
		typ(5, "空分类", "kong", MIDVod, 0, 0),        // E: empty vod top-level
	)
	// Content under C (type_id=2, type_id_1=1 rolls up to P), directly under P,
	// and under AC (type_id=4, type_id_1=3 rolls up to A).
	store.SeedContent(MIDVod, item(10, 2, 1, "vod-under-child", "v1"))
	store.SeedContent(MIDVod, item(11, 1, 0, "vod-under-parent", "v2"))
	store.SeedContent(MIDArt, item(20, 4, 3, "art-under-child", "a1"))

	svc := New(store)

	got, err := svc.Tree(ctx(), nil)
	if err != nil {
		t.Fatalf("Tree(nil) error = %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("Tree(nil) returned %d top-level nodes, want 3: %+v", len(got), got)
	}

	// Top-level order is sort ASC, id ASC.
	p := got[0]
	if p.ID != 1 || p.Cc != 2 {
		t.Fatalf("P = (id=%d, cc=%d), want (id=1, cc=2)", p.ID, p.Cc)
	}
	if len(p.Children) != 1 {
		t.Fatalf("P children = %d, want 1", len(p.Children))
	}
	if c := p.Children[0]; c.ID != 2 || c.Cc != 1 || c.Name != "动作片" {
		t.Fatalf("P child = (id=%d, cc=%d, name=%q), want (id=2, cc=1, 动作片)", c.ID, c.Cc, c.Name)
	}
	if p.Children[0].Children != nil {
		t.Fatalf("child should carry no grandchildren, got %+v", p.Children[0].Children)
	}

	a := got[1]
	if a.ID != 3 || a.Cc != 1 {
		t.Fatalf("A = (id=%d, cc=%d), want (id=3, cc=1)", a.ID, a.Cc)
	}
	if len(a.Children) != 1 || a.Children[0].ID != 4 || a.Children[0].Cc != 1 {
		t.Fatalf("A children = %+v, want one child (id=4, cc=1)", a.Children)
	}

	e := got[2]
	if e.ID != 5 || e.Cc != 0 {
		t.Fatalf("empty E = (id=%d, cc=%d), want (id=5, cc=0)", e.ID, e.Cc)
	}
	if len(e.Children) != 0 {
		t.Fatalf("empty E children = %d, want 0", len(e.Children))
	}
}

func TestTreeMidFilterAndInvalidMid(t *testing.T) {
	store := NewMemoryStore(
		typ(1, "剧集", "ju", MIDVod, 0, 0),
		typ(2, "文章", "wenzhang", MIDArt, 0, 0),
	)
	svc := New(store)

	got, err := svc.Tree(ctx(), midPtr(MIDVod))
	if err != nil {
		t.Fatalf("Tree(vod) error = %v", err)
	}
	if len(got) != 1 || got[0].ID != 1 {
		t.Fatalf("Tree(vod) = %+v, want only id=1", got)
	}

	got, err = svc.Tree(ctx(), midPtr(MIDArt))
	if err != nil {
		t.Fatalf("Tree(art) error = %v", err)
	}
	if len(got) != 1 || got[0].ID != 2 {
		t.Fatalf("Tree(art) = %+v, want only id=2", got)
	}

	if _, err := svc.Tree(ctx(), midPtr(99)); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Tree(mid=99) error = %v, want ErrValidationFailed", err)
	}
	if Code(ErrValidationFailed) != CodeValidationFailed {
		t.Fatalf("Code(ErrValidationFailed) = %q", Code(ErrValidationFailed))
	}
}

func TestContentListPerMidAndPagination(t *testing.T) {
	store := NewMemoryStore()
	// Five vod rows and two art rows sharing type_id=2: the mid parameter must
	// keep them apart.
	for _, id := range []int32{1, 2, 3, 4, 5} {
		store.SeedContent(MIDVod, item(id, 2, 0, "vod", "v"))
	}
	store.SeedContent(MIDArt, item(100, 2, 0, "art-a", "aa"))
	store.SeedContent(MIDArt, item(101, 2, 0, "art-b", "ab"))
	// A vod row under a different type_id must not leak in.
	store.SeedContent(MIDVod, item(200, 3, 0, "other", "o"))

	svc := New(store)

	// art list returns only art rows, no vod mixing.
	art, err := svc.ContentList(ctx(), 2, MIDArt, ContentListQuery{})
	if err != nil {
		t.Fatalf("ContentList(art) error = %v", err)
	}
	if art.Total != 2 || len(art.Items) != 2 {
		t.Fatalf("ContentList(art) = (total=%d, items=%d), want (2,2)", art.Total, len(art.Items))
	}
	for _, it := range art.Items {
		if it.ID != 100 && it.ID != 101 {
			t.Fatalf("ContentList(art) leaked non-art item id=%d", it.ID)
		}
	}

	// vod list returns all five rows in id order, default page.
	vod, err := svc.ContentList(ctx(), 2, MIDVod, ContentListQuery{})
	if err != nil {
		t.Fatalf("ContentList(vod) error = %v", err)
	}
	if vod.Total != 5 || len(vod.Items) != 5 {
		t.Fatalf("ContentList(vod) = (total=%d, items=%d), want (5,5)", vod.Total, len(vod.Items))
	}
	if vod.Page != 1 || vod.PerPage != DefaultPerPage {
		t.Fatalf("ContentList(vod) default pagination = (%d,%d), want (1,%d)", vod.Page, vod.PerPage, DefaultPerPage)
	}

	// Second page of size 2: items id 3,4, still total 5.
	page2, err := svc.ContentList(ctx(), 2, MIDVod, ContentListQuery{Page: 2, PerPage: 2})
	if err != nil {
		t.Fatalf("ContentList(vod page2) error = %v", err)
	}
	if page2.Total != 5 || len(page2.Items) != 2 {
		t.Fatalf("ContentList(vod page2) = (total=%d, items=%d), want (5,2)", page2.Total, len(page2.Items))
	}
	if page2.Items[0].ID != 3 || page2.Items[1].ID != 4 {
		t.Fatalf("ContentList(vod page2) ids = %d,%d, want 3,4", page2.Items[0].ID, page2.Items[1].ID)
	}

	// Unknown type_id returns an empty list, not an error.
	none, err := svc.ContentList(ctx(), 999, MIDVod, ContentListQuery{})
	if err != nil {
		t.Fatalf("ContentList(unknown type) error = %v", err)
	}
	if none.Total != 0 || len(none.Items) != 0 {
		t.Fatalf("ContentList(unknown type) = %+v, want empty", none)
	}

	// topic(3) has no content table: nil result, no error (v11 `default => null`).
	if got, err := svc.ContentList(ctx(), 2, MIDTopic, ContentListQuery{}); err != nil || got != nil {
		t.Fatalf("ContentList(topic) = (%v, %v), want (nil, nil)", got, err)
	}

	// Non-positive type_id is validation_failed.
	if _, err := svc.ContentList(ctx(), 0, MIDVod, ContentListQuery{}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("ContentList(typeID=0) error = %v, want ErrValidationFailed", err)
	}
}

func TestDetailAndParentOptions(t *testing.T) {
	store := NewMemoryStore(
		typ(1, "剧集", "ju", MIDVod, 0, 5),
		typ(2, "电影", "dianying", MIDVod, 0, 0),
		typ(3, "动作片", "dongzuopian", MIDVod, 1, 0),
		typ(4, "文章", "wenzhang", MIDArt, 0, 0),
	)
	svc := New(store)

	d, err := svc.Detail(ctx(), 1)
	if err != nil {
		t.Fatalf("Detail(1) error = %v", err)
	}
	if d.ID != 1 || d.Name != "剧集" || d.En != "ju" || d.Mid != MIDVod {
		t.Fatalf("Detail(1) = %+v, want id=1 剧集 ju mid=1", d.Type)
	}
	// Same-mid top-level candidates excluding self: id=2 (sorted by sort,id;
	// id=2 has sort 0 so it comes before the self which has sort 5).
	if len(d.ParentOptions) != 1 || d.ParentOptions[0].ID != 2 || d.ParentOptions[0].En != "dianying" {
		t.Fatalf("Detail(1) parent options = %+v, want [id=2 dianying]", d.ParentOptions)
	}

	if _, err := svc.Detail(ctx(), 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Detail(999) error = %v, want ErrNotFound", err)
	}
	if Code(ErrNotFound) != CodeNotFound {
		t.Fatalf("Code(ErrNotFound) = %q", Code(ErrNotFound))
	}
}

// errStore decorates a Store and fails one method with a fixed error. It is
// the fault-injection boundary for proving the service surfaces persistence
// failures instead of swallowing them into an empty result (which would be a
// silent "empty run" on a DB outage).
type errStore struct {
	Store
	err    error
	method string
}

func (e *errStore) ContentCounts(ctx context.Context) ([]ContentCount, error) {
	if e.method == "ContentCounts" {
		return nil, e.err
	}
	return e.Store.ContentCounts(ctx)
}

func (e *errStore) ListContent(ctx context.Context, mid int8, typeID int32, page, perPage int) ([]ContentItem, int64, error) {
	if e.method == "ListContent" {
		return nil, 0, e.err
	}
	return e.Store.ListContent(ctx, mid, typeID, page, perPage)
}

func TestTreeSurfacesCountFailure(t *testing.T) {
	base := NewMemoryStore(typ(1, "剧集", "ju", MIDVod, 0, 0))
	boom := errors.New("count store failure")
	svc := New(&errStore{Store: base, err: boom, method: "ContentCounts"})
	if _, err := svc.Tree(ctx(), nil); !errors.Is(err, boom) {
		t.Fatalf("Tree error = %v, want the injected store failure", err)
	}
}

func TestContentListSurfacesStoreFailure(t *testing.T) {
	base := NewMemoryStore()
	boom := errors.New("list store failure")
	svc := New(&errStore{Store: base, err: boom, method: "ListContent"})
	if _, err := svc.ContentList(ctx(), 1, MIDVod, ContentListQuery{}); !errors.Is(err, boom) {
		t.Fatalf("ContentList error = %v, want the injected store failure", err)
	}
}

func TestSortTypes(t *testing.T) {
	rows := []Type{
		typ(2, "", "", 0, 0, 0),
		typ(1, "", "", 0, 0, 0),
		typ(3, "", "", 0, 0, -1),
	}
	SortTypes(rows)
	want := []int32{3, 1, 2}
	for i, id := range want {
		if rows[i].ID != id {
			t.Fatalf("SortTypes order[%d] = %d, want %d (%v)", i, rows[i].ID, id, rows)
		}
	}
}
