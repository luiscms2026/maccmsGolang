package sites

import (
	"context"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// SiteService implements the D05 `site` table CRUD (05-ssr.md A2). The
// convenience domain-binding fields (site_url / site_wapurl) and the
// template-existence check (template_invalid, which needs the theme directory
// listing) are documented gaps — see package docs and the GAP comments below.
type SiteService struct {
	store      Store
	invalidate Invalidator
}

// NewSiteService returns a SiteService backed by store. invalidate is the
// domain-whitelist invalidator called after Delete (which removes bound domain
// rows); a nil invalidator means "no cache to invalidate".
func NewSiteService(store Store, invalidate Invalidator) *SiteService {
	return &SiteService{store: store, invalidate: invalidate}
}

// SiteInput carries the writable fields of a `site` row (v11 COLUMN_KEYS;
// site_url/site_wapurl convenience fields are not modelled — see package gap
// notes). Opt fields distinguish "absent" from "submitted as null".
type SiteInput struct {
	Name           Opt[string]
	Keywords       Opt[string]
	Description    Opt[string]
	TemplateDir    Opt[string]
	MobTemplateDir Opt[string]
	AdsDir         Opt[string]
	MapDir         Opt[string]
	HTMLDir        Opt[string]
	Status         Opt[int]
	Sort           Opt[int]
}

const (
	siteNameMax        = 100
	siteKeywordsMax    = 200
	siteDescriptionMax = 300
	siteDirFieldMax    = 190

	// phpTrimChars is PHP trim()'s default character mask, used by v11
	// SiteService::buildAttributes to reject whitespace-only names.
	phpTrimChars = " \t\n\r\x00\x0B"
)

// templateNamePattern mirrors TemplateListService::NAME_PATTERN
// (`/^[A-Za-z0-9_-]{1,60}\z/`): the shared format whitelist for
// template_dir / mob_template_dir / ads_dir / html_dir.
var templateNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,60}$`)

// Create validates and inserts a site row, then returns it.
func (s *SiteService) Create(ctx context.Context, in SiteInput) (*Site, error) {
	st, err := s.build(ctx, in, nil)
	if err != nil {
		return nil, err
	}
	return s.store.CreateSite(ctx, st)
}

// Update applies a partial change to the site identified by id.
func (s *SiteService) Update(ctx context.Context, id int64, in SiteInput) (*Site, error) {
	existing, err := s.store.FindSite(ctx, id)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, ErrNotFound
	}
	st, err := s.build(ctx, in, existing)
	if err != nil {
		return nil, err
	}
	st.ID = id
	return s.store.UpdateSite(ctx, st)
}

// Delete removes the site row and, in the same transaction, every domain row
// bound to it (v11 SiteService::delete, issue #830), then invalidates the
// domain whitelist cache.
func (s *SiteService) Delete(ctx context.Context, id int64) error {
	if err := s.mustExist(ctx, id); err != nil {
		return err
	}
	if err := s.store.DeleteSite(ctx, id); err != nil {
		return err
	}
	if s.invalidate == nil {
		return nil
	}
	return s.invalidate.Invalidate(ctx)
}

// UpdateStatus sets the site's status (0/1).
func (s *SiteService) UpdateStatus(ctx context.Context, id int64, status int) (*Site, error) {
	if err := s.mustExist(ctx, id); err != nil {
		return nil, err
	}
	if status < 0 || status > 1 {
		return nil, ErrValidationFailed
	}
	existing, err := s.store.FindSite(ctx, id)
	if err != nil {
		return nil, err
	}
	existing.Status = uint8(status)
	return s.store.UpdateSite(ctx, existing)
}

// Get returns the site row, or ErrNotFound when it does not exist.
func (s *SiteService) Get(ctx context.Context, id int64) (*Site, error) {
	st, err := s.store.FindSite(ctx, id)
	if err != nil {
		return nil, err
	}
	if st == nil {
		return nil, ErrNotFound
	}
	return st, nil
}

// List returns a page of site rows ordered sort ASC, id ASC, plus the total.
func (s *SiteService) List(ctx context.Context, page, perPage int) ([]Site, int64, error) {
	return s.store.ListSites(ctx, page, perPage)
}

func (s *SiteService) mustExist(ctx context.Context, id int64) error {
	if _, err := s.Get(ctx, id); err != nil {
		return err
	}
	return nil
}

// build resolves the input fields against the existing row and returns a
// validated Site, mirroring v11 SiteService::buildAttributes.
func (s *SiteService) build(_ context.Context, in SiteInput, existing *Site) (*Site, error) {
	name, err := resolveString(in.Name, siteValue(existing, func(x *Site) string { return x.Name }))
	if err != nil {
		return nil, err
	}
	// v11 checks trim($name)==='' to reject whitespace-only names but stores
	// the untrimmed value (assertPlainString does not trim).
	if strings.Trim(name, phpTrimChars) == "" {
		return nil, ErrValidationFailed
	}
	if err := assertPlainString(name, siteNameMax); err != nil {
		return nil, err
	}

	keywords, err := resolveString(in.Keywords, siteValue(existing, func(x *Site) string { return x.Keywords }))
	if err != nil {
		return nil, err
	}
	if err := assertPlainString(keywords, siteKeywordsMax); err != nil {
		return nil, err
	}

	description, err := resolveString(in.Description, siteValue(existing, func(x *Site) string { return x.Description }))
	if err != nil {
		return nil, err
	}
	if err := assertPlainString(description, siteDescriptionMax); err != nil {
		return nil, err
	}

	// template_dir / mob_template_dir: format check only. The "is this an
	// installed theme" existence check (template_invalid) is a GAP — it needs
	// TemplateListService's theme-directory scan, which has no Go counterpart
	// yet.
	templateDir, err := resolveString(in.TemplateDir, siteValue(existing, func(x *Site) string { return x.TemplateDir }))
	if err != nil {
		return nil, err
	}
	if err := assertNameOrEmpty(templateDir); err != nil {
		return nil, err
	}

	mobTemplateDir, err := resolveString(in.MobTemplateDir, siteValue(existing, func(x *Site) string { return x.MobTemplateDir }))
	if err != nil {
		return nil, err
	}
	if err := assertNameOrEmpty(mobTemplateDir); err != nil {
		return nil, err
	}

	adsDir, err := resolveString(in.AdsDir, siteValue(existing, func(x *Site) string { return x.AdsDir }))
	if err != nil {
		return nil, err
	}
	if err := assertNameOrEmpty(adsDir); err != nil {
		return nil, err
	}

	mapDir, err := resolveString(in.MapDir, siteValue(existing, func(x *Site) string { return x.MapDir }))
	if err != nil {
		return nil, err
	}
	if err := assertPlainString(mapDir, siteDirFieldMax); err != nil {
		return nil, err
	}

	htmlDir, err := resolveString(in.HTMLDir, siteValue(existing, func(x *Site) string { return x.HTMLDir }))
	if err != nil {
		return nil, err
	}
	if err := assertNameOrEmpty(htmlDir); err != nil {
		return nil, err
	}

	stStatus, err := resolveSiteStatus(in.Status, existing)
	if err != nil {
		return nil, err
	}
	stSort, err := resolveSiteSort(in.Sort, existing)
	if err != nil {
		return nil, err
	}

	return &Site{
		Name:           name,
		Keywords:       keywords,
		Description:    description,
		TemplateDir:    templateDir,
		MobTemplateDir: mobTemplateDir,
		AdsDir:         adsDir,
		MapDir:         mapDir,
		HTMLDir:        htmlDir,
		Status:         uint8(stStatus),
		Sort:           uint16(stSort),
	}, nil
}

// siteValue returns the stored column value for an existing site, or "" for a
// nil site (create).
func siteValue(existing *Site, get func(*Site) string) string {
	if existing == nil {
		return ""
	}
	return get(existing)
}

// resolveString resolves an Opt string field: explicit null is rejected,
// absent falls back to def (the stored value on update, passed in as def).
func resolveString(opt Opt[string], def string) (string, error) {
	if opt.IsNull() {
		return "", ErrValidationFailed
	}
	if v, ok := opt.Value(); ok {
		return v, nil
	}
	return def, nil
}

// assertPlainString mirrors v11 FormatCharGuard::hasDisallowedChar plus the
// length cap (mb_strlen, i.e. rune count).
func assertPlainString(value string, max int) error {
	if utf8.RuneCountInString(value) > max {
		return ErrValidationFailed
	}
	if hasDisallowedChar(value) {
		return ErrValidationFailed
	}
	return nil
}

// assertNameOrEmpty mirrors the "empty or format-valid" rule of
// TemplateListService::isValidName used by assertHtmlDir/assertValidOrEmpty.
func assertNameOrEmpty(value string) error {
	if value == "" {
		return nil
	}
	if !templateNamePattern.MatchString(value) {
		return ErrValidationFailed
	}
	return nil
}

// hasDisallowedChar is the single-line port of v11 FormatCharGuard::PATTERN:
// ASCII controls (\x00-\x1F) and DEL (\x7F), Unicode line/paragraph
// separators U+2028/U+2029, and the Unicode Cf (Format) category — except the
// three explicitly allowed code points U+200C (ZWNJ), U+200D (ZWJ) and
// U+00AD (soft hyphen).
func hasDisallowedChar(s string) bool {
	for _, r := range s {
		if r <= 0x1F || r == 0x7F {
			return true
		}
		if r == 0x2028 || r == 0x2029 {
			return true
		}
		if r == 0x200C || r == 0x200D || r == 0x00AD {
			continue
		}
		if unicode.In(r, unicode.Cf) {
			return true
		}
	}
	return false
}

func resolveSiteStatus(opt Opt[int], existing *Site) (int, error) {
	if opt.IsNull() {
		return 0, ErrValidationFailed
	}
	v, ok := opt.Value()
	if !ok {
		if existing != nil {
			v = int(existing.Status)
		} else {
			v = 1
		}
	}
	if v < 0 || v > 1 {
		return 0, ErrValidationFailed
	}
	return v, nil
}

func resolveSiteSort(opt Opt[int], existing *Site) (int, error) {
	if opt.IsNull() {
		return 0, ErrValidationFailed
	}
	v, ok := opt.Value()
	if !ok && existing != nil {
		v = int(existing.Sort)
	}
	if v < 0 || v > sortMax {
		return 0, ErrValidationFailed
	}
	return v, nil
}
