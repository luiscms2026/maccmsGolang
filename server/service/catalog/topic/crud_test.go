package topic

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func j(s string) json.RawMessage { return json.RawMessage(s) }

func fixedNow() time.Time { return time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC) }

func seededStore() *MemoryStore {
	recycled := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	updated := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	older := time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)
	return NewMemoryStore(
		Topic{ID: 1, Name: "alpha", En: "alpha", Status: 1, Sort: 1, Level: 1, UpdatedAt: updated},
		Topic{ID: 2, Name: "beta", En: "beta", Status: 1, Sort: 2, Level: 2, UpdatedAt: updated, RecycledAt: &recycled},
		Topic{ID: 3, Name: "gamma", En: "gamma", Status: 0, Sort: 3, Level: 3, UpdatedAt: older},
	)
}

func relationExists(table map[int32]bool) RelationExists {
	return func(_ context.Context, dstMid int8, dstID int32) (bool, error) {
		return table[dstID], nil
	}
}

func TestAssertNoUnknownKeys(t *testing.T) {
	if err := assertNoUnknownKeys(Input{"name": j(`"x"`), "relations": j(`[]`)}); err != nil {
		t.Fatalf("known keys rejected: %v", err)
	}
	for _, key := range []string{"type_id", "type_id_1", "classes"} {
		err := assertNoUnknownKeys(Input{key: j(`7`)})
		if !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("assertNoUnknownKeys(%q) err = %v, want ErrValidationFailed", key, err)
		}
		if Code(err) != CodeValidationFailed {
			t.Fatalf("Code(%q) = %q, want %q", key, Code(err), CodeValidationFailed)
		}
	}
}

func TestCreateRejectsUnknownTypeID(t *testing.T) {
	m := NewManager(NewMemoryStore(), fixedNow)
	_, err := m.Create(context.Background(), Input{"name": j(`"专题"`), "type_id": j(`7`)})
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create(type_id) err = %v, want ErrValidationFailed", err)
	}
	if Code(err) != CodeValidationFailed {
		t.Fatalf("Code() = %q, want validation_failed", Code(err))
	}
}

func TestCreateRequiresName(t *testing.T) {
	m := NewManager(NewMemoryStore(), fixedNow)
	for _, in := range []Input{
		{},                   // absent
		{"name": j(`"   "`)}, // blank after trim
	} {
		if _, err := m.Create(context.Background(), in); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("Create(%v) err = %v, want ErrValidationFailed", in, err)
		}
	}
}

func TestCreateSuccess(t *testing.T) {
	m := NewManager(NewMemoryStore(), fixedNow)
	got, err := m.Create(context.Background(), Input{
		"name":   j(`"  Hello 专题 "`),
		"en":     j(`"hello"`),
		"status": j(`0`),
		"level":  j(`9`),
		"sort":   j(`65535`),
	})
	if err != nil {
		t.Fatalf("Create err = %v", err)
	}
	if got.Name != "Hello 专题" {
		t.Fatalf("Name = %q, want trimmed %q", got.Name, "Hello 专题")
	}
	if got.Status != 0 || got.Level != 9 || got.Sort != 65535 {
		t.Fatalf("fields = status %d level %d sort %d", got.Status, got.Level, got.Sort)
	}
	if got.CreatedAt.IsZero() || got.UpdatedAt.IsZero() {
		t.Fatalf("timestamps not set: created=%v updated=%v", got.CreatedAt, got.UpdatedAt)
	}
}

func TestCreateStatusDefaultOne(t *testing.T) {
	m := NewManager(NewMemoryStore(), fixedNow)
	got, err := m.Create(context.Background(), Input{"name": j(`"x"`)})
	if err != nil {
		t.Fatalf("Create err = %v", err)
	}
	if got.Status != 1 {
		t.Fatalf("default status = %d, want 1", got.Status)
	}
}

func TestCreateMidScopeIntCoerced(t *testing.T) {
	m := NewManager(NewMemoryStore(), fixedNow)
	got, err := m.Create(context.Background(), Input{"name": j(`"x"`), "mid_scope": j(`1`)})
	if err != nil {
		t.Fatalf("Create err = %v", err)
	}
	if got.MidScope != "1" {
		t.Fatalf("MidScope = %q, want %q", got.MidScope, "1")
	}
}

func TestCreateExtendFullReplace(t *testing.T) {
	m := NewManager(NewMemoryStore(), fixedNow)
	got, err := m.Create(context.Background(), Input{
		"name":   j(`"x"`),
		"extend": j(`{"type":"动作","year":"2026"}`),
	})
	if err != nil {
		t.Fatalf("Create err = %v", err)
	}
	if got.Extend["type"] != "动作" || got.Extend["year"] != "2026" {
		t.Fatalf("Extend = %v", got.Extend)
	}
	for _, f := range []string{"area", "lang", "star", "director", "state", "version"} {
		if got.Extend[f] != "" {
			t.Fatalf("Extend[%q] = %q, want empty default", f, got.Extend[f])
		}
	}
}

func TestCreateExtendUnknownKey(t *testing.T) {
	m := NewManager(NewMemoryStore(), fixedNow)
	_, err := m.Create(context.Background(), Input{"name": j(`"x"`), "extend": j(`{"bogus":"1"}`)})
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create(extend bogus) err = %v, want ErrValidationFailed", err)
	}
}

func TestCreateFieldOutOfRange(t *testing.T) {
	m := NewManager(NewMemoryStore(), fixedNow)
	for _, in := range []Input{
		{"name": j(`"x"`), "status": j(`2`)},
		{"name": j(`"x"`), "level": j(`10`)},
		{"name": j(`"x"`), "sort": j(`65536`)},
		{"name": j(`"x"`), "score": j(`11`)},
		{"name": j(`"x"`), "hits": j(`4294967296`)},
		{"name": j(`"x"`), "up": j(`16777216`)},
		{"name": j(`"x"`), "level": j(`1.5`)},
	} {
		if _, err := m.Create(context.Background(), in); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("Create(%v) err = %v, want ErrValidationFailed", in, err)
		}
	}
}

func TestRelationsValidation(t *testing.T) {
	m := NewManager(NewMemoryStore(), fixedNow)
	base := func(relations string) Input {
		return Input{"name": j(`"x"`), "relations": j(relations)}
	}
	for _, rel := range []string{
		`[{"dst_mid":3,"dst_id":1}]`,
		`[{"dst_mid":1,"dst_id":0}]`,
		`[{"dst_mid":1}]`,
		`[{"dst_mid":1,"dst_id":1,"x":2}]`,
		`[{"dst_mid":"1","dst_id":1}]`,
		`"not-a-list"`,
		`[{"dst_mid":1,"dst_id":1.5}]`,
	} {
		if _, err := m.Create(context.Background(), base(rel)); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("Create(relations=%s) err = %v, want ErrValidationFailed", rel, err)
		}
	}
}

func TestRelationsTooMany(t *testing.T) {
	m := NewManager(NewMemoryStore(), fixedNow)
	items := make([]byte, 0, maxRelations*20)
	items = append(items, '[')
	for i := 0; i < maxRelations+1; i++ {
		if i > 0 {
			items = append(items, ',')
		}
		items = append(items, `{"dst_mid":1,"dst_id":1}`...)
	}
	items = append(items, ']')
	_, err := m.Create(context.Background(), Input{"name": j(`"x"`), "relations": json.RawMessage(items)})
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create(too many relations) err = %v, want ErrValidationFailed", err)
	}
}

func TestRelationsExistenceHook(t *testing.T) {
	exists := relationExists(map[int32]bool{5: true, 10: true})
	m := NewManagerWithExists(NewMemoryStore(), fixedNow, exists)

	// Negative: dst_id does not hit vod/art.
	_, err := m.Create(context.Background(), Input{"name": j(`"x"`), "relations": j(`[{"dst_mid":1,"dst_id":999}]`)})
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create(nonexistent dst_id) err = %v, want ErrValidationFailed", err)
	}

	// Positive + dedup: duplicate (1,5) collapses to one relation.
	got, err := m.Create(context.Background(), Input{
		"name":      j(`"x"`),
		"relations": j(`[{"dst_mid":1,"dst_id":5},{"dst_mid":1,"dst_id":5},{"dst_mid":2,"dst_id":10}]`),
	})
	if err != nil {
		t.Fatalf("Create err = %v", err)
	}
	if len(got.Relations) != 2 {
		t.Fatalf("Relations = %v, want 2 after dedup", got.Relations)
	}
	if got.Relations[0] != (RelationRef{DstMid: 1, DstID: 5}) || got.Relations[1] != (RelationRef{DstMid: 2, DstID: 10}) {
		t.Fatalf("Relations order = %v", got.Relations)
	}
}

func TestListExcludesRecycled(t *testing.T) {
	m := NewManager(seededStore(), fixedNow)
	got, err := m.List(context.Background(), Filter{}, 1, 20)
	if err != nil {
		t.Fatalf("List err = %v", err)
	}
	for _, it := range got.Items {
		if it.RecycledAt != nil {
			t.Fatalf("List must not contain recycled topic %d", it.ID)
		}
	}
	// Seed: 3 topics, id=2 recycled → 2 visible rows.
	if got.Total != 2 || len(got.Items) != 2 {
		t.Fatalf("List = total %d items %d, want 2/2", got.Total, len(got.Items))
	}
}

func TestListRecycledOnly(t *testing.T) {
	m := NewManager(seededStore(), fixedNow)
	got, err := m.List(context.Background(), Filter{Recycle: true}, 1, 20)
	if err != nil {
		t.Fatalf("List err = %v", err)
	}
	if got.Total != 1 || len(got.Items) != 1 || got.Items[0].ID != 2 {
		t.Fatalf("List(Recycle) = %+v, want only topic 2", got.Items)
	}
}

func TestListStatusFilterAndOrder(t *testing.T) {
	m := NewManager(seededStore(), fixedNow)
	status := int8(1)
	got, err := m.List(context.Background(), Filter{Status: &status}, 1, 20)
	if err != nil {
		t.Fatalf("List err = %v", err)
	}
	if got.Total != 1 || got.Items[0].ID != 1 {
		t.Fatalf("List(status=1) = %+v, want only topic 1 (topic 3 is status 0)", got.Items)
	}

	wd, err := m.List(context.Background(), Filter{Wd: "gamm"}, 1, 20)
	if err != nil {
		t.Fatalf("List(wd) err = %v", err)
	}
	if wd.Total != 1 || wd.Items[0].ID != 3 {
		t.Fatalf("List(wd=gamm) = %+v, want topic 3", wd.Items)
	}
}

func TestDetailReturnsSortedRelations(t *testing.T) {
	store := NewMemoryStore(Topic{ID: 7, Name: "x", UpdatedAt: fixedNow()})
	// Seed relations with out-of-order Sort; Detail must sort via SortRelations.
	store.SeedRelations(7,
		Relation{DstMid: 2, DstID: 10, Sort: 2},
		Relation{DstMid: 1, DstID: 5, Sort: 0},
		Relation{DstMid: 2, DstID: 11, Sort: 1},
	)
	m := NewManager(store, fixedNow)
	got, err := m.Detail(context.Background(), 7)
	if err != nil {
		t.Fatalf("Detail err = %v", err)
	}
	want := []RelationRef{{DstMid: 1, DstID: 5}, {DstMid: 2, DstID: 11}, {DstMid: 2, DstID: 10}}
	if len(got.Relations) != 3 || got.Relations[0] != want[0] || got.Relations[1] != want[1] || got.Relations[2] != want[2] {
		t.Fatalf("Detail relations = %v, want %v", got.Relations, want)
	}
}

func TestDetailNotFound(t *testing.T) {
	m := NewManager(NewMemoryStore(), fixedNow)
	if _, err := m.Detail(context.Background(), 99); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Detail(99) err = %v, want ErrNotFound", err)
	}
}

func TestUpdatePreservesRelations(t *testing.T) {
	exists := relationExists(map[int32]bool{5: true, 10: true})
	store := NewMemoryStore()
	m := NewManagerWithExists(store, fixedNow, exists)
	ctx := context.Background()

	created, err := m.Create(ctx, Input{
		"name":      j(`"专题A"`),
		"relations": j(`[{"dst_mid":1,"dst_id":5},{"dst_mid":2,"dst_id":10}]`),
	})
	if err != nil {
		t.Fatalf("Create err = %v", err)
	}

	// Update the name, carrying the same relations back (GET→PUT round trip).
	updated, err := m.Update(ctx, created.ID, Input{
		"name":      j(`"专题B"`),
		"relations": j(`[{"dst_mid":1,"dst_id":5},{"dst_mid":2,"dst_id":10}]`),
	})
	if err != nil {
		t.Fatalf("Update err = %v", err)
	}
	if updated.Name != "专题B" {
		t.Fatalf("updated name = %q", updated.Name)
	}

	// Reuse the content_relation read to confirm the relations were not lost.
	got, err := m.Detail(ctx, created.ID)
	if err != nil {
		t.Fatalf("Detail after update err = %v", err)
	}
	want := []RelationRef{{DstMid: 1, DstID: 5}, {DstMid: 2, DstID: 10}}
	if len(got.Relations) != 2 || got.Relations[0] != want[0] || got.Relations[1] != want[1] {
		t.Fatalf("relations lost on update: %v, want %v", got.Relations, want)
	}
}

func TestUpdateAbsentRelationsClears(t *testing.T) {
	// v11 full-replace: an update without a relations key clears the topic's
	// relations (TopicService::save writes an empty list).
	exists := relationExists(map[int32]bool{5: true})
	store := NewMemoryStore()
	m := NewManagerWithExists(store, fixedNow, exists)
	ctx := context.Background()

	created, err := m.Create(ctx, Input{"name": j(`"x"`), "relations": j(`[{"dst_mid":1,"dst_id":5}]`)})
	if err != nil {
		t.Fatalf("Create err = %v", err)
	}
	if _, err := m.Update(ctx, created.ID, Input{"name": j(`"y"`)}); err != nil {
		t.Fatalf("Update err = %v", err)
	}
	got, err := m.Detail(ctx, created.ID)
	if err != nil {
		t.Fatalf("Detail err = %v", err)
	}
	if len(got.Relations) != 0 {
		t.Fatalf("relations after absent-key update = %v, want empty (full replace)", got.Relations)
	}
}

func TestUpdateNotFound(t *testing.T) {
	m := NewManager(NewMemoryStore(), fixedNow)
	if _, err := m.Update(context.Background(), 99, Input{"name": j(`"x"`)}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update(99) err = %v, want ErrNotFound", err)
	}
}

func TestUpdateRecycledRowNotFound(t *testing.T) {
	m := NewManager(seededStore(), fixedNow)
	if _, err := m.Update(context.Background(), 2, Input{"name": j(`"x"`)}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update(recycled 2) err = %v, want ErrNotFound", err)
	}
}

func TestUpdateMergesAbsentFields(t *testing.T) {
	m := NewManager(seededStore(), fixedNow)
	got, err := m.Update(context.Background(), 1, Input{"name": j(`"renamed"`)})
	if err != nil {
		t.Fatalf("Update err = %v", err)
	}
	if got.Name != "renamed" {
		t.Fatalf("name = %q", got.Name)
	}
	if got.En != "alpha" || got.Sort != 1 || got.Level != 1 {
		t.Fatalf("absent fields overwritten: en=%q sort=%d level=%d", got.En, got.Sort, got.Level)
	}
}

func TestCodeUnknown(t *testing.T) {
	if Code(errors.New("random")) != "" {
		t.Fatalf("Code(random) = %q, want empty", Code(errors.New("random")))
	}
}

// TestD03 is the topic-slice acceptance umbrella. It wires the four v11 admin
// endpoints this slice backs (reference/raw/trace.tsv): V19984 (list), V20047
// (create), V20180 (detail), V20211 (update). The HTTP routing, bearerAuth and
// shared envelope that turn these into the full 200/401/403/404/422 contract
// are the integrator's job; here the service-level success and failure branches
// are exercised so `-run '^TestD03$'` is never an empty run.
func TestD03(t *testing.T) {
	t.Run("V19984", func(t *testing.T) {
		t.Run("list_excludes_recycled_rows", testTopicListV19984)
	})
	t.Run("V20047", func(t *testing.T) {
		t.Run("create_nonexistent_type_id_422", testTopicCreateV20047)
	})
	t.Run("V20180", func(t *testing.T) {
		t.Run("detail_relations_ordered", testTopicDetailV20180)
	})
	t.Run("V20211", func(t *testing.T) {
		t.Run("update_relations_not_lost", testTopicUpdateV20211)
	})
}

func testTopicListV19984(t *testing.T) {
	m := NewManager(seededStore(), fixedNow)
	got, err := m.List(context.Background(), Filter{}, 1, 20)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	for _, it := range got.Items {
		if it.RecycledAt != nil {
			t.Fatalf("List must not contain recycled topic %d", it.ID)
		}
	}
	if got.Total != 2 || len(got.Items) != 2 {
		t.Fatalf("List = total %d items %d, want 2/2", got.Total, len(got.Items))
	}
}

func testTopicCreateV20047(t *testing.T) {
	m := NewManager(NewMemoryStore(), fixedNow)
	ctx := context.Background()

	// Negative: topic has no type_id; submitting one is an unknown key → 422.
	_, err := m.Create(ctx, Input{"name": j(`"x"`), "type_id": j(`7`)})
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create(type_id) err = %v, want ErrValidationFailed", err)
	}
	if Code(err) != CodeValidationFailed {
		t.Fatalf("Code() = %q, want %q", Code(err), CodeValidationFailed)
	}

	// Positive: a valid create persists with default status=1.
	got, err := m.Create(ctx, Input{"name": j(`" 专题 "`)})
	if err != nil {
		t.Fatalf("Create(valid) err = %v", err)
	}
	if got.Name != "专题" || got.Status != 1 {
		t.Fatalf("Create(valid) = name %q status %d", got.Name, got.Status)
	}
}

func testTopicDetailV20180(t *testing.T) {
	store := NewMemoryStore(Topic{ID: 7, Name: "x", UpdatedAt: fixedNow()})
	store.SeedRelations(7,
		Relation{DstMid: 2, DstID: 10, Sort: 1},
		Relation{DstMid: 1, DstID: 5, Sort: 0},
	)
	m := NewManager(store, fixedNow)
	ctx := context.Background()

	got, err := m.Detail(ctx, 7)
	if err != nil {
		t.Fatalf("Detail(7) err = %v", err)
	}
	if got.Name != "x" {
		t.Fatalf("Detail name = %q", got.Name)
	}
	want := []RelationRef{{DstMid: 1, DstID: 5}, {DstMid: 2, DstID: 10}}
	if len(got.Relations) != 2 || got.Relations[0] != want[0] || got.Relations[1] != want[1] {
		t.Fatalf("Detail relations = %v, want %v (sorted)", got.Relations, want)
	}

	// Negative: missing id → not_found.
	if _, err := m.Detail(ctx, 99); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Detail(99) err = %v, want ErrNotFound", err)
	}
}

func testTopicUpdateV20211(t *testing.T) {
	exists := relationExists(map[int32]bool{5: true, 10: true})
	m := NewManagerWithExists(NewMemoryStore(), fixedNow, exists)
	ctx := context.Background()

	created, err := m.Create(ctx, Input{
		"name":      j(`"专题A"`),
		"relations": j(`[{"dst_mid":1,"dst_id":5},{"dst_mid":2,"dst_id":10}]`),
	})
	if err != nil {
		t.Fatalf("Create err = %v", err)
	}

	updated, err := m.Update(ctx, created.ID, Input{
		"name":      j(`"专题B"`),
		"relations": j(`[{"dst_mid":1,"dst_id":5},{"dst_mid":2,"dst_id":10}]`),
	})
	if err != nil {
		t.Fatalf("Update err = %v", err)
	}
	if updated.Name != "专题B" {
		t.Fatalf("updated name = %q", updated.Name)
	}

	// Reuse the content_relation read to verify relations were not lost.
	got, err := m.Detail(ctx, created.ID)
	if err != nil {
		t.Fatalf("Detail after update err = %v", err)
	}
	want := []RelationRef{{DstMid: 1, DstID: 5}, {DstMid: 2, DstID: 10}}
	if len(got.Relations) != 2 || got.Relations[0] != want[0] || got.Relations[1] != want[1] {
		t.Fatalf("relations lost on update: %v, want %v", got.Relations, want)
	}
}
