package binding

import (
	"context"
	"errors"
	"sync"
)

// Tx is the transaction-scoped write surface on the user table. Writes issued
// through it are committed only when RunInTx's callback returns nil; otherwise
// the adapter rolls them back. The real adapter also stamps updated_at on each
// write (v11 transferContact sets updated_at on both statements); the column
// values are the contract this slice asserts.
type Tx interface {
	// ClearContact empties the given column on every row currently holding
	// value (UPDATE user SET col='' WHERE col=value), with no id <> userID
	// filter — exactly v11 transferContact's first write.
	ClearContact(column, value string) error
	// SetContact writes value into the given column of the row with id userID
	// (UPDATE user SET col=value WHERE id=userID) — v11's second write.
	SetContact(userID uint64, column, value string) error
}

// Store is the persistence boundary for the binding slice. A GORM adapter
// implements it in production; MemoryStore backs tests and local dev.
type Store interface {
	// RunInTx executes fn atomically. If fn returns a non-nil error, none of
	// its writes are committed — the transfer rolls back and both parties are
	// left unchanged.
	RunInTx(ctx context.Context, fn func(tx Tx) error) error
	// ClearOwnContact empties the given column on the row with id userID
	// (UPDATE user SET col='' WHERE id=userID) — v11 unbind's single write.
	ClearOwnContact(ctx context.Context, userID uint64, column string) error
}

// memoryRow is the in-memory user-table shape: just the two bindable columns.
type memoryRow struct {
	Phone string
	Email string
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. RunInTx copies the whole table, applies the callback on
// the copy and swaps it in only on success, giving real rollback semantics.
type MemoryStore struct {
	mu      sync.RWMutex
	rows    map[uint64]*memoryRow
	failSet error // test hook: when non-nil, SetContact returns it
}

// MemoryUser seeds one in-memory user row with its bound phone/email.
type MemoryUser struct {
	ID    uint64
	Phone string
	Email string
}

// NewMemoryStore returns an in-memory store seeded with the given rows. A
// row's zero phone/email means unbound.
func NewMemoryStore(seed ...MemoryUser) *MemoryStore {
	m := &MemoryStore{rows: make(map[uint64]*memoryRow, len(seed))}
	for _, u := range seed {
		m.rows[u.ID] = &memoryRow{Phone: u.Phone, Email: u.Email}
	}
	return m
}

// FailSet makes SetContact return err until cleared with err == nil. It is the
// fault-injection hook for rollback tests: with it armed, TransferContact
// performs the clear on the working copy, fails the set, and the store must
// leave the committed rows unchanged.
func (m *MemoryStore) FailSet(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failSet = err
}

func (m *MemoryStore) clone() map[uint64]*memoryRow {
	out := make(map[uint64]*memoryRow, len(m.rows))
	for id, r := range m.rows {
		cp := *r
		out[id] = &cp
	}
	return out
}

// RunInTx implements Store. It operates on a defensive copy and commits only
// when fn returns nil.
func (m *MemoryStore) RunInTx(_ context.Context, fn func(tx Tx) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	work := m.clone()
	tx := &memoryTx{store: m, rows: work}
	if err := fn(tx); err != nil {
		return err
	}
	m.rows = work
	return nil
}

// ClearOwnContact implements Store, clearing the column on the given row.
func (m *MemoryStore) ClearOwnContact(_ context.Context, userID uint64, column string) error {
	if err := ValidateChannel(column); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.rows[userID]
	if r == nil {
		return nil // no row: unbind of an unknown id is a no-op here
	}
	if column == ChannelPhone {
		r.Phone = ""
	} else {
		r.Email = ""
	}
	return nil
}

// memoryTx is the transaction-scoped writer against the working copy.
type memoryTx struct {
	store *MemoryStore
	rows  map[uint64]*memoryRow
}

func (t *memoryTx) ClearContact(column, value string) error {
	if err := ValidateChannel(column); err != nil {
		return err
	}
	for _, r := range t.rows {
		if column == ChannelPhone {
			if r.Phone == value {
				r.Phone = ""
			}
		} else {
			if r.Email == value {
				r.Email = ""
			}
		}
	}
	return nil
}

func (t *memoryTx) SetContact(userID uint64, column, value string) error {
	if err := ValidateChannel(column); err != nil {
		return err
	}
	if t.store.failSet != nil {
		return t.store.failSet
	}
	r := t.rows[userID]
	if r == nil {
		r = &memoryRow{}
		t.rows[userID] = r
	}
	if column == ChannelPhone {
		r.Phone = value
	} else {
		r.Email = value
	}
	return nil
}

// Snapshot returns a defensive copy of every seeded row for test assertions.
func (m *MemoryStore) Snapshot() map[uint64]MemoryUser {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[uint64]MemoryUser, len(m.rows))
	for id, r := range m.rows {
		out[id] = MemoryUser{ID: id, Phone: r.Phone, Email: r.Email}
	}
	return out
}

// errNotConfigured is returned by a nil store fallback so a misconfigured
// Service never silently succeeds a write path.
var errNotConfigured = errors.New("binding: store not configured")

// nilStore is the nil-store fallback: every write fails.
type nilStore struct{}

func (nilStore) RunInTx(_ context.Context, _ func(tx Tx) error) error { return errNotConfigured }
func (nilStore) ClearOwnContact(_ context.Context, _ uint64, _ string) error {
	return errNotConfigured
}
