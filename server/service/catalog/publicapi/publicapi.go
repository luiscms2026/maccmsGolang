// Package publicapi implements the D03 front-site public API slice: the
// public read model (list / detail / page) for the six content entities
// (art, manga, actor, role, topic, website) plus the anonymous counting and
// voting endpoints (hit / digg / score) and the article/manga password
// verification with unlock evidence.
//
// It mirrors v11 ArtPublicService (app/common/service/ArtPublicService.php),
// ArtCounterService (ArtCounterService.php), ContentVoteService
// (ContentVoteService.php) and PasswordUnlockService (PasswordUnlockService.php)
// for the acceptance surface of task N035 (reference/domains/03-catalog.md A5):
//
//   - GET /api/arts|mangas|actors|roles|topics|websites — public list with
//     pagination, only publicly visible rows (status=1 AND recycled_at IS
//     NULL);
//   - GET /api/{kind}s/{id} — public detail, invisible/missing -> not_found;
//   - GET /api/arts/{id}/pages/{page} — single article page (art only);
//   - POST /api/{kind}s/{id}/hit — hit count, visible -> success snapshot,
//     invisible/missing -> not_found;
//   - POST /api/{kind}s/{id}/digg|score — anonymous vote/score, idempotent
//     (one identity one vote: re-submitting the same direction/score does not
//     double-count, a changed vote swaps); vote visibility excludes only the
//     recycle bin (recycled_at IS NULL) — pending/hidden (status=0) rows are
//     still accepted, matching v11 ContentVoteService;
//   - POST /api/{kind}s/{id}/password — password verification for art/manga,
//     writes unlock evidence keyed by identity.
//
// The package is self-contained: persistence is expressed through the Store
// interface so a later GORM + Valkey adapter can plug the `art`/`manga`/
// `actor`/`role`/`topic`/`website` tables and the vote/unlock state without
// touching this package. Tests run against the in-memory store with synthetic
// values only; no database, network or real data is involved.
//
// Out of scope for this slice and left to cross-domain wiring (unwired):
//
//   - member-group visibility filtering (PopedomFilterService) and access
//     control (UserAccessService) — D08;
//   - the points/content-unlock purchase state (`purchase`, per-page pricing)
//     — D09 trade;
//   - the search read model (Meili keyword recall for `wd`) — D04;
//   - the category-visibility filtering (TypeVisibilityService) beyond the
//     status/recycled_at rule — injectable via the DisabledTypeIDs hook;
//   - the Valkey read-through cache, the 30-second / fixed-window rate
//     limiting (too_many_requests) and the async counter-buffer flush — the
//     integrator's concern; this slice keeps counters on the row and applies
//     them synchronously and atomically through the Store.
package publicapi

import (
	"errors"
	"time"
)

// Kind identifies one of the six public content entities. Its value is the
// v11 module id (mid), matching ContentVoteService::MID so the vote state and
// the content_tag/content_class relation tables share the same numbering.
type Kind int8

const (
	// KindArt is the article module (mid=2).
	KindArt Kind = 2
	// KindTopic is the topic module (mid=3).
	KindTopic Kind = 3
	// KindActor is the actor module (mid=8).
	KindActor Kind = 8
	// KindRole is the role module (mid=9).
	KindRole Kind = 9
	// KindWebsite is the website-directory module (mid=11).
	KindWebsite Kind = 11
	// KindManga is the manga module (mid=12).
	KindManga Kind = 12
)

// String returns the wire name of the kind (the v11 path segment, e.g. "art").
func (k Kind) String() string {
	switch k {
	case KindArt:
		return "art"
	case KindTopic:
		return "topic"
	case KindActor:
		return "actor"
	case KindRole:
		return "role"
	case KindWebsite:
		return "website"
	case KindManga:
		return "manga"
	default:
		return "unknown"
	}
}

// Valid reports whether k is one of the six public content kinds.
func (k Kind) Valid() bool {
	switch k {
	case KindArt, KindTopic, KindActor, KindRole, KindWebsite, KindManga:
		return true
	default:
		return false
	}
}

// HasPassword reports whether the kind carries a `pwd` column and therefore
// supports the password-verification endpoint (v11 PasswordUnlockService::
// TARGETS: art:view and manga:view; vod lives in the D02 domain).
func (k Kind) HasPassword() bool {
	return k == KindArt || k == KindManga
}

// HasPages reports whether the kind exposes the `/pages/{page}` read endpoint
// (art only; manga exposes chapters instead, which is out of this slice).
func (k Kind) HasPages() bool {
	return k == KindArt
}

// Action is the vote/score state dimension. v11 ContentVoteService stores the
// digg direction and the score value as two independent pieces of state
// (user_record.type 6=顶踩, 7=评分) for the same (kind, id, identity).
type Action int8

const (
	// ActionDigg is the top/tread vote (stored value 0=down, 1=up).
	ActionDigg Action = iota + 1
	// ActionScore is the rating (stored value is the submitted score).
	ActionScore
)

// Direction is the submitted digg direction.
type Direction string

const (
	// DirectionUp is 顶 (up).
	DirectionUp Direction = "up"
	// DirectionDown is 踩 (down).
	DirectionDown Direction = "down"
	// DirectionCancel removes the identity's previous digg (v11 `cancel`,
	// issue #2304).
	DirectionCancel Direction = "cancel"
)

// Machine codes carried by this package's errors. They match the v11 error
// strings so the HTTP adapter can map them 1:1 to responses (not_found -> 404,
// validation_failed / password_incorrect / password_not_required -> 422,
// too_many_requests -> 429, dependency_unavailable -> 503).
const (
	CodeNotFound              = "not_found"
	CodeValidationFailed      = "validation_failed"
	CodePasswordIncorrect     = "password_incorrect"
	CodePasswordNotRequired   = "password_not_required"
	CodeTooManyRequests       = "too_many_requests"
	CodeDependencyUnavailable = "dependency_unavailable"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	// ErrNotFound corresponds to v11 `not_found`: a missing or publicly
	// invisible row, or an out-of-range article page.
	ErrNotFound = errors.New("publicapi: not_found")
	// ErrValidationFailed corresponds to v11 `validation_failed`: an invalid
	// direction/score/query parameter or an unsupported kind/action.
	ErrValidationFailed = errors.New("publicapi: validation_failed")
	// ErrPasswordIncorrect corresponds to v11 `password_incorrect`: the
	// submitted pwd does not match the stored value.
	ErrPasswordIncorrect = errors.New("publicapi: password_incorrect")
	// ErrPasswordNotRequired corresponds to v11 `password_not_required`: the
	// row has no password set.
	ErrPasswordNotRequired = errors.New("publicapi: password_not_required")
	// ErrTooManyRequests corresponds to v11 `too_many_requests`: the identity
	// re-submitted within the rate window (unwired here; reserved for the
	// integrator's rate limiter).
	ErrTooManyRequests = errors.New("publicapi: too_many_requests")
	// ErrDependencyUnavailable corresponds to v11 `dependency_unavailable`
	// (503): a required dependency (Valkey for vote/unlock state) failed.
	ErrDependencyUnavailable = errors.New("publicapi: dependency_unavailable")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrPasswordIncorrect):
		return CodePasswordIncorrect
	case errors.Is(err, ErrPasswordNotRequired):
		return CodePasswordNotRequired
	case errors.Is(err, ErrTooManyRequests):
		return CodeTooManyRequests
	case errors.Is(err, ErrDependencyUnavailable):
		return CodeDependencyUnavailable
	default:
		return ""
	}
}

// Row is the full main-table row the public read/count/vote paths need. It is
// the shared view across the six kinds; entity-specific columns beyond these
// (pic, author, remarks, …) are not modelled here and stay with the
// integrator's HTTP projection. RecycledAt is the v11 soft-delete marker
// (`recycled_at`): non-nil means the row is in the recycle bin.
type Row struct {
	Kind       Kind
	ID         int32
	TypeID     int32
	TypeID1    int32
	Level      int8
	Name       string
	Sub        string
	En         string
	Status     int8
	RecycledAt *time.Time
	Hits       int32
	HitsDay    int32
	HitsWeek   int32
	HitsMonth  int32
	Up         int32
	Down       int32
	ScoreAll   int32
	ScoreNum   int32
	Pwd        string
	Title      string
	Note       string
	Content    string
	UpdatedAt  time.Time
}

// Recycled reports whether the row is in the recycle bin.
func (r Row) Recycled() bool { return r.RecycledAt != nil }

// Visible reports whether the row is publicly visible: status=1 and not
// recycled (v11 visibleQuery: `status=1 AND recycled_at IS NULL`).
func (r Row) Visible() bool { return r.Status == 1 && r.RecycledAt == nil }

// PwdSet reports whether the row carries a non-empty password.
func (r Row) PwdSet() bool { return r.Pwd != "" }

// Score returns the displayed score, the average of ScoreAll over ScoreNum
// (0 when no score has been submitted), mirroring v11's flush-time `score =
// score_all / score_num`.
func (r Row) Score() float64 {
	if r.ScoreNum <= 0 {
		return 0
	}
	return float64(r.ScoreAll) / float64(r.ScoreNum)
}

// Item is one public list item (v11 PublicArtListItem shape, minus the
// cross-domain fields). PageCount is derived from the art content column only
// (matching the admin list's page_count expression); it is always 0 for the
// non-page kinds.
type Item struct {
	ID        int32
	TypeID    int32
	Name      string
	Sub       string
	En        string
	Hits      int32
	HitsDay   int32
	HitsWeek  int32
	HitsMonth int32
	Up        int32
	Down      int32
	Score     float64
	ScoreNum  int32
	PageCount int32
	UpdatedAt time.Time
}

// Detail is the public detail view. Restricted reports the identity-dependent
// password lock only (member-group and points dimensions are D08/D09 and stay
// unwired): true when the row has a password and the identity has not unlocked
// it. For art, Pages carries the per-page descriptors (without bodies); for the
// other kinds it is nil.
type Detail struct {
	Item
	PwdSet     bool
	Restricted bool
	Pages      []PageMeta
}

// PageMeta is the identity-independent per-page descriptor (article.Meta).
type PageMeta struct {
	Page  int
	Title string
}

// ArticlePage is the single article page read view (article.Page), re-exported
// so callers of this package do not need the article import for the page type.
type ArticlePage struct {
	Page       int
	PageCount  int
	Title      string
	Note       string
	Content    string
	Restricted bool
	Prev       *int
	Next       *int
}

// HitSnapshot is the post-increment hit snapshot returned by a successful hit
// (v11 ArtCounterService::hit's four counters).
type HitSnapshot struct {
	Hits      int32
	HitsDay   int32
	HitsWeek  int32
	HitsMonth int32
}

// ListFilter is the public list filter set. Nil pointers mean "no filter".
// TypeID matches either type_id or type_id_1 (the v11 list-page semantics).
type ListFilter struct {
	TypeID *int32
	Level  *int8
	Wd     *string
}

// ListQuery is the pagination/ordering part of List. Page is 1-based; PerPage
// is the page size. Order is one of "" (updated_at, the default), "time",
// "id", "hits", "hits_day", "hits_week", "hits_month", "score", "up", "down".
// Sort is "" (desc) or "asc".
type ListQuery struct {
	Page    int
	PerPage int
	Order   string
	Sort    string
}

// ListResult is the paginated public list result.
type ListResult struct {
	Items   []Item
	Total   int64
	Page    int
	PerPage int
}

// VoteDelta reports the counter delta applied by a digg submission, for
// observability (the HTTP adapter responds 204 with no body either way).
type VoteDelta struct {
	Up   int32
	Down int32
}

// ScoreDelta reports the counter delta applied by a score submission.
type ScoreDelta struct {
	ScoreAll int32
	ScoreNum int32
}
