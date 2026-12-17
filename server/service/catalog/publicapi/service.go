package publicapi

import (
	"context"
	"crypto/subtle"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/article"
)

// unlockTTL is the password-unlock evidence lifetime, matching v11
// PasswordUnlockService::UNLOCK_TTL (7200s, the same order of magnitude as the
// front-site member token TTL).
const unlockTTL = 7200 * time.Second

// maxScoreValue is the physical upper bound of the `score_all` column
// (mediumint unsigned), mirroring v11 ScoreRequestValidate's 1..16777215
// range.
const maxScoreValue = 16777215

// pwdMaxLen is the `pwd` column width (varchar(10)) shared by art/manga,
// mirroring PasswordVerifyValidate's max:10 check.
const pwdMaxLen = 10

// Service implements the D03 front-site public API slice: public read,
// anonymous hit counting, idempotent digg/score voting and password
// verification.
type Service struct {
	store Store
}

// New returns a Service backed by store.
func New(store Store) *Service {
	return &Service{store: store}
}

// List returns the public page for kind. The query and filter are validated
// first (v11 ArtPublicListValidate ranges); an invalid value yields
// ErrValidationFailed.
func (s *Service) List(ctx context.Context, kind Kind, f ListFilter, q ListQuery) (ListResult, error) {
	if !kind.Valid() {
		return ListResult{}, ErrValidationFailed
	}
	if err := validateQuery(q); err != nil {
		return ListResult{}, err
	}
	if err := validateFilter(f); err != nil {
		return ListResult{}, err
	}
	return s.store.List(ctx, kind, f, q)
}

// Detail returns the public detail view for kind by id, resolved for identity.
// A missing or publicly invisible row yields ErrNotFound. For art the Pages
// descriptors are filled from the article model; for the other kinds Pages is
// nil. Restricted reports the password lock only (member-group and points
// dimensions are D08/D09 and unwired here).
func (s *Service) Detail(ctx context.Context, kind Kind, id int32, identity string) (*Detail, error) {
	if !kind.Valid() {
		return nil, ErrValidationFailed
	}
	row, err := s.store.FindPublic(ctx, kind, id)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ErrNotFound
	}

	restricted, err := s.restricted(ctx, kind, id, row, identity)
	if err != nil {
		return nil, err
	}

	d := &Detail{
		Item:       itemFromRow(*row),
		PwdSet:     row.PwdSet(),
		Restricted: restricted,
	}
	if kind == KindArt {
		m := article.New(row.Title, row.Note, row.Content, false)
		meta := m.Meta()
		d.Pages = make([]PageMeta, len(meta))
		for i, mm := range meta {
			d.Pages[i] = PageMeta{Page: mm.Page, Title: mm.Title}
		}
	}
	return d, nil
}

// ArticlePage returns the single article page (GET /api/arts/{id}/pages/{page}).
// A missing/invisible article or an out-of-range page both yield ErrNotFound
// (v11 does not distinguish them). restricted blanks note/content but keeps
// the title and prev/next.
func (s *Service) ArticlePage(ctx context.Context, id int32, page int, identity string) (*ArticlePage, error) {
	row, err := s.store.FindPublic(ctx, KindArt, id)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ErrNotFound
	}
	restricted, err := s.restricted(ctx, KindArt, id, row, identity)
	if err != nil {
		return nil, err
	}

	m := article.New(row.Title, row.Note, row.Content, false)
	p, ok := m.Page(page, restricted)
	if !ok {
		return nil, ErrNotFound
	}
	return &ArticlePage{
		Page:       p.Page,
		PageCount:  p.PageCount,
		Title:      p.Title,
		Note:       p.Note,
		Content:    p.Content,
		Restricted: p.Restricted,
		Prev:       p.Prev,
		Next:       p.Next,
	}, nil
}

// Hit increments the four hit counters for a publicly visible row and returns
// the post-increment snapshot. An invisible or missing row yields ErrNotFound
// (v11 ArtCounterService::isVisible checks status=1 and recycled_at IS NULL,
// and does not distinguish "exists but invisible" from "missing").
func (s *Service) Hit(ctx context.Context, kind Kind, id int32) (*HitSnapshot, error) {
	if !kind.Valid() {
		return nil, ErrValidationFailed
	}
	snap, ok, err := s.store.IncrementHits(ctx, kind, id)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrNotFound
	}
	return &snap, nil
}

// Digg applies an anonymous top/tread vote for the identity. It is idempotent:
// re-submitting the same direction returns a zero delta and does not
// double-count; submitting the opposite direction swaps (old -1, new +1);
// DirectionCancel clears the identity's previous vote. A recycled or missing
// row yields ErrNotFound; a pending/hidden (status=0) row still accepts the
// vote, matching v11 ContentVoteService which excludes only the recycle bin.
func (s *Service) Digg(ctx context.Context, kind Kind, id int32, direction Direction, identity string) (VoteDelta, error) {
	if !kind.Valid() {
		return VoteDelta{}, ErrValidationFailed
	}
	switch direction {
	case DirectionCancel:
		return s.cancelDigg(ctx, kind, id, identity)
	case DirectionUp, DirectionDown:
	default:
		return VoteDelta{}, ErrValidationFailed
	}

	newValue := int32(0)
	if direction == DirectionUp {
		newValue = 1
	}

	old, ok, err := s.store.Vote(ctx, kind, id, ActionDigg, identity, newValue)
	if err != nil {
		return VoteDelta{}, err
	}
	if !ok {
		return VoteDelta{}, ErrNotFound
	}
	return diggDelta(old, newValue), nil
}

func (s *Service) cancelDigg(ctx context.Context, kind Kind, id int32, identity string) (VoteDelta, error) {
	old, ok, err := s.store.ClearVote(ctx, kind, id, identity)
	if err != nil {
		return VoteDelta{}, err
	}
	if !ok {
		return VoteDelta{}, ErrNotFound
	}
	if old == nil {
		return VoteDelta{}, nil
	}
	if *old == 1 {
		return VoteDelta{Up: -1}, nil
	}
	return VoteDelta{Down: -1}, nil
}

// Score applies an anonymous rating for the identity. It is idempotent:
// re-submitting the same score returns a zero delta; a changed score moves
// score_all by (new - old) without re-counting score_num. The value must be a
// positive integer up to maxScoreValue (v11 ScoreRequestValidate).
func (s *Service) Score(ctx context.Context, kind Kind, id int32, value int32, identity string) (ScoreDelta, error) {
	if !kind.Valid() {
		return ScoreDelta{}, ErrValidationFailed
	}
	if value < 1 || value > maxScoreValue {
		return ScoreDelta{}, ErrValidationFailed
	}

	old, ok, err := s.store.Vote(ctx, kind, id, ActionScore, identity, value)
	if err != nil {
		return ScoreDelta{}, err
	}
	if !ok {
		return ScoreDelta{}, ErrNotFound
	}
	return scoreDelta(old, value), nil
}

// VerifyPassword validates the submitted password against the row's `pwd`
// column and, on match, writes the unlock evidence for (kind, id, identity).
// Only art and manga carry a password (ErrValidationFailed otherwise). A
// missing or recycled row yields ErrNotFound; an empty stored password yields
// ErrPasswordNotRequired; a mismatch yields ErrPasswordIncorrect. The 5-second
// interval and optional attempt-limit rate limiting are reserved for the
// integrator (see the package doc).
func (s *Service) VerifyPassword(ctx context.Context, kind Kind, id int32, pwd string, identity string) error {
	if !kind.HasPassword() {
		return ErrValidationFailed
	}
	if pwd == "" || len(pwd) > pwdMaxLen {
		return ErrValidationFailed
	}

	stored, exists, err := s.store.FindPassword(ctx, kind, id)
	if err != nil {
		return err
	}
	if !exists {
		return ErrNotFound
	}
	if stored == "" {
		return ErrPasswordNotRequired
	}
	if subtle.ConstantTimeCompare([]byte(stored), []byte(pwd)) != 1 {
		return ErrPasswordIncorrect
	}

	return s.store.SetUnlock(ctx, kind, id, identity, unlockTTL)
}

// IsUnlocked reports whether the identity holds a non-expired unlock evidence
// for (kind, id).
func (s *Service) IsUnlocked(ctx context.Context, kind Kind, id int32, identity string) (bool, error) {
	if !kind.Valid() {
		return false, ErrValidationFailed
	}
	return s.store.IsUnlocked(ctx, kind, id, identity)
}

// restricted reports the identity-dependent password lock: true when the row
// has a password and the identity has not unlocked it. Member-group and points
// dimensions (D08/D09) are not modelled and therefore never restrict here.
func (s *Service) restricted(ctx context.Context, kind Kind, id int32, row *Row, identity string) (bool, error) {
	if !row.PwdSet() {
		return false, nil
	}
	unlocked, err := s.store.IsUnlocked(ctx, kind, id, identity)
	if err != nil {
		return false, err
	}
	return !unlocked, nil
}

// diggDelta derives the reported counter delta from the previous stored value
// and the new direction value.
func diggDelta(old *int32, newValue int32) VoteDelta {
	if old == nil {
		if newValue == 1 {
			return VoteDelta{Up: 1}
		}
		return VoteDelta{Down: 1}
	}
	if *old == newValue {
		return VoteDelta{}
	}
	d := VoteDelta{}
	if *old == 1 {
		d.Up = -1
	} else {
		d.Down = -1
	}
	if newValue == 1 {
		d.Up++
	} else {
		d.Down++
	}
	return d
}

// scoreDelta derives the reported counter delta from the previous stored value
// and the new score.
func scoreDelta(old *int32, value int32) ScoreDelta {
	if old == nil {
		return ScoreDelta{ScoreAll: value, ScoreNum: 1}
	}
	if *old == value {
		return ScoreDelta{}
	}
	return ScoreDelta{ScoreAll: value - *old}
}

// validateQuery mirrors the ArtPublicListValidate ranges: page >= 1,
// per_page 1..100, order in the allowed set, sort in {asc, desc} (empty = the
// default desc).
func validateQuery(q ListQuery) error {
	if q.Page < 1 {
		return ErrValidationFailed
	}
	if q.PerPage < 1 || q.PerPage > 100 {
		return ErrValidationFailed
	}
	if !validOrder(q.Order) {
		return ErrValidationFailed
	}
	if q.Sort != "" && q.Sort != "asc" && q.Sort != "desc" {
		return ErrValidationFailed
	}
	return nil
}

// validOrder reports whether order is one of the v11 list order values (the
// random "rnd" order is intentionally excluded: it is the integrator's
// cache-busting concern).
func validOrder(order string) bool {
	switch order {
	case "", "time", "time_add", "id", "hits", "hits_day", "hits_week", "hits_month", "score", "up", "down":
		return true
	default:
		return false
	}
}

// validateFilter mirrors the list filter ranges: type_id > 0, level 0..9.
func validateFilter(f ListFilter) error {
	if f.TypeID != nil && *f.TypeID <= 0 {
		return ErrValidationFailed
	}
	if f.Level != nil && (*f.Level < 0 || *f.Level > 9) {
		return ErrValidationFailed
	}
	return nil
}
