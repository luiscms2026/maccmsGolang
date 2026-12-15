// Package collectcfg implements the D10 资源站配置 CRUD 与校验 slice: the
// v11 CollectService create/update/delete partial-update semantics together
// with the field validation performed before persisting a resource-station
// (`collect`) row
// (app/common/service/collect/CollectService.php:132,142,147,512,637,684,696).
//
// The slice reproduces v11 faithfully:
//
//   - partial update: only keys present in the payload are validated and
//     written; every other field keeps the stored value (create fills the
//     documented defaults);
//   - `mid` restricted to [1,2,8,9,11,12]; `type` restricted to 1=JSON /
//     2=XML; extended mids (8=actor, 9=role, 11=website) force type=1 and
//     clear filter/filter_from/filter_year/urlrole (any submitted values for
//     those four fields are ignored, never validated);
//   - `url` must be an absolute http(s) URL (assertUrl, :512);
//   - `inrule`/`uprule` letters are validated against the per-mid letter
//     table (assertRuleLetters, :637), and a mid change re-validates the
//     stored letters against the new table;
//   - `filter_from` is the player/downloader source-group `flag` whitelist
//     (assertFilterFromFlags), `^[A-Za-z0-9_-]{1,30}$`, at most 50;
//   - `appkey` is an outbound secret: reads return the fixed mask and a
//     placeholder-string write is treated as "unchanged" so the admin form's
//     round-trip never overwrites the real key (SecretMask::hide/isMask,
//     :684,696).
//
// The package is self-contained: persistence is expressed through the Store
// interface so a later GORM adapter can plug the `collect` table without
// touching this package. The per-mid rule-letter tables are reused from the
// sibling dedupe package (CollectRuleLetters's single source in the Go tree),
// so they are not duplicated here. Tests run against the in-memory store with
// synthetic values only; no database, network or real credentials are
// involved.
//
// Out of scope for this slice and left to later slices / the integrator: the
// classification binding writes (bindMany/bindMissing/unbind — the binding
// package), the connection probe and health recording (recordCheckResult),
// the collect-run state machine, and the test-connection/remote-browse HTTP
// endpoints. The check_status/checked_at/check_latency_ms/check_error columns
// are read-only in this slice (written only by recordCheckResult elsewhere).
package collectcfg

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/dedupe"
)

// Machine codes carried by this package's errors. They match the v11 error
// strings so the HTTP adapter can map them 1:1 to 404/422 responses.
const (
	CodeValidation = "validation_failed" // v11 ErrorCode::ValidationFailed, HTTP 422
	CodeNotFound   = "not_found"         // v11 ErrorCode::NotFound, HTTP 404
)

// Sentinel errors. They are returned directly (unwrapped) or wrapped with
// fmt.Errorf("%w", ...) so callers can use errors.Is; Code maps them back to
// their v11 machine codes.
var (
	ErrValidation = errors.New("collectcfg: validation_failed")
	ErrNotFound   = errors.New("collectcfg: not_found")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrValidation):
		return CodeValidation
	default:
		return ""
	}
}

// SecretMask is the fixed placeholder returned for a non-empty appkey, and the
// string an admin write must treat as "unchanged". It is a constant-length
// placeholder that never leaks the real key or its length (v11
// SecretMask::MASK). It must stay byte-identical to the mask used by the D01
// settings slice and ext_provider.conf.appkey.
const SecretMask = "********"

// Type values for the collect.type column: 1=JSON, 2=XML.
const (
	TypeJSON = 1
	TypeXML  = 2
)

// AllowedMids mirrors v11 CollectService::ALLOWED_MID.
var AllowedMids = []int{
	int(dedupe.MidVod), int(dedupe.MidArt), int(dedupe.MidActor),
	int(dedupe.MidRole), int(dedupe.MidWebsite), int(dedupe.MidManga),
}

// ExtendedMids are the content types that force type=1 and clear the
// filter/filter_from/filter_year/urlrole fields (v11 `$isExtended`).
var ExtendedMids = []int{
	int(dedupe.MidActor), int(dedupe.MidRole), int(dedupe.MidWebsite),
}

// Field bounds mirrored from v11 CollectService private constants.
const (
	nameMaxLength    = 60
	urlMaxLength     = 255
	appFieldMax      = 60
	paramMaxLength   = 255
	filterFlagMaxLen = 30
	maxFilterFlags   = 50
	maxFilterYears   = 200
	minYear          = 1900
	maxYear          = 2100
)

// Check status values for the read-only check_status column (v11
// CollectCheckStatus): Unknown is the historical initial value; this slice
// never writes Ok/Failed (that is recordCheckResult's job).
const (
	CheckStatusUnknown = 0
	CheckStatusOk      = 1
	CheckStatusFailed  = 2
)

// filterFlagRe mirrors v11 assertFilterFromFlags: the player/downloader source
// group `flag` whitelist, same shape as Player.code.
var filterFlagRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,30}$`)

// Write is the create/update payload. A non-nil pointer field is "present": it
// is validated and written. A nil field is "absent": on create it receives the
// documented default, on update it keeps the stored value (partial update).
// This mirrors v11's array_key_exists-based `$data` handling.
type Write struct {
	Name       *string
	URL        *string
	Type       *int
	Mid        *int
	AppID      *string
	AppKey     *string
	Param      *string
	Filter     *int
	FilterFrom *[]string
	FilterYear *[]int
	Opt        *int
	SyncPicOpt *int
	InRule     *[]string
	UpRule     *[]string
	URLRole    *int
}

// Row is a fully-materialized collect record (the stored representation).
// AppKey holds the plaintext secret; the admin-facing Item masks it.
type Row struct {
	ID             int64
	Name           string
	URL            string
	Type           int
	Mid            int
	AppID          string
	AppKey         string
	Param          string
	Filter         int
	FilterFrom     []string
	FilterYear     []int
	Opt            int
	SyncPicOpt     int
	Binding        map[string]int64
	InRule         []string
	UpRule         []string
	URLRole        int
	CheckStatus    int
	CheckedAt      *string
	CheckLatencyMs *int
	CheckError     string
	CreatedAt      string
	UpdatedAt      string
}

// Item is the admin-facing collect detail (v11 CollectService::format): the
// appkey is masked, JSON columns are decoded to slices, and the health-dot
// columns are surfaced. It is what Create/Update/Detail return.
type Item struct {
	ID             int64
	Name           string
	URL            string
	Type           int
	Mid            int
	AppID          string
	AppKey         string // masked: SecretMask when configured, "" when empty
	Param          string
	Filter         int
	FilterFrom     []string
	FilterYear     []int
	Opt            int
	SyncPicOpt     int
	Binding        map[string]int64
	InRule         []string
	UpRule         []string
	URLRole        int
	CheckStatus    int
	CheckedAt      *string
	CheckLatencyMs *int
	CheckError     string
	CreatedAt      string
	UpdatedAt      string
}

// Page is a paginated list result.
type Page struct {
	Items []Item
	Total int64
}

// Options carries the pure slice's injectable dependencies.
type Options struct {
	// Now returns the current wall-clock time as "2006-01-02 15:04:05" for
	// created_at/updated_at. A nil Now (or the zero Options) is used by
	// adapters that let the persistence layer own timestamps; the in-memory
	// store falls back to time.Now.
	Now func() string
	// DefaultInRule/DefaultUpRule return the config-provided default rule
	// letters for a non-extended mid (v11 `provide.ingest_inrule_<type>` /
	// `ingest_uprule_<type>`). Extended mids (8/9/11) use fixed defaults and
	// never consult these. Nil funcs yield an empty default, matching v11's
	// "(array)$value" fallback when the config key is absent.
	DefaultInRule func(mid int) []string
	DefaultUpRule func(mid int) []string
}

// Store is the persistence boundary for the collect table. A GORM adapter
// implements it in production; MemoryStore backs tests and local dev. The
// adapter owns the surrounding transaction and row lock: v11 wraps every
// create/update/delete in DeadlockRetry + Db::transaction with lock(true) on
// the row, so the read-modify-write for an update must run in one locked
// transaction.
type Store interface {
	// Find returns the raw row (plaintext AppKey) or ErrNotFound.
	Find(ctx context.Context, id int64) (*Row, error)
	// Insert persists a new row and returns its assigned id. The adapter owns
	// created_at/updated_at.
	Insert(ctx context.Context, row Row) (int64, error)
	// Update writes only the non-nil fields of patch and must return
	// ErrNotFound when the row does not exist. The adapter owns updated_at.
	Update(ctx context.Context, id int64, patch Write) error
	// Delete removes the row, or ErrNotFound when it does not exist.
	Delete(ctx context.Context, id int64) error
	// List returns rows newest-first (v11 orders by id desc), page is 1-based,
	// and the total count.
	List(ctx context.Context, page, perPage int) ([]Row, int64, error)
}

// Service implements the D10 collect configuration CRUD slice.
type Service struct {
	store Store
	opts  Options
}

// New returns a Service backed by the given store and options.
func New(store Store, opts Options) *Service {
	return &Service{store: store, opts: opts}
}

// List returns the collect rows newest-first, paginated, with the appkey
// masked.
func (s *Service) List(ctx context.Context, page, perPage int) (*Page, error) {
	rows, total, err := s.store.List(ctx, page, perPage)
	if err != nil {
		return nil, err
	}
	items := make([]Item, 0, len(rows))
	for i := range rows {
		items = append(items, *format(&rows[i]))
	}
	return &Page{Items: items, Total: total}, nil
}

// Detail returns the admin-facing detail (masked appkey) or ErrNotFound.
func (s *Service) Detail(ctx context.Context, id int64) (*Item, error) {
	row, err := s.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	return format(row), nil
}

// Create validates the payload and inserts a new collect row, returning the
// admin-facing detail (masked appkey).
func (s *Service) Create(ctx context.Context, w Write) (*Item, error) {
	row, err := s.persist(ctx, nil, w)
	if err != nil {
		return nil, err
	}
	return format(row), nil
}

// Update applies a partial update to the collect row (only present fields are
// written) and returns the admin-facing detail (masked appkey).
func (s *Service) Update(ctx context.Context, id int64, w Write) (*Item, error) {
	row, err := s.persist(ctx, &id, w)
	if err != nil {
		return nil, err
	}
	return format(row), nil
}

// Delete removes the collect row, or ErrNotFound when it does not exist.
func (s *Service) Delete(ctx context.Context, id int64) error {
	return s.store.Delete(ctx, id)
}

// persist implements the v11 CollectService::save/persist partial-update
// pipeline. It reads the existing row (for updates), resolves mid/type, applies
// the extended-mid override, validates every present field, then inserts or
// writes the changed fields only.
func (s *Service) persist(ctx context.Context, id *int64, w Write) (*Row, error) {
	isNew := id == nil

	var existing *Row
	if !isNew {
		var err error
		existing, err = s.store.Find(ctx, *id)
		if err != nil {
			return nil, err
		}
	}

	// Resolve and validate mid/type first (v11 does this before the extended
	// override so the extended requirement can reject type != 1).
	var mid, typ int
	if w.Mid != nil {
		if !isAllowedMid(*w.Mid) {
			return nil, fmt.Errorf("%w: mid must be one of [1,2,8,9,11,12], got %d", ErrValidation, *w.Mid)
		}
		mid = *w.Mid
	} else if isNew {
		return nil, fmt.Errorf("%w: mid is required", ErrValidation)
	} else {
		mid = existing.Mid
	}

	if w.Type != nil {
		if *w.Type != TypeJSON && *w.Type != TypeXML {
			return nil, fmt.Errorf("%w: type must be 1 (JSON) or 2 (XML), got %d", ErrValidation, *w.Type)
		}
		typ = *w.Type
	} else if isNew {
		return nil, fmt.Errorf("%w: type is required", ErrValidation)
	} else {
		typ = existing.Type
	}

	isExtended := isExtendedMid(mid)
	if isExtended && typ != TypeJSON {
		return nil, fmt.Errorf("%w: extended mid %d requires type=1", ErrValidation, mid)
	}
	midChanged := !isNew && mid != existing.Mid

	patch := Write{}

	// name (required on create).
	if w.Name != nil {
		n, err := validateGuardedString(*w.Name, nameMaxLength, true)
		if err != nil {
			return nil, err
		}
		patch.Name = &n
	} else if isNew {
		return nil, fmt.Errorf("%w: name is required", ErrValidation)
	}

	// url (required on create).
	if w.URL != nil {
		u, err := validateURL(*w.URL)
		if err != nil {
			return nil, err
		}
		patch.URL = &u
	} else if isNew {
		return nil, fmt.Errorf("%w: url is required", ErrValidation)
	}

	if w.Type != nil {
		t := typ
		patch.Type = &t
	}
	if w.Mid != nil {
		m := mid
		patch.Mid = &m
	}

	// appid: not a secret, never masked.
	if w.AppID != nil {
		v, err := validateGuardedString(*w.AppID, appFieldMax, false)
		if err != nil {
			return nil, err
		}
		patch.AppID = &v
	} else if isNew {
		v := ""
		patch.AppID = &v
	}

	// appkey: secret; a placeholder write is treated as unchanged.
	if w.AppKey != nil {
		if *w.AppKey != SecretMask {
			v, err := validateGuardedString(*w.AppKey, appFieldMax, false)
			if err != nil {
				return nil, err
			}
			patch.AppKey = &v
		}
	} else if isNew {
		v := ""
		patch.AppKey = &v
	}

	if w.Param != nil {
		v, err := validateGuardedString(*w.Param, paramMaxLength, false)
		if err != nil {
			return nil, err
		}
		patch.Param = &v
	} else if isNew {
		v := ""
		patch.Param = &v
	}

	// filter / filter_from / filter_year / urlrole: extended mids force the
	// empty value and ignore (never validate) whatever was submitted.
	if isExtended {
		f, ff, fy, u := 0, []string{}, []int{}, 0
		patch.Filter = &f
		patch.FilterFrom = &ff
		patch.FilterYear = &fy
		patch.URLRole = &u
	} else {
		if w.Filter != nil {
			if err := validateRange("filter", *w.Filter, 0, 3); err != nil {
				return nil, err
			}
			v := *w.Filter
			patch.Filter = &v
		} else if isNew {
			v := 0
			patch.Filter = &v
		}
		if w.FilterFrom != nil {
			v, err := validateFilterFromFlags(*w.FilterFrom)
			if err != nil {
				return nil, err
			}
			patch.FilterFrom = &v
		} else if isNew {
			v := []string{}
			patch.FilterFrom = &v
		}
		if w.FilterYear != nil {
			v, err := validateFilterYears(*w.FilterYear)
			if err != nil {
				return nil, err
			}
			patch.FilterYear = &v
		} else if isNew {
			v := []int{}
			patch.FilterYear = &v
		}
		if w.URLRole != nil {
			if err := validateRange("urlrole", *w.URLRole, 0, 1); err != nil {
				return nil, err
			}
			v := *w.URLRole
			patch.URLRole = &v
		} else if isNew {
			v := 0
			patch.URLRole = &v
		}
	}

	if w.Opt != nil {
		if err := validateRange("opt", *w.Opt, 0, 2); err != nil {
			return nil, err
		}
		v := *w.Opt
		patch.Opt = &v
	} else if isNew {
		v := 0
		patch.Opt = &v
	}

	if w.SyncPicOpt != nil {
		if err := validateRange("sync_pic_opt", *w.SyncPicOpt, 0, 2); err != nil {
			return nil, err
		}
		v := *w.SyncPicOpt
		patch.SyncPicOpt = &v
	} else if isNew {
		v := 0
		patch.SyncPicOpt = &v
	}

	// inrule/uprule: a mid change re-validates the stored letters against the
	// new mid's table; on create an absent rule gets the per-type default.
	if w.InRule != nil || midChanged {
		letters := []string(nil)
		if w.InRule != nil {
			letters = *w.InRule
		} else {
			letters = existing.InRule
		}
		v, err := validateRuleLetters(letters, dedupe.InruleLetters(dedupe.Mid(mid)))
		if err != nil {
			return nil, err
		}
		patch.InRule = &v
	} else if isNew {
		v := s.defaultRule(mid, false)
		patch.InRule = &v
	}

	if w.UpRule != nil || midChanged {
		letters := []string(nil)
		if w.UpRule != nil {
			letters = *w.UpRule
		} else {
			letters = existing.UpRule
		}
		v, err := validateRuleLetters(letters, dedupe.UpruleLetters(dedupe.Mid(mid)))
		if err != nil {
			return nil, err
		}
		patch.UpRule = &v
	} else if isNew {
		v := s.defaultRule(mid, true)
		patch.UpRule = &v
	}

	if isNew {
		row := Row{
			Name:        strVal(patch.Name),
			URL:         strVal(patch.URL),
			Type:        typ,
			Mid:         mid,
			AppID:       strVal(patch.AppID),
			AppKey:      strVal(patch.AppKey),
			Param:       strVal(patch.Param),
			Filter:      intVal(patch.Filter),
			FilterFrom:  strSliceVal(patch.FilterFrom),
			FilterYear:  intSliceVal(patch.FilterYear),
			Opt:         intVal(patch.Opt),
			SyncPicOpt:  intVal(patch.SyncPicOpt),
			Binding:     map[string]int64{},
			InRule:      strSliceVal(patch.InRule),
			UpRule:      strSliceVal(patch.UpRule),
			URLRole:     intVal(patch.URLRole),
			CheckStatus: CheckStatusUnknown,
		}
		newID, err := s.store.Insert(ctx, row)
		if err != nil {
			return nil, err
		}
		return s.store.Find(ctx, newID)
	}

	if err := s.store.Update(ctx, *id, patch); err != nil {
		return nil, err
	}
	return s.store.Find(ctx, *id)
}

// defaultRule returns the default inrule/uprule letters for mid. Extended mids
// use fixed defaults (v11 defaultRule); non-extended mids delegate to the
// injected config provider.
func (s *Service) defaultRule(mid int, up bool) []string {
	if isExtendedMid(mid) {
		if !up {
			return []string{"a"}
		}
		if mid == int(dedupe.MidActor) || mid == int(dedupe.MidRole) {
			return []string{"a", "b", "c"}
		}
		return []string{} // website
	}
	if up {
		if s.opts.DefaultUpRule != nil {
			return s.opts.DefaultUpRule(mid)
		}
		return []string{}
	}
	if s.opts.DefaultInRule != nil {
		return s.opts.DefaultInRule(mid)
	}
	return []string{}
}

func isAllowedMid(mid int) bool {
	for _, a := range AllowedMids {
		if a == mid {
			return true
		}
	}
	return false
}

func isExtendedMid(mid int) bool {
	for _, a := range ExtendedMids {
		if a == mid {
			return true
		}
	}
	return false
}

// format returns the admin-facing Item for a raw row, masking the appkey.
func format(row *Row) *Item {
	return &Item{
		ID:             row.ID,
		Name:           row.Name,
		URL:            row.URL,
		Type:           row.Type,
		Mid:            row.Mid,
		AppID:          row.AppID,
		AppKey:         maskAppKey(row.AppKey),
		Param:          row.Param,
		Filter:         row.Filter,
		FilterFrom:     row.FilterFrom,
		FilterYear:     row.FilterYear,
		Opt:            row.Opt,
		SyncPicOpt:     row.SyncPicOpt,
		Binding:        row.Binding,
		InRule:         row.InRule,
		UpRule:         row.UpRule,
		URLRole:        row.URLRole,
		CheckStatus:    row.CheckStatus,
		CheckedAt:      row.CheckedAt,
		CheckLatencyMs: row.CheckLatencyMs,
		CheckError:     row.CheckError,
		CreatedAt:      row.CreatedAt,
		UpdatedAt:      row.UpdatedAt,
	}
}

// maskAppKey mirrors v11 SecretMask::hide: non-empty -> fixed mask, empty stays
// empty (so the admin can distinguish configured from not configured).
func maskAppKey(v string) string {
	if v == "" {
		return ""
	}
	return SecretMask
}

// validateGuardedString mirrors v11 assertGuardedString: trim, require
// non-empty when required, cap rune length, and reject disallowed format
// characters.
func validateGuardedString(value string, maxLen int, required bool) (string, error) {
	v := strings.TrimSpace(value)
	if required && v == "" {
		return "", fmt.Errorf("%w: required string is empty", ErrValidation)
	}
	if utf8.RuneCountInString(v) > maxLen {
		return "", fmt.Errorf("%w: string exceeds %d characters", ErrValidation, maxLen)
	}
	if hasDisallowedChar(v) {
		return "", fmt.Errorf("%w: string contains disallowed format characters", ErrValidation)
	}
	return v, nil
}

// validateURL mirrors v11 assertUrl: an absolute http(s) URL, trimmed,
// non-empty, bounded, without disallowed format characters or whitespace.
func validateURL(value string) (string, error) {
	v := strings.TrimSpace(value)
	if v == "" {
		return "", fmt.Errorf("%w: url is empty", ErrValidation)
	}
	if utf8.RuneCountInString(v) > urlMaxLength {
		return "", fmt.Errorf("%w: url exceeds %d characters", ErrValidation, urlMaxLength)
	}
	if hasDisallowedChar(v) {
		return "", fmt.Errorf("%w: url contains disallowed format characters", ErrValidation)
	}
	if strings.IndexFunc(v, unicode.IsSpace) >= 0 {
		return "", fmt.Errorf("%w: url must not contain whitespace", ErrValidation)
	}
	u, err := url.Parse(v)
	if err != nil {
		return "", fmt.Errorf("%w: invalid url: %v", ErrValidation, err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("%w: url must be an absolute http(s) URL", ErrValidation)
	}
	return v, nil
}

// validateFilterFromFlags mirrors v11 assertFilterFromFlags: at most 50 flags,
// each matching the player/downloader `flag` whitelist.
func validateFilterFromFlags(flags []string) ([]string, error) {
	if len(flags) > maxFilterFlags {
		return nil, fmt.Errorf("%w: filter_from exceeds %d flags", ErrValidation, maxFilterFlags)
	}
	out := make([]string, 0, len(flags))
	for _, f := range flags {
		if !filterFlagRe.MatchString(f) {
			return nil, fmt.Errorf("%w: filter_from flag %q is not a valid player/downloader flag", ErrValidation, f)
		}
		out = append(out, f)
	}
	return out, nil
}

// validateFilterYears mirrors v11 assertFilterYears: at most 200 years, each a
// strict non-negative int in [1900,2100].
func validateFilterYears(years []int) ([]int, error) {
	if len(years) > maxFilterYears {
		return nil, fmt.Errorf("%w: filter_year exceeds %d years", ErrValidation, maxFilterYears)
	}
	out := make([]int, 0, len(years))
	for _, y := range years {
		if y < minYear || y > maxYear {
			return nil, fmt.Errorf("%w: filter_year %d outside [%d,%d]", ErrValidation, y, minYear, maxYear)
		}
		out = append(out, y)
	}
	return out, nil
}

// validateRuleLetters mirrors v11 assertRuleLetters: every letter must belong
// to the per-mid table and appear at most once.
func validateRuleLetters(letters, allowed []string) ([]string, error) {
	allowedSet := make(map[string]struct{}, len(allowed))
	for _, l := range allowed {
		allowedSet[l] = struct{}{}
	}
	seen := make(map[string]struct{}, len(letters))
	out := make([]string, 0, len(letters))
	for _, l := range letters {
		if _, ok := allowedSet[l]; !ok {
			return nil, fmt.Errorf("%w: rule letter %q is not allowed for this mid", ErrValidation, l)
		}
		if _, dup := seen[l]; dup {
			return nil, fmt.Errorf("%w: duplicate rule letter %q", ErrValidation, l)
		}
		seen[l] = struct{}{}
		out = append(out, l)
	}
	return out, nil
}

// validateRange rejects an int outside [min,max] (v11 strictUint + range).
func validateRange(name string, v, min, max int) error {
	if v < min || v > max {
		return fmt.Errorf("%w: %s must be in [%d,%d], got %d", ErrValidation, name, min, max, v)
	}
	return nil
}

// hasDisallowedChar mirrors v11 FormatCharGuard::hasDisallowedChar: rejects
// ASCII control chars (0x00-0x1F) and DEL (0x7F), Unicode line/paragraph
// separators (U+2028/U+2029), and every Cf format char except ZWNJ (U+200C),
// ZWJ (U+200D) and soft hyphen (U+00AD).
func hasDisallowedChar(s string) bool {
	for _, r := range s {
		if r <= 0x1F || r == 0x7F {
			return true
		}
		if r == '\u2028' || r == '\u2029' {
			return true
		}
		if unicode.Is(unicode.Cf, r) {
			switch r {
			case '\u200C', '\u200D', '\u00AD':
				// explicitly allowed format chars
			default:
				return true
			}
		}
	}
	return false
}

// --- pointer helpers (internal) ---

func strVal(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func intVal(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

func strSliceVal(p *[]string) []string {
	if p == nil {
		return nil
	}
	return *p
}

func intSliceVal(p *[]int) []int {
	if p == nil {
		return nil
	}
	return *p
}

// cloneRow returns a defensive copy of r so stored state is never shared with
// callers.
func cloneRow(r Row) Row {
	r.FilterFrom = append([]string(nil), r.FilterFrom...)
	r.FilterYear = append([]int(nil), r.FilterYear...)
	r.InRule = append([]string(nil), r.InRule...)
	r.UpRule = append([]string(nil), r.UpRule...)
	if r.Binding != nil {
		b := make(map[string]int64, len(r.Binding))
		for k, v := range r.Binding {
			b[k] = v
		}
		r.Binding = b
	}
	if r.CheckedAt != nil {
		v := *r.CheckedAt
		r.CheckedAt = &v
	}
	if r.CheckLatencyMs != nil {
		v := *r.CheckLatencyMs
		r.CheckLatencyMs = &v
	}
	return r
}

// applyPatch writes the non-nil fields of patch into r.
func applyPatch(r *Row, patch Write) {
	if patch.Name != nil {
		r.Name = *patch.Name
	}
	if patch.URL != nil {
		r.URL = *patch.URL
	}
	if patch.Type != nil {
		r.Type = *patch.Type
	}
	if patch.Mid != nil {
		r.Mid = *patch.Mid
	}
	if patch.AppID != nil {
		r.AppID = *patch.AppID
	}
	if patch.AppKey != nil {
		r.AppKey = *patch.AppKey
	}
	if patch.Param != nil {
		r.Param = *patch.Param
	}
	if patch.Filter != nil {
		r.Filter = *patch.Filter
	}
	if patch.FilterFrom != nil {
		r.FilterFrom = append([]string(nil), (*patch.FilterFrom)...)
	}
	if patch.FilterYear != nil {
		r.FilterYear = append([]int(nil), (*patch.FilterYear)...)
	}
	if patch.Opt != nil {
		r.Opt = *patch.Opt
	}
	if patch.SyncPicOpt != nil {
		r.SyncPicOpt = *patch.SyncPicOpt
	}
	if patch.InRule != nil {
		r.InRule = append([]string(nil), (*patch.InRule)...)
	}
	if patch.UpRule != nil {
		r.UpRule = append([]string(nil), (*patch.UpRule)...)
	}
	if patch.URLRole != nil {
		r.URLRole = *patch.URLRole
	}
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data.
type MemoryStore struct {
	mu     sync.RWMutex
	rows   map[int64]Row
	nextID int64
	now    func() string
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{rows: make(map[int64]Row), nextID: 1}
}

// SeedRow registers a pre-existing collect row (used by tests to stage update
// scenarios). The id is taken from row.ID.
func (m *MemoryStore) SeedRow(row Row) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if row.ID >= m.nextID {
		m.nextID = row.ID + 1
	}
	m.rows[row.ID] = cloneRow(row)
}

func (m *MemoryStore) timestamp() string {
	if m.now != nil {
		return m.now()
	}
	return time.Now().Format("2006-01-02 15:04:05")
}

// Find implements Store.
func (m *MemoryStore) Find(_ context.Context, id int64) (*Row, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	r, ok := m.rows[id]
	if !ok {
		return nil, ErrNotFound
	}
	cp := cloneRow(r)
	return &cp, nil
}

// Insert implements Store.
func (m *MemoryStore) Insert(_ context.Context, row Row) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.nextID
	m.nextID++
	row.ID = id
	ts := m.timestamp()
	if row.CreatedAt == "" {
		row.CreatedAt = ts
	}
	row.UpdatedAt = ts
	m.rows[id] = cloneRow(row)
	return id, nil
}

// Update implements Store.
func (m *MemoryStore) Update(_ context.Context, id int64, patch Write) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[id]
	if !ok {
		return ErrNotFound
	}
	applyPatch(&r, patch)
	r.UpdatedAt = m.timestamp()
	m.rows[id] = cloneRow(r)
	return nil
}

// Delete implements Store.
func (m *MemoryStore) Delete(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.rows[id]; !ok {
		return ErrNotFound
	}
	delete(m.rows, id)
	return nil
}

// List implements Store.
func (m *MemoryStore) List(_ context.Context, page, perPage int) ([]Row, int64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	total := int64(len(m.rows))
	ids := make([]int64, 0, len(m.rows))
	for id := range m.rows {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] > ids[j] })

	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	start := (page - 1) * perPage
	if start >= len(ids) {
		return []Row{}, total, nil
	}
	end := start + perPage
	if end > len(ids) {
		end = len(ids)
	}
	out := make([]Row, 0, end-start)
	for _, id := range ids[start:end] {
		out = append(out, cloneRow(m.rows[id]))
	}
	return out, total, nil
}
