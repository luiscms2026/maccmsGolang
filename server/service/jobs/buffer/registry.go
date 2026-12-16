package buffer

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"
)

// Flusher applies one drained chunk (member => field => delta) to the business
// table within tx — the caller's transaction that also inserts the
// buffer_flush_log row, so the business write and the ledger row commit
// atomically. This is the Go equivalent of v11 FlusherInterface::upsertChunk,
// except the transaction is passed in explicitly (v11 reaches the same
// connection via Db::connect() inside Db::transaction).
//
// rows maps member => field => increment; a field absent from a member means
// "no change this chunk" (not "zero"), exactly as v11 documents. A Flusher must
// never insert a member whose business row no longer exists (v11 UPDATE ... JOIN
// semantics) and must be idempotent per chunk (the buffer_flush_log unique key
// is the backstop).
type Flusher interface {
	// Name returns the buffer name this flusher is registered under.
	Name() string
	// UpsertChunk persists the chunk's member increments atomically via tx.
	UpsertChunk(ctx context.Context, tx *gorm.DB, rows map[string]map[string]uint32) error
}

// Entry is one registered buffer: its name, its accumulation fields, and the
// Flusher that writes a chunk of those fields into the business table.
type Entry struct {
	Name    string
	Fields  []string
	Flusher Flusher
}

// Sentinel errors for unregistered names/fields, mirroring v11
// BufferRegistry::assertKnown / assertKnownField (InvalidArgumentException:
// "未登记的缓冲名/字段"). Commands and queue jobs treat these as coding errors
// and refuse to proceed — never dynamic name/field splicing.
var (
	ErrUnknownName  = errors.New("buffer: unregistered buffer name")
	ErrUnknownField = errors.New("buffer: unregistered buffer field")
)

// Registry is the explicit, immutable buffer registry (v11 BufferRegistry over
// config/buffer.php). It only admits names/fields that appear in the hand-built
// list; it never scans directories or builds class names from config.
type Registry struct {
	entries []Entry
	index   map[string]int
}

// NewRegistry builds a Registry from entries. The first occurrence of a name
// wins; later duplicates are dropped so All()/Names() keep source order with no
// repeats. The returned registry shares no mutable state with the caller.
func NewRegistry(entries []Entry) *Registry {
	r := &Registry{
		entries: make([]Entry, 0, len(entries)),
		index:   make(map[string]int, len(entries)),
	}
	for _, e := range entries {
		if _, dup := r.index[e.Name]; !dup {
			r.index[e.Name] = len(r.entries)
			r.entries = append(r.entries, e)
		}
	}
	return r
}

// All returns every registered entry in registration order.
func (r *Registry) All() []Entry {
	out := make([]Entry, len(r.entries))
	copy(out, r.entries)
	return out
}

// Names returns the registered buffer names in registration order.
func (r *Registry) Names() []string {
	out := make([]string, len(r.entries))
	for i, e := range r.entries {
		out[i] = e.Name
	}
	return out
}

// Entry returns the registered entry for name.
func (r *Registry) Entry(name string) (Entry, error) {
	if i, ok := r.index[name]; ok {
		return r.entries[i], nil
	}
	return Entry{}, fmt.Errorf("%w: %s", ErrUnknownName, name)
}

// Fields returns the registered fields for name.
func (r *Registry) Fields(name string) ([]string, error) {
	e, err := r.Entry(name)
	if err != nil {
		return nil, err
	}
	return append([]string(nil), e.Fields...), nil
}

// Flusher returns the registered Flusher for name.
func (r *Registry) Flusher(name string) (Flusher, error) {
	e, err := r.Entry(name)
	if err != nil {
		return nil, err
	}
	return e.Flusher, nil
}

// AssertKnown returns ErrUnknownName for an unregistered name.
func (r *Registry) AssertKnown(name string) error {
	if _, ok := r.index[name]; !ok {
		return fmt.Errorf("%w: %s", ErrUnknownName, name)
	}
	return nil
}

// AssertKnownField returns ErrUnknownField for an unregistered (name, field).
func (r *Registry) AssertKnownField(name, field string) error {
	fields, err := r.Fields(name)
	if err != nil {
		return err
	}
	for _, f := range fields {
		if f == field {
			return nil
		}
	}
	return fmt.Errorf("%w: %s.%s", ErrUnknownField, name, field)
}
