package siteimport

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sites"
)

// Field-length caps and the PHP trim mask, mirroring sites.SiteService (which
// itself mirrors v11 SiteService). They are duplicated here — not re-exported
// from sites — because the sites package's validation helpers are unexported
// and outside this task's writable path.
const (
	siteNameMax        = 100
	siteKeywordsMax    = 200
	siteDescriptionMax = 300
	siteDirFieldMax    = 190
	sortMax            = 65535

	// phpTrimChars is PHP trim()'s default character mask.
	phpTrimChars = " \t\n\r\x00\x0B"
)

// templateNamePattern mirrors TemplateListService::NAME_PATTERN
// (`/^[A-Za-z0-9_-]{1,60}\z/`): the shared format whitelist for
// template_dir / mob_template_dir / ads_dir / html_dir.
var templateNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,60}$`)

// importAttrs carries the eight text columns of the 10-segment import format
// (site_url / site_wapurl are domain bindings, handled separately by the
// plan step — never stored on the `site` row).
type importAttrs struct {
	name           string
	keywords       string
	description    string
	templateDir    string
	htmlDir        string
	adsDir         string
	mapDir         string
	mobTemplateDir string
}

// validateImportAttributes mirrors v11 SiteService::validateImportAttributes:
// the exact same field-level validation POST /admin/sites applies, so a batch
// import cannot bypass the admin form's integrity rules. It returns a
// validated *sites.Site (without ID). status/sort are never part of the import
// text format, so they fall back to the v11 defaults (1/0) on create or the
// stored values on update.
//
// The template_dir/mob_template_dir/ads_dir/html_dir checks are format-only
// (same GAP as sites.SiteService.build): the "is this an installed theme"
// existence check (template_invalid) needs TemplateListService's directory
// scan, which has no Go counterpart yet.
func validateImportAttributes(a importAttrs, existing *sites.Site) (*sites.Site, error) {
	name := a.name
	// v11 checks trim($name)==='' to reject whitespace-only names but stores
	// the untrimmed value.
	if strings.Trim(name, phpTrimChars) == "" {
		return nil, ErrValidationFailed
	}
	if err := assertPlainString(name, siteNameMax); err != nil {
		return nil, err
	}
	if err := assertPlainString(a.keywords, siteKeywordsMax); err != nil {
		return nil, err
	}
	if err := assertPlainString(a.description, siteDescriptionMax); err != nil {
		return nil, err
	}
	if err := assertNameOrEmpty(a.templateDir); err != nil {
		return nil, err
	}
	if err := assertNameOrEmpty(a.mobTemplateDir); err != nil {
		return nil, err
	}
	if err := assertNameOrEmpty(a.adsDir); err != nil {
		return nil, err
	}
	if err := assertPlainString(a.mapDir, siteDirFieldMax); err != nil {
		return nil, err
	}
	if err := assertNameOrEmpty(a.htmlDir); err != nil {
		return nil, err
	}

	status := uint8(1)
	sort := uint16(0)
	if existing != nil {
		status = existing.Status
		sort = existing.Sort
	}

	return &sites.Site{
		Name:           name,
		Keywords:       a.keywords,
		Description:    a.description,
		TemplateDir:    a.templateDir,
		MobTemplateDir: a.mobTemplateDir,
		AdsDir:         a.adsDir,
		MapDir:         a.mapDir,
		HTMLDir:        a.htmlDir,
		Status:         status,
		Sort:           sort,
	}, nil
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
// TemplateListService::isValidName.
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
