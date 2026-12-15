package topic

import (
	"context"
	"reflect"
	"testing"
	"time"
)

func TestSortRelations(t *testing.T) {
	rels := []Relation{
		{ID: 3, DstMid: MIDVod, DstID: 3, Sort: 2},
		{ID: 1, DstMid: MIDVod, DstID: 1, Sort: 0},
		{ID: 4, DstMid: MIDArt, DstID: 4, Sort: 2}, // equal sort, higher id
		{ID: 2, DstMid: MIDArt, DstID: 2, Sort: 1},
	}
	SortRelations(rels)

	got := make([]int64, len(rels))
	for i, r := range rels {
		got[i] = r.ID
	}
	want := []int64{1, 2, 3, 4}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SortRelations order = %v, want %v", got, want)
	}
}

func TestExactRelatedOrderPreservedAndInvisibleDropped(t *testing.T) {
	at := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)

	rels := []Relation{
		{ID: 1, DstMid: MIDVod, DstID: 1, Sort: 0},
		{ID: 2, DstMid: MIDVod, DstID: 2, Sort: 1}, // invisible -> dropped
		{ID: 3, DstMid: MIDArt, DstID: 10, Sort: 2},
		{ID: 4, DstMid: MIDVod, DstID: 0, Sort: 3}, // name item -> dropped
		{ID: 5, DstMid: MIDArt, DstID: 11, Sort: 4},
	}

	visible := map[contentKey]RelatedItem{
		{mid: MIDVod, id: 1}:  {Mid: MIDVod, ID: 1, Name: "vod1", UpdatedAt: at},
		{mid: MIDArt, id: 10}: {Mid: MIDArt, ID: 10, Name: "art10", UpdatedAt: at},
		{mid: MIDArt, id: 11}: {Mid: MIDArt, ID: 11, Name: "art11", UpdatedAt: at},
	}

	got := ExactRelated(rels, func(mid int8, id int32) (RelatedItem, bool) {
		it, ok := visible[contentKey{mid: mid, id: id}]
		return it, ok
	})

	want := []RelatedItem{
		{Mid: MIDVod, ID: 1, Name: "vod1", UpdatedAt: at},
		{Mid: MIDArt, ID: 10, Name: "art10", UpdatedAt: at},
		{Mid: MIDArt, ID: 11, Name: "art11", UpdatedAt: at},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ExactRelated() = %#v, want %#v", got, want)
	}
}

func TestDisabledTypeIDs(t *testing.T) {
	t.Run("single level propagation", func(t *testing.T) {
		types := []TypeRow{
			{ID: 1, Parent: 0, Status: 1},   // enabled root
			{ID: 2, Parent: 1, Status: 1},   // enabled child
			{ID: 3, Parent: 2, Status: 1},   // enabled grandchild
			{ID: 10, Parent: 0, Status: 0},  // disabled root
			{ID: 11, Parent: 10, Status: 1}, // child of disabled -> disabled
			{ID: 12, Parent: 11, Status: 1}, // grandchild of disabled, parent enabled -> visible
		}
		got := DisabledTypeIDs(types)
		want := []int16{10, 11}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("DisabledTypeIDs() = %v, want %v", got, want)
		}
	})

	t.Run("empty", func(t *testing.T) {
		if got := DisabledTypeIDs(nil); got != nil && len(got) != 0 {
			t.Fatalf("DisabledTypeIDs(nil) = %v, want empty", got)
		}
	})

	t.Run("all enabled", func(t *testing.T) {
		types := []TypeRow{{ID: 1, Parent: 0, Status: 1}, {ID: 2, Parent: 1, Status: 1}}
		if got := DisabledTypeIDs(types); len(got) != 0 {
			t.Fatalf("DisabledTypeIDs() = %v, want empty", got)
		}
	})
}

func TestIsContentVisible(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	disabled := map[int16]struct{}{50: {}}

	cases := []struct {
		name string
		row  ContentRow
		want bool
	}{
		{"visible", ContentRow{Mid: MIDVod, ID: 1, Status: 1, TypeID: 1, UpdatedAt: at}, true},
		{"status disabled", ContentRow{Mid: MIDVod, ID: 2, Status: 0, TypeID: 1, UpdatedAt: at}, false},
		{"recycled", ContentRow{Mid: MIDVod, ID: 3, Status: 1, TypeID: 1, RecycledAt: &at, UpdatedAt: at}, false},
		{"under disabled type", ContentRow{Mid: MIDArt, ID: 4, Status: 1, TypeID: 50, UpdatedAt: at}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := IsContentVisible(c.row, disabled); got != c.want {
				t.Fatalf("IsContentVisible(%+v) = %v, want %v", c.row, got, c.want)
			}
		})
	}
}

// memRepo is an in-memory Repository for tests. It returns relations in the
// order they were stored so TestServiceRelated can exercise Service ordering.
type memRepo struct {
	rels     map[int32][]Relation
	disabled []int16
	contents map[int8]map[int32]ContentRow
}

func (m *memRepo) Relations(_ context.Context, topicID int32) ([]Relation, error) {
	return append([]Relation(nil), m.rels[topicID]...), nil
}

func (m *memRepo) DisabledTypeIDs(context.Context) ([]int16, error) {
	return append([]int16(nil), m.disabled...), nil
}

func (m *memRepo) ContentByIDs(_ context.Context, mid int8, ids []int32) ([]ContentRow, error) {
	rows := []ContentRow{}
	for _, id := range ids {
		if c, ok := m.contents[mid][id]; ok {
			rows = append(rows, c)
		}
	}
	return rows, nil
}

func TestServiceRelated(t *testing.T) {
	recycledAt := time.Date(2025, 12, 1, 0, 0, 0, 0, time.UTC)
	updatedAt := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)

	repo := &memRepo{
		disabled: []int16{50}, // type 50 disabled
		rels: map[int32][]Relation{
			7: {
				{ID: 103, DstMid: MIDVod, DstID: 3, Sort: 3}, // status 0 -> dropped
				{ID: 100, DstMid: MIDVod, DstID: 1, Sort: 0},
				{ID: 102, DstMid: MIDArt, DstID: 10, Sort: 2},
				{ID: 104, DstMid: MIDArt, DstID: 11, Sort: 4}, // under disabled type -> dropped
				{ID: 101, DstMid: MIDVod, DstID: 2, Sort: 1},  // recycled -> dropped
				{ID: 105, DstMid: MIDVod, DstID: 0, Sort: 5},  // name item -> dropped
				{ID: 106, DstMid: MIDArt, DstID: 12, Sort: 6},
			},
		},
		contents: map[int8]map[int32]ContentRow{
			MIDVod: {
				1: {Mid: MIDVod, ID: 1, Status: 1, TypeID: 1, Name: "vod1", UpdatedAt: updatedAt},
				2: {Mid: MIDVod, ID: 2, Status: 1, TypeID: 1, RecycledAt: &recycledAt, Name: "vod2", UpdatedAt: updatedAt},
				3: {Mid: MIDVod, ID: 3, Status: 0, TypeID: 1, Name: "vod3", UpdatedAt: updatedAt},
			},
			MIDArt: {
				10: {Mid: MIDArt, ID: 10, Status: 1, TypeID: 2, Name: "art10", UpdatedAt: updatedAt},
				11: {Mid: MIDArt, ID: 11, Status: 1, TypeID: 50, Name: "art11", UpdatedAt: updatedAt},
				12: {Mid: MIDArt, ID: 12, Status: 1, TypeID: 3, Name: "art12", UpdatedAt: updatedAt},
			},
		},
	}

	got, err := New(repo).Related(context.Background(), 7)
	if err != nil {
		t.Fatalf("Related() error = %v", err)
	}

	want := []RelatedItem{
		{Mid: MIDVod, ID: 1, Name: "vod1", UpdatedAt: updatedAt},
		{Mid: MIDArt, ID: 10, Name: "art10", UpdatedAt: updatedAt},
		{Mid: MIDArt, ID: 12, Name: "art12", UpdatedAt: updatedAt},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Related() = %#v, want %#v", got, want)
	}
}

func TestServiceRelatedEmpty(t *testing.T) {
	repo := &memRepo{
		rels:     map[int32][]Relation{},
		contents: map[int8]map[int32]ContentRow{},
	}
	got, err := New(repo).Related(context.Background(), 99)
	if err != nil {
		t.Fatalf("Related() error = %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("Related() = %#v, want empty", got)
	}
}
