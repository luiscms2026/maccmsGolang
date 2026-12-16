package gbook

import (
	"context"
	"errors"
	"sort"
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

// Store is the persistence boundary. A GORM adapter implements it in
// production; MemoryStore backs tests and local dev.
type Store interface {
	// Create inserts a new gbook row and returns it with its assigned id.
	Create(ctx context.Context, row *Row) (*Row, error)

	// List returns one page of gbook rows in the rid partition, ordered by
	// created_at desc then id desc. When viewerID > 0 the page contains the
	// status=1 rows plus the viewer's own rows (any status, matched by
	// user_id); when viewerID <= 0 only status=1 rows are visible. offset and
	// limit are 0-based. Visibility is the adapter's responsibility (the same
	// convention as the comment Repository): the WHERE is
	// `rid = ? AND (status = 1 OR user_id = ?)` for members and
	// `rid = ? AND status = 1` for guests, mirroring v11 GbookService::list().
	List(ctx context.Context, rid int64, viewerID int64, offset, limit int) ([]Row, error)

	// Count returns the total number of rows matching the same visibility rule
	// as List (for pagination).
	Count(ctx context.Context, rid int64, viewerID int64) (int, error)

	// GetByID returns the row with the given id and found=true, or found=false
	// when it does not exist (mapping to v11 not_found, never an error).
	GetByID(ctx context.Context, id int64) (*Row, bool, error)

	// UpdateReply writes reply and, when repliedAt is non-nil, replied_at on
	// the row with the given id, returning the updated row. Content and every
	// other column are untouched (the admin reply never edits the body,
	// mirroring v11 GbookService::reply()/adminUpdate()).
	UpdateReply(ctx context.Context, id int64, reply string, repliedAt *string) (*Row, error)

	// Approve sets status=1 on the given ids whose current status is 0 and
	// returns the number of rows actually changed. Ids already approved or
	// missing are no-ops, so repeated calls are idempotent (v11 conditional
	// `whereIn(id, ids).where(status, 0).update(status=1)`).
	Approve(ctx context.Context, ids []int64) (int, error)

	// Reject sets status=0 on the given ids whose current status is 1 and
	// returns the number of rows actually changed. Ids already hidden or
	// missing are no-ops, so repeated calls are idempotent (v11 conditional
	// `whereIn(id, ids).where(status, 1).update(status=0)`).
	Reject(ctx context.Context, ids []int64) (int, error)

	// Delete physically deletes the given ids and returns the number of rows
	// deleted. A nil ids deletes every row (v11 一键清空, `all=1`); an empty
	// non-nil slice is a no-op. The HTTP adapter validates ids are non-empty
	// positive ints (<=1000) before this call.
	Delete(ctx context.Context, ids []int64) (int, error)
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

// ridMatch reports whether a row belongs to the given rid partition, mirroring
// v11 list()'s `where('rid', $rid)`: rid is the int-cast query value with no
// clamping, so a negative or oversized rid matches no partition (row.RID is
// uint32). Only [0, RidMax] is a real partition.
func ridMatch(r uint32, rid int64) bool {
	return rid >= 0 && rid <= RidMax && r == uint32(rid)
}

// visible reports whether a row is visible to the given viewer: status=1 rows
// are always visible, and a positive viewerID also sees their own rows (any
// status), mirroring v11 list()'s status=1 OR user_id=viewer rule.
func visible(r *Row, viewerID int64) bool {
	if r.Status == 1 {
		return true
	}
	return viewerID > 0 && r.UserID == viewerID
}

// List implements Store, returning the matching rows in v11 list order
// (created_at desc, id desc) for the offset/limit window.
func (m *MemoryStore) List(_ context.Context, rid int64, viewerID int64, offset, limit int) ([]Row, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make([]Row, 0)
	for _, r := range m.rows {
		if ridMatch(r.RID, rid) && visible(r, viewerID) {
			out = append(out, *r)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt > out[j].CreatedAt
		}
		return out[i].ID > out[j].ID
	})

	if offset < 0 {
		offset = 0
	}
	if offset >= len(out) {
		return nil, nil
	}
	end := offset + limit
	if limit < 0 || end > len(out) {
		end = len(out)
	}
	return out[offset:end], nil
}

// Count implements Store, returning the number of rows matching the same
// visibility rule as List.
func (m *MemoryStore) Count(_ context.Context, rid int64, viewerID int64) (int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	n := 0
	for _, r := range m.rows {
		if ridMatch(r.RID, rid) && visible(r, viewerID) {
			n++
		}
	}
	return n, nil
}

// GetByID implements Store, returning a defensive copy of the row or
// found=false.
func (m *MemoryStore) GetByID(_ context.Context, id int64) (*Row, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	r, ok := m.rows[id]
	if !ok {
		return nil, false, nil
	}
	cp := *r
	return &cp, true, nil
}

// UpdateReply implements Store: reply is always written, replied_at only when
// non-nil. The content (and every other column) is never touched.
func (m *MemoryStore) UpdateReply(_ context.Context, id int64, reply string, repliedAt *string) (*Row, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	r, ok := m.rows[id]
	if !ok {
		return nil, ErrNotFound
	}
	r.Reply = reply
	if repliedAt != nil {
		cp := *repliedAt
		r.RepliedAt = &cp
	}
	out := *r
	return &out, nil
}

// Approve implements Store: status 0 -> 1 for the given ids, returning the
// number of rows actually changed.
func (m *MemoryStore) Approve(_ context.Context, ids []int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	n := 0
	for _, id := range ids {
		if r, ok := m.rows[id]; ok && r.Status == 0 {
			r.Status = 1
			n++
		}
	}
	return n, nil
}

// Reject implements Store: status 1 -> 0 for the given ids, returning the
// number of rows actually changed.
func (m *MemoryStore) Reject(_ context.Context, ids []int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	n := 0
	for _, id := range ids {
		if r, ok := m.rows[id]; ok && r.Status == 1 {
			r.Status = 0
			n++
		}
	}
	return n, nil
}

// Delete implements Store: nil ids deletes every row (一键清空), otherwise the
// given ids are physically removed. It returns the number of rows deleted.
func (m *MemoryStore) Delete(_ context.Context, ids []int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if ids == nil {
		n := len(m.rows)
		m.rows = make(map[int64]*Row)
		m.next = 1
		return n, nil
	}
	n := 0
	for _, id := range ids {
		if _, ok := m.rows[id]; ok {
			delete(m.rows, id)
			n++
		}
	}
	return n, nil
}

// Snapshot returns a defensive copy of every stored row for test assertions,
// in ascending id order.
func (m *MemoryStore) Snapshot() []Row {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Row, 0, len(m.rows))
	for _, r := range m.rows {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
