package oauth

import (
	"context"
	"errors"
	"sort"
	"sync"
)

// User is the minimal member view this slice reads back (v11 user table). Only
// ID and Status are consumed by the slice: ID identifies the account a binding
// points at, and Status is available for the token-issuer adapter (which, in
// production, enforces the status===1 gate of issueTokenForOAuthLogin). A GORM
// adapter maps member-table rows onto it.
type User struct {
	ID     uint32
	Status uint8
}

// Binding is a user_oauth row (v11 20260919000201_create_user_oauth_table).
// The (provider,openid) pair is unique (uk_provider_openid); a binding has no
// updated_at — it is only ever deleted and recreated.
type Binding struct {
	ID        uint64
	UID       uint32
	Provider  string
	OpenID    string
	CreatedAt string
}

// NewUser is the user row inserted when a first-login OAuth identity creates a
// fresh account (v11 createAccountJoiningRaceIfNeeded's insertGetId). The
// service generates Name (provider_<16 hex>), leaves Password empty (a pure
// OAuth account has no credential), sanitizes NickName and carries Email over.
// The random column and created_at/updated_at are the adapter's concern.
type NewUser struct {
	Name     string
	Password string
	NickName string
	Email    string
	Status   uint8
}

// Tx is the transaction-scoped write surface over the user and user_oauth
// tables. Writes issued through it are committed only when RunInTx's callback
// returns nil; otherwise the adapter rolls them back. InsertBinding returns
// ErrBindingDuplicate when the (provider,openid) pair is already taken — the
// production adapter maps the uk_provider_openid duplicate to that sentinel —
// which causes the whole transaction (including any InsertUser issued before
// it in the same callback) to roll back.
type Tx interface {
	// InsertUser inserts a fresh member row and returns its id.
	InsertUser(ctx context.Context, u NewUser) (uint32, error)
	// InsertBinding inserts a (uid, provider, openid) binding row and returns
	// its id. It returns ErrBindingDuplicate on a (provider,openid) collision.
	InsertBinding(ctx context.Context, uid uint32, provider, openid string) (uint64, error)
	// LockedBindingIDs returns the member's current binding ids, locked FOR
	// UPDATE, in ascending id order (v11 ORDER BY id ASC — the stable order
	// prevents deadlocks between two concurrent unbinds).
	LockedBindingIDs(ctx context.Context, uid uint32) ([]uint64, error)
	// UserPassword reads the member's password column fresh inside the
	// transaction (v11 reads it after acquiring the binding lock, never from a
	// caller-supplied stale snapshot).
	UserPassword(ctx context.Context, uid uint32) (string, error)
	// DeleteBinding removes one binding row by id. Deleting an absent row is a
	// no-op (adapter parity with DELETE 0 rows).
	DeleteBinding(ctx context.Context, id uint64) error
}

// Store is the persistence boundary for the oauth slice (the user and
// user_oauth tables). A GORM adapter implements it in production; MemoryStore
// backs tests and local development.
type Store interface {
	// FindBinding returns the (provider,openid) binding, or nil when absent.
	FindBinding(ctx context.Context, provider, openid string) (*Binding, error)
	// FindUserByID returns the member with the given id, or nil when absent.
	FindUserByID(ctx context.Context, id uint32) (*User, error)
	// FindUserByEmail returns a member whose email matches, or nil when absent
	// (v11 user.email is a non-unique index, but the callback only needs to
	// know whether any such account exists).
	FindUserByEmail(ctx context.Context, email string) (*User, error)
	// ListBindings returns the member's bindings in ascending id order.
	ListBindings(ctx context.Context, uid uint32) ([]Binding, error)
	// RunInTx executes fn atomically. If fn returns a non-nil error, none of
	// its writes are committed.
	RunInTx(ctx context.Context, fn func(tx Tx) error) error
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. RunInTx copies the whole state, applies the callback on
// the copy and swaps it in only on success, giving real rollback semantics;
// InsertBinding enforces uk_provider_openid against the working copy so the
// concurrent first-login race resolves exactly like the real unique index.
type MemoryStore struct {
	mu          sync.Mutex
	users       map[uint32]*memoryUser
	bindings    map[uint64]*memoryBinding
	byKey       map[string]uint64 // provider + "\x00" + openid -> binding id
	nextUser    uint32
	nextBinding uint64
	failInsert  error // test hook: when non-nil, tx.InsertBinding returns it after InsertUser
}

// MemoryUser seeds one in-memory user row.
type MemoryUser struct {
	ID       uint32
	Name     string
	Password string
	Email    string
	NickName string
	Status   uint8
}

// MemoryBinding seeds one in-memory binding row.
type MemoryBinding struct {
	ID        uint64
	UID       uint32
	Provider  string
	OpenID    string
	CreatedAt string
}

type memoryUser struct {
	MemoryUser
}

type memoryBinding struct {
	MemoryBinding
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		users:       make(map[uint32]*memoryUser),
		bindings:    make(map[uint64]*memoryBinding),
		byKey:       make(map[string]uint64),
		nextUser:    1,
		nextBinding: 1,
	}
}

// SeedUser inserts an existing member for test setup.
func (m *MemoryStore) SeedUser(u MemoryUser) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if u.ID >= m.nextUser {
		m.nextUser = u.ID + 1
	}
	m.users[u.ID] = &memoryUser{MemoryUser: u}
}

// SeedBinding inserts an existing binding for test setup and registers its
// (provider,openid) key.
func (m *MemoryStore) SeedBinding(b MemoryBinding) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if b.ID >= m.nextBinding {
		m.nextBinding = b.ID + 1
	}
	m.bindings[b.ID] = &memoryBinding{MemoryBinding: b}
	m.byKey[bindingKey(b.Provider, b.OpenID)] = b.ID
}

// FailInsertBinding makes tx.InsertBinding return err until cleared with
// err == nil. It is the fault-injection hook for rollback tests: with it armed,
// createAccountJoiningRace performs the user insert on the working copy, fails
// the binding insert, and the store must leave the committed rows unchanged.
func (m *MemoryStore) FailInsertBinding(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failInsert = err
}

// FindBinding implements Store.
func (m *MemoryStore) FindBinding(_ context.Context, provider, openid string) (*Binding, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b := m.bindings[m.byKey[bindingKey(provider, openid)]]
	if b == nil {
		return nil, nil
	}
	return &Binding{ID: b.ID, UID: b.UID, Provider: b.Provider, OpenID: b.OpenID, CreatedAt: b.CreatedAt}, nil
}

// FindUserByID implements Store.
func (m *MemoryStore) FindUserByID(_ context.Context, id uint32) (*User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u := m.users[id]
	if u == nil {
		return nil, nil
	}
	return &User{ID: u.ID, Status: u.Status}, nil
}

// FindUserByEmail implements Store.
func (m *MemoryStore) FindUserByEmail(_ context.Context, email string) (*User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if email == "" {
		return nil, nil
	}
	for _, u := range m.users {
		if u.Email == email {
			return &User{ID: u.ID, Status: u.Status}, nil
		}
	}
	return nil, nil
}

// ListBindings implements Store.
func (m *MemoryStore) ListBindings(_ context.Context, uid uint32) ([]Binding, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Binding, 0)
	for _, b := range m.bindings {
		if b.UID == uid {
			out = append(out, Binding{ID: b.ID, UID: b.UID, Provider: b.Provider, OpenID: b.OpenID, CreatedAt: b.CreatedAt})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// RunInTx implements Store. It operates on a defensive copy and commits only
// when fn returns nil.
func (m *MemoryStore) RunInTx(_ context.Context, fn func(tx Tx) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	work := m.clone()
	if err := fn(&memoryTx{store: m, work: work}); err != nil {
		return err
	}
	m.users = work.users
	m.bindings = work.bindings
	m.byKey = work.byKey
	m.nextUser = work.nextUser
	m.nextBinding = work.nextBinding
	return nil
}

type memoryWork struct {
	users       map[uint32]*memoryUser
	bindings    map[uint64]*memoryBinding
	byKey       map[string]uint64
	nextUser    uint32
	nextBinding uint64
}

func (m *MemoryStore) clone() *memoryWork {
	w := &memoryWork{
		users:       make(map[uint32]*memoryUser, len(m.users)),
		bindings:    make(map[uint64]*memoryBinding, len(m.bindings)),
		byKey:       make(map[string]uint64, len(m.byKey)),
		nextUser:    m.nextUser,
		nextBinding: m.nextBinding,
	}
	for id, u := range m.users {
		cp := *u
		w.users[id] = &cp
	}
	for id, b := range m.bindings {
		cp := *b
		w.bindings[id] = &cp
	}
	for k, id := range m.byKey {
		w.byKey[k] = id
	}
	return w
}

// memoryTx is the transaction-scoped writer against the working copy.
type memoryTx struct {
	store *MemoryStore
	work  *memoryWork
}

func (t *memoryTx) InsertUser(_ context.Context, u NewUser) (uint32, error) {
	id := t.work.nextUser
	t.work.nextUser++
	t.work.users[id] = &memoryUser{MemoryUser: MemoryUser{
		ID:       id,
		Name:     u.Name,
		Password: u.Password,
		Email:    u.Email,
		NickName: u.NickName,
		Status:   u.Status,
	}}
	return id, nil
}

func (t *memoryTx) InsertBinding(_ context.Context, uid uint32, provider, openid string) (uint64, error) {
	if t.store.failInsert != nil {
		return 0, t.store.failInsert
	}
	key := bindingKey(provider, openid)
	if _, exists := t.work.byKey[key]; exists {
		return 0, ErrBindingDuplicate
	}
	id := t.work.nextBinding
	t.work.nextBinding++
	t.work.bindings[id] = &memoryBinding{MemoryBinding: MemoryBinding{
		ID:        id,
		UID:       uid,
		Provider:  provider,
		OpenID:    openid,
		CreatedAt: "",
	}}
	t.work.byKey[key] = id
	return id, nil
}

func (t *memoryTx) LockedBindingIDs(_ context.Context, uid uint32) ([]uint64, error) {
	ids := make([]uint64, 0)
	for _, b := range t.work.bindings {
		if b.UID == uid {
			ids = append(ids, b.ID)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids, nil
}

func (t *memoryTx) UserPassword(_ context.Context, uid uint32) (string, error) {
	u := t.work.users[uid]
	if u == nil {
		return "", nil
	}
	return u.Password, nil
}

func (t *memoryTx) DeleteBinding(_ context.Context, id uint64) error {
	b := t.work.bindings[id]
	if b == nil {
		return nil
	}
	delete(t.work.bindings, id)
	delete(t.work.byKey, bindingKey(b.Provider, b.OpenID))
	return nil
}

// SnapshotUsers returns a defensive copy of every seeded member, for assertions.
func (m *MemoryStore) SnapshotUsers() []MemoryUser {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]MemoryUser, 0, len(m.users))
	for _, u := range m.users {
		out = append(out, u.MemoryUser)
	}
	return out
}

// SnapshotBindings returns a defensive copy of every binding, for assertions.
func (m *MemoryStore) SnapshotBindings() []MemoryBinding {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]MemoryBinding, 0, len(m.bindings))
	for _, b := range m.bindings {
		out = append(out, b.MemoryBinding)
	}
	return out
}

// bindingKey joins provider and openid with a NUL byte, which cannot appear in
// either value (both are validated against the provider registry and a
// bounded openid).
func bindingKey(provider, openid string) string {
	return provider + "\x00" + openid
}

// errNotConfigured is returned by a nil store fallback so a misconfigured
// Service never silently succeeds a write path.
var errNotConfigured = errors.New("member/oauth: store not configured")

// nilStore is the nil-store fallback: every write fails.
type nilStore struct{}

func (nilStore) FindBinding(context.Context, string, string) (*Binding, error) { return nil, nil }
func (nilStore) FindUserByID(context.Context, uint32) (*User, error)           { return nil, nil }
func (nilStore) FindUserByEmail(context.Context, string) (*User, error)        { return nil, nil }
func (nilStore) ListBindings(context.Context, uint32) ([]Binding, error)       { return nil, nil }
func (nilStore) RunInTx(context.Context, func(tx Tx) error) error              { return errNotConfigured }
