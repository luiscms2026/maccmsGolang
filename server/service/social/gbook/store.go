package gbook

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
)

// FilterResult is the outcome of a word-filter pass, mirroring v11
// WordFilterResult.
type FilterResult struct {
	Allowed bool
	Text    string
}

// WordFilter is the injected sensitive-word filter (v11 WordFilterService).
// Filter screens the content; FilterGuestName screens a guest nickname and
// carries the `social.filter_guest_name` switch internally (blackKeywords is
// false for the gbook submit path — the board never queries the blacklist).
type WordFilter interface {
	Filter(text string) FilterResult
	FilterGuestName(name string, blackKeywords bool) FilterResult
}

// RateLimiter is the injected cooldown limiter (v11 SocialRateLimiter). The
// submit path uses the window API: AcquireWindow claims a slot before any
// write, ReleaseWindow gives it back when the write fails. A non-nil error from
// AcquireWindow means the identity is still cooling down (ErrTooManyRequests).
type RateLimiter interface {
	AcquireWindow(domain, identity string, windowSec int) error
	ReleaseWindow(domain, identity string)
}

// Captcha is the injected graphic-captcha verifier (v11 CaptchaService). A
// non-nil error means the captcha backend is unavailable, mapped to
// ErrCaptchaServiceUnavailable.
type Captcha interface {
	Verify(id, code string) (bool, error)
}

// Store is the persistence boundary for the submit slice. A GORM adapter
// implements it in production; MemoryStore backs tests and local dev.
type Store interface {
	// Create inserts a new gbook row and returns it with its assigned id.
	Create(ctx context.Context, row *Row) (*Row, error)
}

// ConfigProvider returns the resolved `gbook` config for one request, mirroring
// ConfigService::get('gbook') read fresh per call. A nil provider yields the
// zero Config (disabled board).
type ConfigProvider func() Config

// Service implements the D11 gbook submit slice.
type Service struct {
	store   Store
	config  ConfigProvider
	words   WordFilter
	limiter RateLimiter
	captcha Captcha
	now     func() time.Time
}

// New returns a Service backed by the given store. Any nil dependency falls
// back to a permissive/disabled no-op (a nil config disables the board, a nil
// filter passes text through, a nil limiter never blocks, a nil captcha
// reports unavailable when Verify is on). now defaults to time.Now.
func New(store Store, config ConfigProvider, words WordFilter, limiter RateLimiter, captcha Captcha) *Service {
	if config == nil {
		config = func() Config { return Config{} }
	}
	if words == nil {
		words = passFilter{}
	}
	if limiter == nil {
		limiter = noopLimiter{}
	}
	if captcha == nil {
		captcha = unavailableCaptcha{}
	}
	return &Service{
		store:   store,
		config:  config,
		words:   words,
		limiter: limiter,
		captcha: captcha,
		now:     time.Now,
	}
}

// domainPost is the Valkey window domain for submit cooldown (v11 gbook_post).
const domainPost = "gbook_post"

// Store submits a guestbook message: config gate, captcha, login gate, field
// validation (guest name + content), cooldown window, word filter, escaping,
// rid normalization and the audit switch. windowSeconds optionally overrides
// cfg.Timespan (the legacy 30s entry is not part of this slice). On success it
// returns the public DTO; on failure it returns one of the package errors and
// performs no write (the cooldown slot is released).
func (s *Service) Store(ctx context.Context, viewer *Viewer, ip string, req Request, windowSeconds *int) (*DTO, error) {
	cfg := s.config()
	if !cfg.Enabled {
		return nil, ErrGbookDisabled
	}

	if cfg.Verify {
		if req.CaptchaID == "" || req.CaptchaCode == "" {
			return nil, ErrCaptchaInvalid
		}
		ok, err := s.captcha.Verify(req.CaptchaID, req.CaptchaCode)
		if err != nil {
			return nil, ErrCaptchaServiceUnavailable
		}
		if !ok {
			return nil, ErrCaptchaInvalid
		}
	}

	if viewer == nil && cfg.Login {
		return nil, ErrUnauthenticated
	}

	guestName := ""
	if viewer == nil {
		var err error
		guestName, err = resolveGuestName(req.Name)
		if err != nil {
			return nil, err
		}
	}

	content := strings.Trim(req.Content, phpTrimChars)
	if content == "" || (cfg.ContentMaxLen > 0 && runeLen(content) > cfg.ContentMaxLen) {
		return nil, ErrValidationFailed
	}

	window := cfg.Timespan
	if windowSeconds != nil {
		window = *windowSeconds
	}
	identity := windowIdentity(viewer, ip)
	if err := s.limiter.AcquireWindow(domainPost, identity, window); err != nil {
		return nil, ErrTooManyRequests
	}

	row, err := s.buildRow(viewer, ip, req, cfg, content, guestName)
	if err != nil {
		s.limiter.ReleaseWindow(domainPost, identity)
		return nil, err
	}

	created, err := s.store.Create(ctx, row)
	if err != nil {
		s.limiter.ReleaseWindow(domainPost, identity)
		return nil, err
	}

	return toDTO(created, viewer), nil
}

// resolveGuestName trims the submitted nickname, falls back to DefaultGuestName
// when empty, and rejects over-long or control/format-character names,
// mirroring v11 store()'s guest-name validation (native endpoint).
func resolveGuestName(name string) (string, error) {
	guestName := strings.Trim(name, phpTrimChars)
	if guestName == "" {
		guestName = DefaultGuestName
	}
	if runeLen(guestName) > GuestNameMaxLen || hasDisallowedChar(guestName) {
		return "", ErrValidationFailed
	}
	return guestName, nil
}

// buildRow applies the word filter, escapes content/name to the storage shape
// (asserting column width), normalizes rid and decides status from the audit
// switch. It mirrors v11 insertRow and performs no I/O.
func (s *Service) buildRow(viewer *Viewer, ip string, req Request, cfg Config, content, guestName string) (*Row, error) {
	filtered := s.words.Filter(content)
	if !filtered.Allowed {
		return nil, ErrWordFilterRejected
	}

	name := guestName
	if viewer != nil {
		name = memberName(viewer)
	} else {
		fn := s.words.FilterGuestName(guestName, false)
		if !fn.Allowed {
			return nil, ErrWordFilterRejected
		}
		name = fn.Text
	}

	storeContent, err := assertFits(ForStorage(filtered.Text), ContentColLen)
	if err != nil {
		return nil, err
	}
	storeName, err := assertFits(ForStorage(name), NameColLen)
	if err != nil {
		return nil, err
	}

	return &Row{
		RID:       normalizeRID(req.RID),
		UserID:    userID(viewer),
		Status:    statusForAudit(cfg.Audit),
		Name:      storeName,
		IP:        ip,
		Content:   storeContent,
		Reply:     "",
		RepliedAt: nil,
		CreatedAt: s.now().Format("2006-01-02 15:04:05"),
	}, nil
}

// toDTO builds the public representation of a persisted row. user_name is the
// member signature for members and the stored (escaped) name for guests, and
// content is restored one level, mirroring v11 insertRow's return.
func toDTO(row *Row, viewer *Viewer) *DTO {
	userName := row.Name
	if viewer != nil {
		userName = memberName(viewer)
	}
	dto := &DTO{
		ID:        row.ID,
		RID:       row.RID,
		UserID:    row.UserID,
		UserName:  userName,
		Content:   Restore(row.Content),
		Status:    row.Status,
		Reply:     "",
		CreatedAt: row.CreatedAt,
	}
	if row.RepliedAt != nil {
		dto.RepliedAt = *row.RepliedAt
	}
	return dto
}

// passFilter is the nil-word-filter fallback: everything passes unchanged.
type passFilter struct{}

func (passFilter) Filter(text string) FilterResult { return FilterResult{Allowed: true, Text: text} }
func (passFilter) FilterGuestName(name string, _ bool) FilterResult {
	return FilterResult{Allowed: true, Text: name}
}

// noopLimiter is the nil-limiter fallback: never blocks, release is a no-op.
type noopLimiter struct{}

func (noopLimiter) AcquireWindow(_, _ string, _ int) error { return nil }
func (noopLimiter) ReleaseWindow(_, _ string)              {}

// unavailableCaptcha is the nil-captcha fallback: always unavailable.
type unavailableCaptcha struct{}

func (unavailableCaptcha) Verify(_, _ string) (bool, error) {
	return false, errors.New("gbook: captcha unavailable")
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data.
type MemoryStore struct {
	mu   sync.RWMutex
	rows map[int64]*Row
	next int64
}

// NewMemoryStore returns an in-memory store seeded with the given rows. The
// next assigned id is max(seed ids)+1, or 1 for an empty seed.
func NewMemoryStore(seed ...Row) *MemoryStore {
	m := &MemoryStore{rows: make(map[int64]*Row, len(seed)), next: 1}
	for _, r := range seed {
		m.insert(r)
	}
	return m
}

func (m *MemoryStore) insert(r Row) {
	cp := r
	if cp.ID >= m.next {
		m.next = cp.ID + 1
	}
	m.rows[cp.ID] = &cp
}

// Create implements Store, assigning the next id and storing a defensive copy.
func (m *MemoryStore) Create(_ context.Context, row *Row) (*Row, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *row
	cp.ID = m.next
	m.next++
	m.rows[cp.ID] = &cp
	return &cp, nil
}

// Snapshot returns a defensive copy of every stored row, keyed by id, for test
// assertions. Rows are returned in ascending id order.
func (m *MemoryStore) Snapshot() []Row {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Row, 0, len(m.rows))
	for _, r := range m.rows {
		out = append(out, *r)
	}
	return out
}
