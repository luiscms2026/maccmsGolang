package themedesign

import (
	"errors"
	"regexp"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
)

// Design-config state-machine constants mirroring v11 ThemeDesignService.
const (
	// HistoryKeep is v11 HISTORY_KEEP: history is trimmed to the newest this
	// many snapshots after each publish (issue #1915).
	HistoryKeep = 20

	// maxHistoryCollisionRetries is the number of extra timestamp draws allowed
	// when a history timestamp collides with an existing snapshot (a fresh
	// Service over a persisted store whose clock yields an already-used ts).
	// Exhausting the retries returns ErrHistoryCollision instead of overwriting.
	maxHistoryCollisionRetries = 5
)

// Steps is the v11 ThemeDesignSanitizer::STEPS whitelist: the A-segment wizard
// steps, the Page Builder page step, and the preset / preset_reset / auth_modal
// steps. SaveStep rejects any step outside this list with validation_failed.
//
// The A-segment steps (attributes / navbar / footer / site_chrome / homepage
// with `sections`) and auth_modal are implemented in this slice; the Page
// Builder branches (page / preset / preset_reset, and homepage with a `page`
// payload) consume the pagebuilder package (the PB37 slice).
var Steps = []string{
	"attributes", "navbar", "footer", "site_chrome", "homepage",
	"page", "preset", "preset_reset", "auth_modal",
}

// stepsSet is the O(1) membership set of Steps.
var stepsSet = func() map[string]struct{} {
	m := make(map[string]struct{}, len(Steps))
	for _, s := range Steps {
		m[s] = struct{}{}
	}
	return m
}()

// isStepAllowed reports whether step is in the STEPS whitelist.
func isStepAllowed(step string) bool {
	_, ok := stepsSet[step]
	return ok
}

// reservedDirs are v11 ThemeDesignService::RESERVED_DIRS: never allowed as a
// new theme directory name.
var reservedDirs = map[string]struct{}{
	"np2-starter": {},
	"pb-starter":  {},
	"starter":     {},
}

// templateNamePattern mirrors TemplateListService::NAME_PATTERN
// (^[A-Za-z0-9_-]{1,60}\z) — the shared format whitelist for a template dir.
var templateNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,60}$`)

// newDirPattern mirrors ThemeDesignService::NEW_DIR_PATTERN
// (^[a-z][a-z0-9_-]{1,31}\z) — a brand-new theme dir must be lowercase, start
// with a letter and avoid the reserved dirs.
var newDirPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,31}$`)

// designHistoryTSRe matches a 17-digit design-history timestamp
// (YmdHis + 3 millisecond digits, v11 newHistoryTimestamp).
var designHistoryTSRe = regexp.MustCompile(`^\d{17}$`)

// isValidName reports whether dir satisfies the template name pattern.
func isValidName(dir string) bool { return templateNamePattern.MatchString(dir) }

// isAllowedNewDir reports whether dir is a valid, non-reserved new-theme name
// (v11 ThemeDesignService::isAllowedNewDir).
func isAllowedNewDir(dir string) bool {
	if !newDirPattern.MatchString(dir) {
		return false
	}
	_, reserved := reservedDirs[dir]
	return !reserved
}

// Object keys extending the template-package key layout (v11 TemplatePackageKeys)
// with the theme-design blobs. They build on storage.DirPrefix so the prefix
// stays consistent with the templatepkg/storage slice.
func draftKey(dir string) string            { return storage.DirPrefix(dir) + "/draft.json" }
func publishedKey(dir string) string        { return storage.DirPrefix(dir) + "/published.json" }
func designHistoryPrefix(dir string) string { return storage.DirPrefix(dir) + "/history/" }
func designHistoryKey(dir, ts string) string {
	return designHistoryPrefix(dir) + ts + ".json"
}

// Error is a v11 machine-code error, mirroring the storage.Error pattern. Code
// is the assertion hook for tests and HTTP adapters.
type Error struct{ Code string }

func (e *Error) Error() string { return e.Code }

// Code returns the v11 machine code of err, or "" when err is not one of this
// package's known errors (possibly wrapped).
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// Sentinel failures carrying the v11 ErrorCode machine strings
// (app/common/enum/ErrorCode.php).
var (
	// ErrValidation mirrors `validation_failed` (422): unknown step, invalid
	// dir/new-dir name, empty mode=new name, malformed history timestamp.
	ErrValidation = &Error{Code: "validation_failed"}
	// ErrTemplateInvalid mirrors `template_invalid` (422): the source dir is not
	// an existing theme.
	ErrTemplateInvalid = &Error{Code: "template_invalid"}
	// ErrNoDraft mirrors `theme_design_no_draft` (422): publish on a dir with no
	// draft.json.
	ErrNoDraft = &Error{Code: "theme_design_no_draft"}
	// ErrDirExists mirrors `theme_design_dir_exists` (409): mode=new target dir
	// already exists.
	ErrDirExists = &Error{Code: "theme_design_dir_exists"}
	// ErrRequiresPbTheme mirrors `theme_design_requires_pb_theme` (422).
	ErrRequiresPbTheme = &Error{Code: "theme_design_requires_pb_theme"}
	// ErrPresetRequiresPbTheme mirrors `theme_design_preset_requires_pb_theme`.
	ErrPresetRequiresPbTheme = &Error{Code: "theme_design_preset_requires_pb_theme"}
	// ErrPresetResetRequiresPbTheme mirrors
	// `theme_design_preset_reset_requires_pb_theme`.
	ErrPresetResetRequiresPbTheme = &Error{Code: "theme_design_preset_reset_requires_pb_theme"}
	// ErrNotFound mirrors `not_found` (404): rollback to an unknown history ts.
	ErrNotFound = &Error{Code: "not_found"}

	// ErrActivateNotWired is returned by Activate when no ActivateStore has been
	// injected (template.active persistence is the integrator's wiring).
	ErrActivateNotWired = errors.New("themedesign: activate store not wired")

	// ErrPresetApplierNotWired is returned by the preset / preset_reset steps
	// when the package materialization port (PresetApplier) has not been
	// injected. The draft.json state is still written, but the package
	// side-effect (shell CSS overlay / skeleton rebase) is the integrator's
	// wiring — surfacing it as an explicit error instead of a silent skip.
	ErrPresetApplierNotWired = errors.New("themedesign: preset applier not wired")

	// ErrHistoryCollision is returned by writeHistory when the retry budget is
	// exhausted and the candidate timestamp still collides with an existing
	// snapshot. It must never silently overwrite a history entry.
	ErrHistoryCollision = errors.New("themedesign: history timestamp collision")
)

// isHistoryTS reports whether ts is a 17-digit history timestamp.
func isHistoryTS(ts string) bool { return designHistoryTSRe.MatchString(ts) }

// normalizeNewDir lowercases and trims a mode=new target name (v11
// assertNewDirAvailable).
func normalizeNewDir(newDir *string) string {
	if newDir == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(*newDir))
}
