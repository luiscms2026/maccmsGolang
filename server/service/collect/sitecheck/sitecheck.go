package sitecheck

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Machine code carried by this package's validation errors. It matches the v11
// error string so the HTTP adapter can map it 1:1 to a 422 response.
const CodeValidation = "validation_failed"

// Sentinel errors. They are returned directly (unwrapped) or wrapped with
// fmt.Errorf("%w", ...) so callers can use errors.Is; Code maps them back to
// their v11 machine codes.
var (
	ErrValidation = errors.New("sitecheck: validation_failed")
	ErrNotFound   = errors.New("sitecheck: not_found")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return "not_found"
	case errors.Is(err, ErrValidation):
		return CodeValidation
	default:
		return ""
	}
}

// Status is the resource-site health-check status (v11 CollectCheckStatus).
// Unknown is the historical initial value — never written by RecordCheckResult;
// Ok must carry a measured latency; Failed must carry one of the four fixed
// classification words.
type Status int

const (
	StatusUnknown Status = 0 // never checked (checked_at is NULL)
	StatusOk      Status = 1 // last check succeeded
	StatusFailed  Status = 2 // last check failed, see CheckError
)

// CheckError is the fixed failure-classification word written to the
// check_error column (v11 CollectCheckError enum). It is a closed set of four
// words; anything else is rejected so the column can never carry a raw
// exception message (which would leak the URL/appkey query secrets back out
// through a list/detail response).
type CheckError string

const (
	// Blocked: the outbound SSRF guard refused the target (private/loopback/
	// link-local/reserved address).
	Blocked CheckError = "blocked"
	// Network: timeout, connection failure or 5xx.
	Network CheckError = "network"
	// TooLarge: the response body exceeded the size cap.
	TooLarge CheckError = "too_large"
	// Parse: the response could not be parsed (invalid JSON/XML or missing the
	// required list/page structure).
	Parse CheckError = "parse"
)

// Valid reports whether k is one of the four fixed words. It is the cheap
// guard RecordCheckResult uses so an invalid word can never reach the column.
func (k CheckError) Valid() bool {
	switch k {
	case Blocked, Network, TooLarge, Parse:
		return true
	default:
		return false
	}
}

// Probe failure sentinels. The probe (CollectSourceClient) maps its four
// failure kinds onto these; Classify then maps them onto the fixed words.
// They are exported so a later HTTP/queue adapter can translate the source
// client's failures without reaching into this package's internals, and they
// support errors.Is wrapping so an adapter may add context without losing the
// classification.
var (
	ErrBlocked  = errors.New("sitecheck: blocked")
	ErrNetwork  = errors.New("sitecheck: network")
	ErrTooLarge = errors.New("sitecheck: too_large")
	ErrParse    = errors.New("sitecheck: parse")
)

// Classify ports v11 CollectCheckError::classify: the single entry that maps a
// probe failure onto one of the four fixed classification words. Any error that
// is not one of the four known failure kinds (directly or wrapped) is rejected
// rather than silently classified, mirroring v11's InvalidArgumentException for
// unregistered exception types. This is what guarantees the check_error column
// only ever carries one of the four words and never a raw message.
func Classify(err error) (CheckError, error) {
	switch {
	case errors.Is(err, ErrBlocked):
		return Blocked, nil
	case errors.Is(err, ErrNetwork):
		return Network, nil
	case errors.Is(err, ErrTooLarge):
		return TooLarge, nil
	case errors.Is(err, ErrParse):
		return Parse, nil
	default:
		return "", fmt.Errorf("sitecheck: unknown health-check failure kind %T", err)
	}
}

// Row is a fully-materialized resource_site_check record. CheckError holds the
// plain check_error column value: the empty string on success (and for a
// never-checked row), otherwise one of the four fixed words. URLHash is the
// normalized-URL sha256 (Hash) and is the table's unique key.
type Row struct {
	ID             int64
	URLHash        string
	URL            string
	Status         Status
	CheckedAt      *string
	CheckLatencyMs *int
	CheckError     string
	CreatedAt      string
	UpdatedAt      string
}

// Result is the read-back of one site's latest check (v11
// ResourceSiteCheckService::currentResult). CheckedAt and LatencyMs are nil
// when the site has never been checked (Status Unknown).
type Result struct {
	Status    Status
	CheckedAt *string
	LatencyMs *int
	Error     string
}

// Store is the persistence boundary for the resource_site_check table. A GORM
// adapter implements it in production; MemoryStore backs tests and local dev.
//
// The adapter owns the uk_url_hash uniqueness (INSERT ... ON DUPLICATE KEY
// UPDATE keyed by url_hash) and the created_at/updated_at timestamps.
type Store interface {
	// Upsert inserts a new check row or overwrites the existing row carrying
	// the same url_hash, returning the row id. Two records for the same
	// normalized URL must collapse to exactly one row.
	Upsert(ctx context.Context, row Row) (int64, error)
	// FindByHash returns the row for a url_hash, or ErrNotFound.
	FindByHash(ctx context.Context, urlHash string) (*Row, error)
}

// Options carries the pure slice's injectable dependencies.
type Options struct {
	// Now returns the current wall-clock time as "2006-01-02 15:04:05" for
	// checked_at. A nil Now (or the zero Options) falls back to time.Now.
	Now func() string
}

// Service implements the D10 resource-site health-check persistence slice.
type Service struct {
	store Store
	now   func() string
}

// New returns a Service backed by the given store and options.
func New(store Store, opts Options) *Service {
	now := opts.Now
	if now == nil {
		now = func() string { return time.Now().Format("2006-01-02 15:04:05") }
	}
	return &Service{store: store, now: now}
}

// RecordCheckResult persists one check outcome for url and returns the checked_at
// value it wrote ("2006-01-02 15:04:05"), so the caller can echo it back without
// recomputing a timestamp and drifting by a second (v11's return convention).
//
// The status invariants (v11 CollectService::recordCheckResult doc block) are
// enforced here rather than trusted from the caller:
//
//   - Ok requires a measured latency (check_latency_ms) and no error kind
//     (check_error is the empty string);
//   - Failed requires exactly one of the four fixed words and always writes a
//     NULL latency (a failed request's elapsed time is not a connectivity
//     signal and must not be recorded as one);
//   - Unknown is never written — it is only the historical initial value.
//
// The four columns are written through a single Store.Upsert keyed by the
// normalized-URL hash, so the same URL (or a normalized equivalent) never
// produces a second row.
func (s *Service) RecordCheckResult(ctx context.Context, url string, status Status, latencyMs *int, errKind *CheckError) (string, error) {
	switch status {
	case StatusOk:
		if latencyMs == nil {
			return "", fmt.Errorf("%w: Ok requires a measured latency", ErrValidation)
		}
		if errKind != nil {
			return "", fmt.Errorf("%w: Ok must not carry an error kind", ErrValidation)
		}
	case StatusFailed:
		if errKind == nil {
			return "", fmt.Errorf("%w: Failed requires an error kind", ErrValidation)
		}
		if !errKind.Valid() {
			return "", fmt.Errorf("%w: unknown check error kind %q", ErrValidation, string(*errKind))
		}
		latencyMs = nil // failure latency is not a connectivity signal
	default:
		return "", fmt.Errorf("%w: check_status must be Ok or Failed, never Unknown", ErrValidation)
	}

	checkedAt := s.now()
	errWord := ""
	if errKind != nil {
		errWord = string(*errKind)
	}

	row := Row{
		URLHash:        Hash(url),
		URL:            url,
		Status:         status,
		CheckedAt:      &checkedAt,
		CheckLatencyMs: latencyMs,
		CheckError:     errWord,
	}
	if _, err := s.store.Upsert(ctx, row); err != nil {
		return "", err
	}
	return checkedAt, nil
}

// CurrentResult returns the latest check for url (v11
// ResourceSiteCheckService::currentResult): a never-checked URL yields Status
// Unknown with nil checked_at/latency and an empty error.
func (s *Service) CurrentResult(ctx context.Context, url string) (Result, error) {
	row, err := s.store.FindByHash(ctx, Hash(url))
	if errors.Is(err, ErrNotFound) {
		return Result{Status: StatusUnknown}, nil
	}
	if err != nil {
		return Result{}, err
	}
	return Result{
		Status:    row.Status,
		CheckedAt: cloneStr(row.CheckedAt),
		LatencyMs: cloneInt(row.CheckLatencyMs),
		Error:     row.CheckError,
	}, nil
}

// --- internal helpers ---

func cloneStr(p *string) *string {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneInt(p *int) *int {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. Upsert is keyed by URLHash, so the same normalized URL
// collapses to exactly one row (mirroring the uk_url_hash unique index).
type MemoryStore struct {
	mu     sync.RWMutex
	rows   map[string]Row // keyed by url_hash
	nextID int64
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{rows: make(map[string]Row), nextID: 1}
}

// Upsert implements Store. The row's id/created_at/updated_at are owned here:
// a new row is assigned the next id and stamped with created_at; an existing
// row keeps its id and created_at and only its health columns + url + updated_at
// are replaced.
func (m *MemoryStore) Upsert(_ context.Context, row Row) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	ts := time.Now().Format("2006-01-02 15:04:05")
	if existing, ok := m.rows[row.URLHash]; ok {
		existing.URL = row.URL
		existing.Status = row.Status
		existing.CheckedAt = cloneStr(row.CheckedAt)
		existing.CheckLatencyMs = cloneInt(row.CheckLatencyMs)
		existing.CheckError = row.CheckError
		existing.UpdatedAt = ts
		m.rows[row.URLHash] = existing
		return existing.ID, nil
	}

	row.ID = m.nextID
	m.nextID++
	row.CreatedAt = ts
	row.UpdatedAt = ts
	m.rows[row.URLHash] = row
	return row.ID, nil
}

// FindByHash implements Store.
func (m *MemoryStore) FindByHash(_ context.Context, urlHash string) (*Row, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	r, ok := m.rows[urlHash]
	if !ok {
		return nil, ErrNotFound
	}
	cp := r
	cp.CheckedAt = cloneStr(r.CheckedAt)
	cp.CheckLatencyMs = cloneInt(r.CheckLatencyMs)
	return &cp, nil
}
