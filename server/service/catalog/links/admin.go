// Admin CRUD, field-level validation, back-link check and the write-after
// cache-invalidation sink for the D03 friend-link slice (v11
// LinkService::buildAttributes/create/update/delete/deleteMany/updateMany and
// LinkBackCheckService::check, app/common/service/LinkService.php:390 and
// app/admin/controller/Link.php:64,130). This complements the public-list
// slice in links.go: writes share the same Store so the public read path sees
// the same rows, and every successful write fires the CacheInvalidator so a
// `status=0` change makes the row disappear from GET /api/links immediately
// instead of waiting out the read TTL (v11 bumpDomain('link')).
//
// Field-level validation mirrors buildAttributes exactly: type/status are
// strict enum ints in {0,1}; name is trimmed, non-empty, <=60 runes and free
// of disallowed format/control chars; url is trimmed, non-empty, <=255 runes,
// disallowed-char-free and passes the UrlSchemeGuard whitelist (http/https);
// logo is the same as url except it may be empty; sort is a signed SMALLINT
// (-32768..32767). Unknown keys / explicit nulls are rejected by the HTTP
// adapter's strict JSON decode (the shared-envelope concern, out of scope here)
// rather than re-checked in this slice. The i18n write on create/update is
// out of scope too; delete cascades link_i18n (the Store owns that).
package links

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/sources"
)

// Machine codes for the admin slice, matching v11 ErrorCode strings so the
// HTTP adapter can map them 1:1.
const (
	CodeValidationFailed = "validation_failed"
	CodeNotFound         = "not_found"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to the v11 machine codes.
var (
	// ErrValidationFailed corresponds to v11 `validation_failed` (any field
	// fails its rule, including an out-of-range sort or a disallowed scheme).
	ErrValidationFailed = errors.New("links: validation_failed")
	// ErrNotFound corresponds to v11 `not_found` (update/delete/detail of an
	// id that does not exist).
	ErrNotFound = errors.New("links: not_found")
)

// Fetch failure sentinels returned by the injected Fetcher, mirroring the
// three SafeHttpClient exceptions v11 LinkBackCheckService catches. Any other
// error is treated as a network failure too.
var (
	ErrFetchBlocked  = errors.New("links: fetch blocked")
	ErrFetchTooLarge = errors.New("links: fetch too large")
	ErrFetchNetwork  = errors.New("links: fetch network")

	// ErrAdminUnsupported is returned by the admin methods when the backing
	// store does not implement AdminStore (a public-read-only adapter that has
	// not wired the write path — 待联调). It is a Go-side capability gap, not a
	// v11 machine code.
	ErrAdminUnsupported = errors.New("links: store does not support admin CRUD")
)

// Column/behaviour bounds mirroring v11 LinkService constants and the `link`
// table columns (20260910000007 / 20260918001101 migrations).
const (
	nameMaxRunes = 60
	urlMaxRunes  = 255
	logoMaxRunes = 255
	sortMin      = -32768
	sortMax      = 32767
)

// genericURLSchemes is v11 UrlSchemeGuard::GENERIC_URL_SCHEMES: the scheme
// whitelist for the bare `url` / `logo` web-address fields.
var genericURLSchemes = []string{"http", "https"}

// phpTrimChars is PHP trim()'s default character list, matching the
// buildAttributes trim() calls on name/url/logo.
const phpTrimChars = " \t\n\r\x00\x0B"

// LinkInput carries the fields a create/update may submit. A nil pointer means
// "not submitted" (merge with the existing row on update, default on create);
// a non-nil pointer is validated. The "present but null" distinction (v11
// rejects it) belongs to the HTTP adapter's strict JSON decode, not this
// typed slice.
type LinkInput struct {
	Type   *int8
	Name   *string
	URL    *string
	Logo   *string
	Sort   *int32 // int32 so an out-of-range SMALLINT value still decodes and is rejected here.
	Status *int8
}

// LinkAttrs is the validated, normalized write set for one link row.
type LinkAttrs struct {
	Type   int8
	Name   string
	URL    string
	Logo   string
	Sort   int16
	Status int8
}

// LinkUpdate pairs a target id with its validated write set for a batch update.
type LinkUpdate struct {
	ID    int32
	Attrs LinkAttrs
}

// LinkBatchItem is one entry of UpdateMany: the id to edit plus the submitted
// fields (same merge semantics as a single Update).
type LinkBatchItem struct {
	ID    int32
	Input LinkInput
}

// AdminStore is the store capability behind the admin CRUD slice. It is a
// separate interface from Store so adapters that have not wired the write path
// (the cataloglinks public-read adapter, 待联调) keep compiling; the Service
// reports that gap explicitly via ErrAdminUnsupported. A GORM adapter in
// production implements both Store and AdminStore against the `link` /
// `link_i18n` tables.
type AdminStore interface {
	// FindByID returns the link with the given id, or found=false.
	FindByID(ctx context.Context, id int32) (*Link, bool, error)
	// Insert creates a link row from the already-validated attrs and returns
	// it with its assigned id.
	Insert(ctx context.Context, attrs LinkAttrs) (*Link, error)
	// Update rewrites the link with the given id from the validated attrs.
	Update(ctx context.Context, id int32, attrs LinkAttrs) error
	// UpdateMany applies every (id, attrs) update atomically: either all rows
	// are updated or none are (the batch all-or-nothing contract).
	UpdateMany(ctx context.Context, updates []LinkUpdate) error
	// DeleteMany physically deletes the links with the given ids and cascades
	// their link_i18n rows, returning the number of link rows deleted. Ids
	// that do not exist are ignored.
	DeleteMany(ctx context.Context, ids []int32) (int64, error)
}

// CacheInvalidator is the write-after cache-invalidation sink reserved for the
// integrator. The production implementation bumps the `link` cache domain
// (v11 CacheKey::bumpDomain('link')) so the public-list cache goes stale
// immediately without waiting for the read TTL. The real Valkey adapter is
// blocked for this slice (待联调); a nil CacheInvalidator is a no-op.
type CacheInvalidator interface {
	BumpDomain(ctx context.Context, domain string) error
}

// Fetcher fetches a target page body for back-link checking. The production
// implementation is the SSRF-guarded HTTP client (v11 SafeHttpClient) wired by
// the integrator; tests inject a fake. It reports the three v11 failure modes
// via the ErrFetch* sentinels.
type Fetcher interface {
	Fetch(ctx context.Context, url string) (body string, err error)
}

// BackLinkResult mirrors v11 LinkBackCheckService::check: whether the target
// page contains this site's (or mobile) address, the two compared addresses,
// and an error reason ("site_url_empty"/"blocked"/"too_large"/"network" or ""
// for none).
type BackLinkResult struct {
	Normal  bool
	SiteURL string
	WapURL  string
	Error   string
}

// adminStore returns the AdminStore capability, or ErrAdminUnsupported when
// the backing store does not implement it (a public-read-only adapter).
func (s *Service) adminStore() (AdminStore, error) {
	if s.admin == nil {
		return nil, ErrAdminUnsupported
	}
	return s.admin, nil
}

// findForWrite returns the existing row for an id from a, or ErrNotFound.
func findForWrite(a AdminStore, ctx context.Context, id int32) (*Link, error) {
	row, found, err := a.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNotFound
	}
	return row, nil
}

// Create inserts a new link after field-level validation. Type/name/url are
// required (name and url must be non-empty); sort/status/type default to
// 0/1/0 when omitted, mirroring v11 buildAttributes on a nil existing row.
func (s *Service) Create(ctx context.Context, in LinkInput) (*Link, error) {
	a, err := s.adminStore()
	if err != nil {
		return nil, err
	}
	attrs, err := buildAttributes(in, nil, true)
	if err != nil {
		return nil, err
	}
	row, err := a.Insert(ctx, attrs)
	if err != nil {
		return nil, err
	}
	s.afterWrite(ctx)
	return row, nil
}

// Update rewrites the link with the given id after field-level validation.
// Missing fields keep the stored values; submitted fields are validated and
// overwrite. An unknown id yields ErrNotFound.
func (s *Service) Update(ctx context.Context, id int32, in LinkInput) (*Link, error) {
	a, err := s.adminStore()
	if err != nil {
		return nil, err
	}
	existing, err := findForWrite(a, ctx, id)
	if err != nil {
		return nil, err
	}
	attrs, err := buildAttributes(in, existing, false)
	if err != nil {
		return nil, err
	}
	if err := a.Update(ctx, id, attrs); err != nil {
		return nil, err
	}
	s.afterWrite(ctx)
	return &Link{
		ID:     id,
		Type:   attrs.Type,
		Name:   attrs.Name,
		URL:    attrs.URL,
		Logo:   attrs.Logo,
		Sort:   attrs.Sort,
		Status: attrs.Status,
	}, nil
}

// Detail returns the link with the given id, or ErrNotFound when it does not
// exist.
func (s *Service) Detail(ctx context.Context, id int32) (*Link, error) {
	a, err := s.adminStore()
	if err != nil {
		return nil, err
	}
	row, found, err := a.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNotFound
	}
	return row, nil
}

// Delete physically removes one link and cascades its link_i18n rows. An
// unknown id yields ErrNotFound (v11 delete -> findOrFail).
func (s *Service) Delete(ctx context.Context, id int32) error {
	a, err := s.adminStore()
	if err != nil {
		return err
	}
	if _, err := findForWrite(a, ctx, id); err != nil {
		return err
	}
	if _, err := a.DeleteMany(ctx, []int32{id}); err != nil {
		return err
	}
	s.afterWrite(ctx)
	return nil
}

// DeleteMany physically removes several links and cascades their link_i18n
// rows. Ids are deduplicated and ids that do not exist are ignored; it returns
// the number of rows actually deleted (v11 deleteMany).
func (s *Service) DeleteMany(ctx context.Context, ids []int32) (int64, error) {
	a, err := s.adminStore()
	if err != nil {
		return 0, err
	}
	ids = dedupe(ids)
	if len(ids) == 0 {
		return 0, nil
	}
	n, err := a.DeleteMany(ctx, ids)
	if err != nil {
		return 0, err
	}
	s.afterWrite(ctx)
	return n, nil
}

// UpdateMany batch-edits several links with the exact same per-item validation
// as a single Update. It is all-or-nothing: every item is validated (find +
// buildAttributes) before any write, and the store applies the validated
// updates atomically — so one illegal item (unknown id, bad scheme, out-of-range
// sort, ...) rolls back the whole batch with no partial success (v11
// updateMany's single transaction). It returns the number of rows updated.
func (s *Service) UpdateMany(ctx context.Context, items []LinkBatchItem) (int, error) {
	a, err := s.adminStore()
	if err != nil {
		return 0, err
	}
	updates := make([]LinkUpdate, 0, len(items))
	for _, item := range items {
		existing, err := findForWrite(a, ctx, item.ID)
		if err != nil {
			return 0, err
		}
		attrs, err := buildAttributes(item.Input, existing, false)
		if err != nil {
			return 0, err
		}
		updates = append(updates, LinkUpdate{ID: item.ID, Attrs: attrs})
	}
	if err := a.UpdateMany(ctx, updates); err != nil {
		return 0, err
	}
	s.afterWrite(ctx)
	return len(updates), nil
}

// CheckBackLink fetches the target page and reports whether its source
// contains this site's host (or mobile) address, exactly like v11
// LinkBackCheckService::check. The fetch runs through the injected Fetcher;
// blocked/too-large/network failures are reported in the result's Error field,
// never as a Go error. siteURL is the configured site URL (scheme stripped
// here); wapURL is the mobile domain (may be empty).
func (s *Service) CheckBackLink(ctx context.Context, url, siteURL, wapURL string) *BackLinkResult {
	siteURL = withoutScheme(siteURL)
	if siteURL == "" {
		return &BackLinkResult{Normal: false, SiteURL: siteURL, WapURL: wapURL, Error: "site_url_empty"}
	}

	body := ""
	if s.fetcher != nil {
		var err error
		body, err = s.fetcher.Fetch(ctx, url)
		if err != nil {
			return &BackLinkResult{Normal: false, SiteURL: siteURL, WapURL: wapURL, Error: fetchErrorCode(err)}
		}
	}

	normal := strings.Contains(body, siteURL) || (wapURL != "" && strings.Contains(body, wapURL))
	return &BackLinkResult{Normal: normal, SiteURL: siteURL, WapURL: wapURL}
}

// fetchErrorCode maps a fetcher error to the v11 machine reason string. Any
// non-sentinel error is treated as a network failure (v11 only distinguishes
// blocked/too-large/network).
func fetchErrorCode(err error) string {
	switch {
	case errors.Is(err, ErrFetchBlocked):
		return "blocked"
	case errors.Is(err, ErrFetchTooLarge):
		return "too_large"
	case errors.Is(err, ErrFetchNetwork):
		return "network"
	default:
		return "network"
	}
}

// afterWrite fires the cache-domain invalidation once per successful write. A
// nil invalidator (not yet wired) is a no-op; a failed bump is ignored here —
// the already-committed write must not be undone by a cache failure, and the
// public read path degrades to a direct query when the cache is unavailable
// (observability is the integrator's concern).
func (s *Service) afterWrite(ctx context.Context) {
	if s.invalidator != nil {
		_ = s.invalidator.BumpDomain(ctx, "link")
	}
}

// buildAttributes resolves and validates the final write set from the submitted
// input and the existing row (nil for create). It mirrors v11
// LinkService::buildAttributes: submitted fields are validated; missing fields
// fall back to the existing row (update) or the hard-coded default (create).
func buildAttributes(in LinkInput, existing *Link, isNew bool) (LinkAttrs, error) {
	var a LinkAttrs
	fail := func() (LinkAttrs, error) { return a, ErrValidationFailed }

	// type: strict enum int in {0,1}; default 0 on create.
	if in.Type != nil {
		if *in.Type != 0 && *in.Type != 1 {
			return fail()
		}
		a.Type = *in.Type
	} else if isNew {
		a.Type = 0
	} else {
		a.Type = existing.Type
	}

	// name: trimmed, non-empty, <=60 runes, no disallowed format/control chars.
	name := ""
	if in.Name != nil {
		name = strings.Trim(*in.Name, phpTrimChars)
	} else if !isNew {
		name = existing.Name
	}
	if name == "" || utf8.RuneCountInString(name) > nameMaxRunes || hasDisallowedChar(name) {
		return fail()
	}
	a.Name = name

	// url: trimmed, non-empty, <=255 runes, no disallowed chars, scheme whitelist.
	url := ""
	if in.URL != nil {
		url = strings.Trim(*in.URL, phpTrimChars)
	} else if !isNew {
		url = existing.URL
	}
	if url == "" || utf8.RuneCountInString(url) > urlMaxRunes || hasDisallowedChar(url) ||
		!sources.IsAllowedScheme(url, genericURLSchemes) {
		return fail()
	}
	a.URL = url

	// logo: like url but may be empty.
	logo := ""
	if in.Logo != nil {
		logo = strings.Trim(*in.Logo, phpTrimChars)
	} else if !isNew {
		logo = existing.Logo
	}
	if utf8.RuneCountInString(logo) > logoMaxRunes || hasDisallowedChar(logo) ||
		(logo != "" && !sources.IsAllowedScheme(logo, genericURLSchemes)) {
		return fail()
	}
	a.Logo = logo

	// sort: signed SMALLINT.
	if in.Sort != nil {
		if *in.Sort < sortMin || *in.Sort > sortMax {
			return fail()
		}
		a.Sort = int16(*in.Sort)
	} else if isNew {
		a.Sort = 0
	} else {
		a.Sort = existing.Sort
	}

	// status: strict enum int in {0,1}; default 1 on create.
	if in.Status != nil {
		if *in.Status != 0 && *in.Status != 1 {
			return fail()
		}
		a.Status = *in.Status
	} else if isNew {
		a.Status = 1
	} else {
		a.Status = existing.Status
	}

	return a, nil
}

// schemeHeaderRe strips a leading "scheme:" header (v11 SiteUrl::withoutScheme).
var schemeHeaderRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)

// withoutScheme mirrors v11 SiteUrl::withoutScheme: trim whitespace, strip a
// leading scheme header, then trim slashes from both ends ("https://a.test/"
// -> "a.test"; sub-directories are kept).
func withoutScheme(raw string) string {
	s := strings.Trim(raw, phpTrimChars)
	s = schemeHeaderRe.ReplaceAllString(s, "")
	return strings.Trim(s, "/")
}

// hasDisallowedChar mirrors v11 FormatCharGuard::hasDisallowedChar for
// single-line fields: ASCII control chars (0x00-0x1F) and DEL (0x7F), Unicode
// line/paragraph separators U+2028/U+2029, and every Unicode Cf format
// character except ZWNJ (U+200C), ZWJ (U+200D) and soft hyphen (U+00AD).
func hasDisallowedChar(s string) bool {
	for _, r := range s {
		if r <= 0x1F || r == 0x7F {
			return true
		}
		if r == 0x2028 || r == 0x2029 {
			return true
		}
		if r != 0x200C && r != 0x200D && r != 0x00AD && unicode.Is(unicode.Cf, r) {
			return true
		}
	}
	return false
}

// dedupe collapses duplicate ids, preserving first-seen order (mirroring v11
// `array_values(array_unique($ids))` in deleteMany).
func dedupe(ids []int32) []int32 {
	seen := make(map[int32]struct{}, len(ids))
	out := make([]int32, 0, len(ids))
	for _, id := range ids {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}
