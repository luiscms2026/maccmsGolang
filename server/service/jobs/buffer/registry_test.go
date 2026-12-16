package buffer

import (
	"context"
	"errors"
	"testing"

	"gorm.io/gorm"
)

// noopFlusher is a Flusher whose Name/upsert are inert, for registry tests.
type noopFlusher struct{ name string }

func (n noopFlusher) Name() string { return n.name }
func (n noopFlusher) UpsertChunk(context.Context, *gorm.DB, map[string]map[string]uint32) error {
	return nil
}

func TestRegistryNamesAndLookup(t *testing.T) {
	r := NewRegistry([]Entry{
		{Name: "vod_hits", Fields: []string{"hits"}, Flusher: noopFlusher{"vod_hits"}},
		{Name: "live_hits", Fields: []string{"hits"}, Flusher: noopFlusher{"live_hits"}},
	})

	names := r.Names()
	if len(names) != 2 || names[0] != "vod_hits" || names[1] != "live_hits" {
		t.Fatalf("Names() = %v, want [vod_hits live_hits]", names)
	}
	if err := r.AssertKnown("vod_hits"); err != nil {
		t.Fatalf("AssertKnown(vod_hits) = %v, want nil", err)
	}
	if err := r.AssertKnown("nope"); !errors.Is(err, ErrUnknownName) {
		t.Fatalf("AssertKnown(nope) = %v, want ErrUnknownName", err)
	}
	if err := r.AssertKnownField("vod_hits", "hits"); err != nil {
		t.Fatalf("AssertKnownField(vod_hits, hits) = %v, want nil", err)
	}
	if err := r.AssertKnownField("vod_hits", "up"); !errors.Is(err, ErrUnknownField) {
		t.Fatalf("AssertKnownField(vod_hits, up) = %v, want ErrUnknownField", err)
	}

	f, err := r.Flusher("live_hits")
	if err != nil {
		t.Fatalf("Flusher(live_hits) = %v", err)
	}
	if f.Name() != "live_hits" {
		t.Fatalf("flusher name = %q, want live_hits", f.Name())
	}
}

func TestRegistryFirstOccurrenceWins(t *testing.T) {
	r := NewRegistry([]Entry{
		{Name: "dup", Fields: []string{"a"}, Flusher: noopFlusher{"first"}},
		{Name: "dup", Fields: []string{"b"}, Flusher: noopFlusher{"second"}},
	})
	if len(r.Names()) != 1 {
		t.Fatalf("Names() = %v, want single entry", r.Names())
	}
	f, _ := r.Flusher("dup")
	if f.Name() != "first" {
		t.Fatalf("flusher = %q, want first (first occurrence wins)", f.Name())
	}
}
