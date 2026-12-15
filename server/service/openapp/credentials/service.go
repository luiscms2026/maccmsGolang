package credentials

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// timeLayout is the v11 `date('Y-m-d H:i:s')` layout used for created_at /
// updated_at / last_called_at.
const timeLayout = "2006-01-02 15:04:05"

// Page is the List result, mirroring the v11 {items, total} shape (total counts
// all rows matching the status filter, not just this page).
type Page struct {
	Items []OpenApp
	Total int
}

// ListQuery is the List filter/pagination input. Status is nil for "no filter".
// Page is 1-indexed; PerPage must be in [1,100] (the HTTP adapter enforces the
// bound and defaults page=1/per_page=20, mirroring v11 Pagination).
type ListQuery struct {
	Page    int
	PerPage int
	Status  *int8
}

// CreateInput is the Create payload (v11 allowed keys name/scope/daily_quota/
// remark). Name is required. Scope nil means "default least-privilege
// [content:read]"; an explicit empty slice is a valid empty scope. DailyQuota
// nil means "default 10000"; a pointer to 0 means "unlimited".
type CreateInput struct {
	Name       string
	Scope      []string
	DailyQuota *int
	Remark     string
}

// UpdateInput is the partial Update payload. Every field is optional (nil =
// unchanged); an all-nil input still locks the row and checks existence but
// writes nothing (v11 early return), and still invalidates the cache.
type UpdateInput struct {
	Name       *string
	Scope      *[]string
	DailyQuota *int
	Remark     *string
}

// Service implements the D17 open_app credential CRUD slice on top of a Store,
// Cache, RandomSource and SecretProtector.
type Service struct {
	store     Store
	cache     Cache
	random    RandomSource
	protector SecretProtector
	now       func() time.Time
}

// New returns a Service backed by the given dependencies. A nil cache falls
// back to a no-op (always-miss) cache and a nil random falls back to crypto/rand;
// store and protector must be non-nil. now defaults to time.Now and is
// overridable for tests.
func New(store Store, cache Cache, random RandomSource, protector SecretProtector) *Service {
	if cache == nil {
		cache = noopCache{}
	}
	if random == nil {
		random = cryptoRandSource{}
	}
	return &Service{store: store, cache: cache, random: random, protector: protector, now: time.Now}
}

// List returns the apps matching the optional status filter, ordered id
// descending, paginated, mirroring v11 list(): total counts every filtered row
// and each item's AppSecret is SecretMask.
func (s *Service) List(ctx context.Context, q ListQuery) (Page, error) {
	if q.Status != nil && !validStatus(*q.Status) {
		return Page{}, ErrValidationFailed
	}

	rows, err := s.store.List(ctx)
	if err != nil {
		return Page{}, err
	}

	filtered := make([]Row, 0, len(rows))
	for _, r := range rows {
		if q.Status != nil && r.Status != *q.Status {
			continue
		}
		filtered = append(filtered, r)
	}
	sort.Slice(filtered, func(i, j int) bool { return filtered[i].ID > filtered[j].ID })

	page := paginate(filtered, q.Page, q.PerPage)
	items := make([]OpenApp, 0, len(page))
	for i := range page {
		items = append(items, *format(&page[i]))
	}
	return Page{Items: items, Total: len(filtered)}, nil
}

// Create generates an app_key and app_secret, persists the row (status enabled,
// default scope/quota applied) and returns the app view with the one-shot
// plaintext app_secret. The plaintext never reaches the Store — only its
// protected representation is persisted (v11 差异 §B). app_key collisions are
// regenerated up to AppKeyRetryLimit times; exhausting them yields ErrInternal.
func (s *Service) Create(ctx context.Context, in CreateInput) (*OpenApp, error) {
	name, err := validateGuardedString(in.Name, NameMaxLength, true)
	if err != nil {
		return nil, err
	}

	scope := in.Scope
	if scope == nil {
		scope = defaultScopes
	}
	scope, err = validateScopes(scope)
	if err != nil {
		return nil, err
	}

	dailyQuota := DefaultDailyQuota
	if in.DailyQuota != nil {
		dailyQuota = *in.DailyQuota
	}
	if err := validateQuota(dailyQuota); err != nil {
		return nil, err
	}

	remark, err := validateGuardedString(in.Remark, RemarkMaxLength, false)
	if err != nil {
		return nil, err
	}

	plainSecret, err := randomHex(s.random, AppSecretBytes)
	if err != nil {
		return nil, err
	}
	protected, err := s.protector.Protect(ctx, plainSecret)
	if err != nil {
		return nil, err
	}

	now := s.now().Format(timeLayout)

	inserted := false
	var id uint64
	for attempt := 0; attempt < AppKeyRetryLimit; attempt++ {
		appKey, err := randomHex(s.random, AppKeyBytes)
		if err != nil {
			return nil, err
		}
		id, err = s.store.Insert(ctx, Row{
			Name:         name,
			AppKey:       appKey,
			AppSecret:    protected,
			Status:       StatusEnabled,
			Scope:        scope,
			DailyQuota:   dailyQuota,
			Remark:       remark,
			LastCalledAt: nil,
			CreatedAt:    now,
			UpdatedAt:    now,
		})
		if errors.Is(err, ErrDuplicateKey) {
			continue
		}
		if err != nil {
			return nil, err
		}
		inserted = true
		break
	}
	if !inserted {
		return nil, ErrInternal
	}

	// No cache invalidation here: the id is freshly assigned (auto-increment,
	// never reused), so nothing is cached for it yet — matching v11 Create,
	// which likewise only forgets on Update/UpdateStatus/ResetSecret/Delete.
	out, err := s.Detail(ctx, id)
	if err != nil {
		return nil, err
	}
	out.AppSecret = plainSecret
	return out, nil
}

// Detail returns the masked app view for id (AppSecret is SecretMask), or
// ErrNotFound.
func (s *Service) Detail(ctx context.Context, id uint64) (*OpenApp, error) {
	row, err := s.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	return format(row), nil
}

// Update applies a partial patch (v11 update) inside the Store's row-lock
// transaction, precisely invalidates the credential cache, and returns the
// masked view. An empty patch still locks and existence-checks the row.
func (s *Service) Update(ctx context.Context, id uint64, in UpdateInput) (*OpenApp, error) {
	patch, err := buildPatch(in)
	if err != nil {
		return nil, err
	}
	if !patch.Empty() {
		patch.UpdatedAt = s.now().Format(timeLayout)
	}
	if err := s.store.LockAndUpdate(ctx, id, patch); err != nil {
		return nil, err
	}
	if err := s.forgetCredentialCache(ctx, id); err != nil {
		return nil, err
	}
	return s.Detail(ctx, id)
}

// UpdateStatus sets status (0/1) inside the Store's row-lock transaction,
// precisely invalidates the credential cache (v11 取舍 7: disable takes effect
// immediately) and returns the masked view.
func (s *Service) UpdateStatus(ctx context.Context, id uint64, status int8) (*OpenApp, error) {
	if !validStatus(status) {
		return nil, ErrValidationFailed
	}
	if err := s.store.LockAndUpdateStatus(ctx, id, status, s.now().Format(timeLayout)); err != nil {
		return nil, err
	}
	if err := s.forgetCredentialCache(ctx, id); err != nil {
		return nil, err
	}
	return s.Detail(ctx, id)
}

// ResetSecret generates a new app_secret (app_key unchanged), overwrites it
// inside the Store's row-lock transaction, precisely invalidates the credential
// cache and returns the app view with the one-shot plaintext. The old secret is
// immediately invalid (v11 取舍 7); only its protected replacement is persisted.
func (s *Service) ResetSecret(ctx context.Context, id uint64) (*OpenApp, error) {
	plainSecret, err := randomHex(s.random, AppSecretBytes)
	if err != nil {
		return nil, err
	}
	protected, err := s.protector.Protect(ctx, plainSecret)
	if err != nil {
		return nil, err
	}
	if err := s.store.LockAndResetSecret(ctx, id, protected, s.now().Format(timeLayout)); err != nil {
		return nil, err
	}
	if err := s.forgetCredentialCache(ctx, id); err != nil {
		return nil, err
	}

	out, err := s.Detail(ctx, id)
	if err != nil {
		return nil, err
	}
	out.AppSecret = plainSecret
	return out, nil
}

// Delete hard-deletes the row inside the Store's row-lock transaction and
// precisely invalidates the credential cache. It returns ErrNotFound for a
// missing id.
func (s *Service) Delete(ctx context.Context, id uint64) error {
	if err := s.store.LockAndDelete(ctx, id); err != nil {
		return err
	}
	return s.forgetCredentialCache(ctx, id)
}

// forgetCredentialCache performs the post-commit exact invalidation. It runs
// on a context detached from the caller's cancellation/deadline (bounded by a
// short timeout) so a client disconnect racing with the commit cannot silently
// skip invalidation and leave a disabled/deleted/rotated credential authorized
// until the cache TTL expires. A cache failure is surfaced (internal_error)
// instead of silently claiming the write took effect.
func (s *Service) forgetCredentialCache(ctx context.Context, id uint64) error {
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if err := s.cache.Forget(fctx, id); err != nil {
		return fmt.Errorf("%w: credential cache invalidation for id %d: %w", ErrInternal, id, err)
	}
	return nil
}

// GetEffective returns the cache-backed auth view (v11 getEffective): a cache
// hit returns without touching the DB; a miss (or cache read failure) reads the
// DB and repopulates the cache. app_secret is never part of this view, so the
// plaintext never enters the shared cache. The entry is precisely invalidated
// by every write.
func (s *Service) GetEffective(ctx context.Context, id uint64) (*EffectiveCredential, error) {
	if cached, ok, _ := s.cache.Get(ctx, id); ok {
		return cached, nil
	}

	row, err := s.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	e := &EffectiveCredential{
		ID:         row.ID,
		Status:     row.Status,
		Scope:      append([]string(nil), row.Scope...),
		DailyQuota: row.DailyQuota,
	}
	// A cache write failure is non-fatal: the view is correct, just not cached.
	_ = s.cache.Put(ctx, id, e)
	return e, nil
}

// format projects a persisted Row into the admin-facing OpenApp view. AppSecret
// is always SecretMask here — the protected representation is never surfaced,
// only the one-shot plaintext path (Create/ResetSecret) overrides it.
func format(r *Row) *OpenApp {
	out := &OpenApp{
		ID:           r.ID,
		Name:         r.Name,
		AppKey:       r.AppKey,
		AppSecret:    SecretMask,
		Status:       r.Status,
		Scope:        append([]string(nil), r.Scope...),
		DailyQuota:   r.DailyQuota,
		Remark:       r.Remark,
		LastCalledAt: nil,
		CreatedAt:    r.CreatedAt,
		UpdatedAt:    r.UpdatedAt,
	}
	if r.LastCalledAt != nil {
		v := *r.LastCalledAt
		out.LastCalledAt = &v
	}
	return out
}

// paginate slices rows for a 1-indexed page of perPage items, mirroring the
// coupon slice: a page past the end returns nil; page or perPage below 1 return
// nil (the HTTP adapter enforces page>=1, per_page in [1,100]).
func paginate(rows []Row, page, perPage int) []Row {
	if page < 1 || perPage < 1 {
		return nil
	}
	start := (page - 1) * perPage
	if start >= len(rows) {
		return nil
	}
	end := start + perPage
	if end > len(rows) {
		end = len(rows)
	}
	return rows[start:end]
}

// buildPatch validates each provided UpdateInput field and returns the patch.
func buildPatch(in UpdateInput) (Patch, error) {
	var p Patch
	if in.Name != nil {
		v, err := validateGuardedString(*in.Name, NameMaxLength, true)
		if err != nil {
			return Patch{}, err
		}
		p.Name = &v
	}
	if in.Scope != nil {
		v, err := validateScopes(*in.Scope)
		if err != nil {
			return Patch{}, err
		}
		p.Scope = &v
	}
	if in.DailyQuota != nil {
		if err := validateQuota(*in.DailyQuota); err != nil {
			return Patch{}, err
		}
		p.DailyQuota = in.DailyQuota
	}
	if in.Remark != nil {
		v, err := validateGuardedString(*in.Remark, RemarkMaxLength, false)
		if err != nil {
			return Patch{}, err
		}
		p.Remark = &v
	}
	return p, nil
}

// validateGuardedString mirrors v11 assertGuardedString: trim, then reject an
// empty required value, an over-length value (runes) or a value carrying a
// disallowed control/format character.
func validateGuardedString(value string, maxLen int, required bool) (string, error) {
	value = strings.TrimSpace(value)
	if required && value == "" {
		return "", ErrValidationFailed
	}
	if runeLen(value) > maxLen {
		return "", ErrValidationFailed
	}
	if hasDisallowedChar(value) {
		return "", ErrValidationFailed
	}
	return value, nil
}

// validateScopes mirrors v11 assertScopes: every scope must be a known whitelist
// value; duplicates collapse preserving first-occurrence order.
func validateScopes(scopes []string) ([]string, error) {
	out := make([]string, 0, len(scopes))
	seen := make(map[string]struct{}, len(scopes))
	for _, sc := range scopes {
		if !IsKnownScope(sc) {
			return nil, ErrValidationFailed
		}
		if _, dup := seen[sc]; dup {
			continue
		}
		seen[sc] = struct{}{}
		out = append(out, sc)
	}
	return out, nil
}

// validateQuota mirrors v11 assertQuota (strictUint): a non-negative integer
// only (0 = unlimited). The int type already excludes floats/strings at the
// JSON boundary; only the sign is checked here.
func validateQuota(q int) error {
	if q < 0 {
		return ErrValidationFailed
	}
	return nil
}

// validStatus reports whether status is one of the two open_app.status states.
func validStatus(status int8) bool {
	return status == StatusDisabled || status == StatusEnabled
}
