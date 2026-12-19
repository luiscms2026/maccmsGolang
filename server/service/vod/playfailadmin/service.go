package playfailadmin

import (
	"context"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Authorizer is the authorization boundary for the playfail-admin endpoints.
// The service consults it BEFORE any Store access: List needs PermRead, every
// mutation needs PermUpdate. The integrator wires the real admin permission
// lookup (GVA Casbin / v11 AdminPermission); tests use a deterministic stub.
// The service treats every non-nil result — including an authorizer that errors
// out — as a deny, so a broken permission lookup fails closed (403), never open.
type Authorizer interface {
	Assert(ctx context.Context, adminID int64, perm Permission) error
}

// Service implements the D02 后台播放失败管理 slice. It is a thin validator +
// permission gate over a Store and never touches storage directly.
type Service struct {
	store      Store
	authorizer Authorizer
}

// New returns a Service backed by store, with permission checks delegated to
// authorizer. A nil authorizer denies everything (default deny). A nil store
// fails every call (a misconfigured Service never silently reports success).
func New(store Store, authorizer Authorizer) *Service {
	if store == nil {
		store = nilStore{}
	}
	return &Service{store: store, authorizer: authorizer}
}

// authorize resolves the permission boundary. A nil authorizer or any non-nil
// Assert result (denial, or a broken permission lookup) is treated as a deny —
// ErrForbidden — so the slice always fails closed.
func (s *Service) authorize(ctx context.Context, adminID int64, perm Permission) error {
	if s.authorizer == nil || s.authorizer.Assert(ctx, adminID, perm) != nil {
		return ErrForbidden
	}
	return nil
}

// List mirrors v11 PlayFailAdminService::list: it validates the raw query
// (GET /admin/play-fails query params, all strings), then reads the matching
// page. The permission point is playfail.read. Unknown query keys, an invalid
// filter value, an unknown order or an out-of-range page/per_page all map to
// ErrValidationFailed (422).
func (s *Service) List(ctx context.Context, adminID int64, query map[string]string) (Page, error) {
	if err := s.authorize(ctx, adminID, PermRead); err != nil {
		return Page{}, err
	}
	f, o, page, perPage, err := parseListQuery(query)
	if err != nil {
		return Page{}, err
	}
	return s.store.List(ctx, f, o, page, perPage)
}

// UpdateStatus mirrors v11 PlayFailAdminService::updateStatus: it flips a row's
// status between 0 and 1 (the only writable column) and returns the updated row.
// Requires playfail.update. A status outside {0,1} is ErrValidationFailed (422);
// a missing id is ErrNotFound (404). The count columns are never touched.
func (s *Service) UpdateStatus(ctx context.Context, adminID int64, id uint32, status uint8) (Item, error) {
	if err := s.authorize(ctx, adminID, PermUpdate); err != nil {
		return Item{}, err
	}
	if status != StatusUnhandled && status != StatusHandled {
		return Item{}, ErrValidationFailed
	}
	row, err := s.store.Find(ctx, id)
	if err != nil {
		return Item{}, err
	}
	if row == nil {
		return Item{}, ErrNotFound
	}
	if err := s.store.UpdateStatus(ctx, id, status); err != nil {
		return Item{}, err
	}
	row.Status = status
	return toItem(*row), nil
}

// Cleanup mirrors v11 PlayFailAdminService::cleanup: it deletes only rows that
// are both handled (status=1) and aged (last_fail_at < before), one conditional
// DELETE at a time. The before arg is required and must be a parseable datetime
// (v11 strtotime); it is used as the raw comparison value. A row whose status is
// flipped back to 0 between the candidate SELECT and its DELETE (the TOCTOU
// window) matches 0 rows and is recorded as failed[status_changed]; an
// unexpected per-row error is recorded as failed[error] and the batch continues.
// At most CleanupLimit candidates are processed per call. Requires playfail.update.
func (s *Service) Cleanup(ctx context.Context, adminID int64, before string) (CleanupResult, error) {
	if err := s.authorize(ctx, adminID, PermUpdate); err != nil {
		return CleanupResult{}, err
	}
	before = strings.TrimSpace(before)
	if before == "" || !isParseableTime(before) {
		return CleanupResult{}, ErrValidationFailed
	}

	ids, err := s.store.CleanupCandidateIDs(ctx, before, CleanupLimit)
	if err != nil {
		return CleanupResult{}, err
	}

	res := CleanupResult{Failed: []CleanupFail{}}
	for _, id := range ids {
		deleted, derr := s.store.DeleteIfStatus(ctx, id, StatusHandled)
		switch {
		case derr != nil:
			res.Failed = append(res.Failed, CleanupFail{ID: id, Reason: CleanupReasonError})
		case deleted:
			res.Deleted++
		default:
			res.Failed = append(res.Failed, CleanupFail{ID: id, Reason: CleanupReasonStatusChanged})
		}
	}
	return res, nil
}

// ClearAll mirrors v11 PlayFailAdminService::clearAll: it deletes every row,
// regardless of status, in id-ascending batches of ClearBatch, returning the
// total number deleted. Requires playfail.update.
func (s *Service) ClearAll(ctx context.Context, adminID int64) (int, error) {
	if err := s.authorize(ctx, adminID, PermUpdate); err != nil {
		return 0, err
	}
	total := 0
	for {
		n, err := s.store.ClearBatch(ctx, ClearBatch)
		if err != nil {
			return total, err
		}
		if n == 0 {
			return total, nil
		}
		total += n
	}
}

// BatchDelete mirrors v11 PlayFailAdminService::deleteByIds (the destroy
// endpoint): it deletes the given rows regardless of status and returns the
// number deleted. Unknown ids are ignored. Requires playfail.update. An empty
// list, more than BatchDeleteMax ids, or a zero id is ErrValidationFailed (422).
func (s *Service) BatchDelete(ctx context.Context, adminID int64, ids []uint32) (int, error) {
	if err := s.authorize(ctx, adminID, PermUpdate); err != nil {
		return 0, err
	}
	if err := validateDeleteIDs(ids); err != nil {
		return 0, err
	}
	return s.store.DeleteByIDs(ctx, ids)
}

// validateDeleteIDs mirrors v11 deleteByIds' shape check: non-empty list of at
// most BatchDeleteMax strictly-positive ids. The wire-level strict-uint decode
// (rejecting "01"/1.5/1e3) is the HTTP adapter's job; here every value is
// already a uint32, so only 0 and the count bounds can be checked.
func validateDeleteIDs(ids []uint32) error {
	if len(ids) == 0 || len(ids) > BatchDeleteMax {
		return ErrValidationFailed
	}
	for _, id := range ids {
		if id == 0 {
			return ErrValidationFailed
		}
	}
	return nil
}

// listKnownKeys is v11 PlayFailAdminService::LIST_KNOWN_KEYS.
var listKnownKeys = map[string]bool{
	"vod_id": true, "sid": true, "status": true, "wd": true,
	"fail_count_min": true, "flag": true, "last_fail_from": true,
	"last_fail_to": true, "order": true, "page": true, "per_page": true,
}

// parseListQuery validates a raw GET query and returns the normalized filter,
// order and pagination, mirroring v11 PlayFailAdminService::list (unknown-key
// rejection, page/per_page range, order enum) + PlayFailFilter::fromArray
// (filter value validation). All values arrive as strings.
func parseListQuery(query map[string]string) (Filter, Order, int, int, error) {
	for k := range query {
		if !listKnownKeys[k] {
			return Filter{}, "", 0, 0, ErrValidationFailed
		}
	}

	page := 1
	if v, ok := query["page"]; ok {
		page = phpIntCast(v)
	}
	perPage := 20
	if v, ok := query["per_page"]; ok {
		perPage = phpIntCast(v)
	}
	if page < 1 || perPage < 1 || perPage > 100 {
		return Filter{}, "", 0, 0, ErrValidationFailed
	}

	order := OrderCount
	if v, ok := query["order"]; ok {
		order = Order(v)
	}
	if order != OrderCount && order != OrderTime {
		return Filter{}, "", 0, 0, ErrValidationFailed
	}

	f, err := parseFilter(query)
	if err != nil {
		return Filter{}, "", 0, 0, err
	}
	return f, order, page, perPage, nil
}

// parseFilter builds a normalized Filter from the raw query, mirroring v11
// PlayFailFilter::fromArray.
func parseFilter(query map[string]string) (Filter, error) {
	var f Filter

	if v, ok := query["vod_id"]; ok {
		n, e := parseUintRange(v, 0, maxUint32)
		if e != nil {
			return f, ErrValidationFailed
		}
		f.VodID = &n
	}
	if v, ok := query["sid"]; ok {
		n, e := parseUintRange(v, 0, maxUint32)
		if e != nil {
			return f, ErrValidationFailed
		}
		f.SID = &n
	}
	if v, ok := query["status"]; ok {
		n, e := parseUintRange(v, 0, 1)
		if e != nil {
			return f, ErrValidationFailed
		}
		u := uint8(n)
		f.Status = &u
	}
	if v, ok := query["fail_count_min"]; ok {
		n, e := parseUintRange(v, 1, maxUint32)
		if e != nil {
			return f, ErrValidationFailed
		}
		f.FailCountMin = &n
	}
	if v, ok := query["wd"]; ok {
		w, e := normalizeWd(v)
		if e != nil {
			return f, ErrValidationFailed
		}
		f.WD = w
	}
	if v, ok := query["flag"]; ok {
		fl, e := normalizeFlag(v)
		if e != nil {
			return f, ErrValidationFailed
		}
		f.Flag = &fl
	}
	if v, ok := query["last_fail_from"]; ok {
		n, e := normalizeWindow(v)
		if e != nil {
			return f, ErrValidationFailed
		}
		f.LastFailFrom = &n
	}
	if v, ok := query["last_fail_to"]; ok {
		n, e := normalizeWindow(v)
		if e != nil {
			return f, ErrValidationFailed
		}
		f.LastFailTo = &n
	}

	if f.LastFailFrom != nil && f.LastFailTo != nil && *f.LastFailFrom > *f.LastFailTo {
		return f, ErrValidationFailed
	}
	return f, nil
}

// maxUint32 is the upper bound of v11 uintOrNull for vod_id/sid/fail_count_min
// (4294967295, the vod_play_fail integer-unsigned width).
const maxUint32 = 1<<32 - 1

// parseUintRange mirrors PlayFailFilter::uintOrNull's strict-uint + range: the
// string must be a pure-digit string without a leading zero ("0" itself is ok)
// and its value within [min, max].
func parseUintRange(s string, min, max uint64) (uint32, error) {
	if !isStrictUintStr(s) {
		return 0, ErrValidationFailed
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, ErrValidationFailed
	}
	if v < min || v > max {
		return 0, ErrValidationFailed
	}
	return uint32(v), nil
}

// isStrictUintStr mirrors v11 strictUint's string branch: non-empty, all ASCII
// digits, no leading zero unless the whole value is "0".
func isStrictUintStr(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s == "0" || s[0] != '0'
}

// phpIntCast mirrors PHP's (int) string cast used for the lenient page/per_page
// params: the leading numeric portion (optional sign), 0 when the string does
// not start with digits. Overflow saturates to maxInt32 — any such value fails
// the range check anyway.
func phpIntCast(s string) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	sign := 1
	i := 0
	if s[0] == '+' || s[0] == '-' {
		if s[0] == '-' {
			sign = -1
		}
		i = 1
	}
	start := i
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == start {
		return 0
	}
	n := 0
	for _, c := range s[start:i] {
		n = n*10 + int(c-'0')
		if n > 1<<31-1 {
			n = 1<<31 - 1
		}
	}
	return sign * n
}

// normalizeWd mirrors PlayFailFilter::wdOrNull: trim; empty means "no filter"
// (nil, no error); otherwise ≤100 runes and no disallowed format characters.
func normalizeWd(s string) (*string, error) {
	v := strings.TrimSpace(s)
	if v == "" {
		return nil, nil
	}
	if utf8.RuneCountInString(v) > 100 || hasFormatChar(v) {
		return nil, ErrValidationFailed
	}
	return &v, nil
}

// normalizeFlag mirrors PlayFailFilter::flagOrNull: trim; empty is invalid;
// a pure-digit code gets the trailing `_` (the player-code normalization so
// flag=1 matches the stored 1_); then the code must match ^[A-Za-z0-9_-]{1,30}$.
func normalizeFlag(s string) (string, error) {
	code := strings.TrimSpace(s)
	if code == "" {
		return "", ErrValidationFailed
	}
	if isAllDigits(code) {
		code += "_"
	}
	if len(code) > 30 {
		return "", ErrValidationFailed
	}
	for _, r := range code {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '_' || r == '-':
		default:
			return "", ErrValidationFailed
		}
	}
	return code, nil
}

// isAllDigits reports whether s is non-empty and every byte is an ASCII digit.
func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// timeLayouts are the strtotime-parsable forms this slice accepts for the
// cleanup `before` and the list time window. v11 strtotime is far more
// permissive; these two canonical forms cover the admin endpoints and tests.
var timeLayouts = []string{TimeLayout, "2006-01-02"}

// isParseableTime reports whether s parses under one of timeLayouts (the
// strtotime-not-false check).
func isParseableTime(s string) bool {
	_, ok := parseTime(s)
	return ok
}

// parseTime validates s and returns it normalized to the TimeLayout literal
// (date('Y-m-d H:i:s')), mirroring v11's strtotime + date normalization for the
// list window. The second result is false when s is unparseable.
func parseTime(s string) (string, bool) {
	for _, layout := range timeLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format(TimeLayout), true
		}
	}
	return "", false
}

// normalizeWindow validates + normalizes one last_fail_from/last_fail_to value.
func normalizeWindow(s string) (string, error) {
	v := strings.TrimSpace(s)
	if v == "" {
		return "", ErrValidationFailed
	}
	n, ok := parseTime(v)
	if !ok {
		return "", ErrValidationFailed
	}
	return n, nil
}

// hasFormatChar mirrors v11 FormatCharGuard::hasDisallowedChar: ASCII control
// chars (0x00-0x1F) + DEL (0x7F), Unicode line/paragraph separators
// (U+2028/U+2029), and every Cf format char except ZWNJ (U+200C), ZWJ (U+200D)
// and soft hyphen (U+00AD).
func hasFormatChar(s string) bool {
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

// nilStore is the nil-store fallback: every call fails.
type nilStore struct{}

func (nilStore) List(context.Context, Filter, Order, int, int) (Page, error) {
	return Page{}, errNotConfigured
}
func (nilStore) Find(context.Context, uint32) (*VodPlayFail, error) {
	return nil, errNotConfigured
}
func (nilStore) UpdateStatus(context.Context, uint32, uint8) error { return errNotConfigured }
func (nilStore) CleanupCandidateIDs(context.Context, string, int) ([]uint32, error) {
	return nil, errNotConfigured
}
func (nilStore) DeleteIfStatus(context.Context, uint32, uint8) (bool, error) {
	return false, errNotConfigured
}
func (nilStore) DeleteByIDs(context.Context, []uint32) (int, error) {
	return 0, errNotConfigured
}
func (nilStore) ClearBatch(context.Context, int) (int, error) { return 0, errNotConfigured }

// Compile-time assertion that nilStore satisfies Store.
var _ Store = nilStore{}
