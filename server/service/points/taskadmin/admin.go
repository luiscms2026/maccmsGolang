package taskadmin

import (
	"context"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
)

// Permission points consumed by this admin slice, mirroring v11
// app/admin/route/route.php:747-764. The mapping is:
//
//	task.read     — GET  /admin/tasks      (List)
//	task.read     — GET  /admin/tasks/:id  (Detail)
//	task.create   — POST /admin/tasks      (Create)
//	task.update   — PUT  /admin/tasks/:id  (Update)
//	task.delete   — DELETE /admin/tasks/:id (Delete)
//	task_log.read — GET  /admin/task-logs  (Log List)
//	task_log.delete — DELETE /admin/task-logs (Log batch delete)
const (
	PermTaskRead      = "task.read"
	PermTaskCreate    = "task.create"
	PermTaskUpdate    = "task.update"
	PermTaskDelete    = "task.delete"
	PermTaskLogRead   = "task_log.read"
	PermTaskLogDelete = "task_log.delete"
)

// PermissionPoints returns the permission-catalog entries (D01 permissions.Point)
// for the task / task_log admin endpoints. The integrator appends these to
// permissions.DefaultCatalog() (server/service/cmsadmin/permissions/catalog.go)
// to register the points; until then the points exist only as this contract and
// no role can be granted them (a catalog is a mapping, not a grant). Menu is
// left empty, mirroring the sign.* and open_app.* points: the GVA menu that
// gates the task admin page is not seeded yet, so these points grant API
// actions without controlling a menu until the menu wiring lands. The returned
// slice is freshly allocated; callers may not share it across mutation.
func PermissionPoints() []permissions.Point {
	return []permissions.Point{
		{
			Name:  PermTaskRead,
			Group: "task",
			Actions: []permissions.Action{
				{Path: "/admin/tasks", Method: "GET"},
				{Path: "/admin/tasks/:id", Method: "GET"},
			},
		},
		{
			Name:  PermTaskCreate,
			Group: "task",
			Actions: []permissions.Action{
				{Path: "/admin/tasks", Method: "POST"},
			},
		},
		{
			Name:  PermTaskUpdate,
			Group: "task",
			Actions: []permissions.Action{
				{Path: "/admin/tasks/:id", Method: "PUT"},
			},
		},
		{
			Name:  PermTaskDelete,
			Group: "task",
			Actions: []permissions.Action{
				{Path: "/admin/tasks/:id", Method: "DELETE"},
			},
		},
		{
			Name:  PermTaskLogRead,
			Group: "task_log",
			Actions: []permissions.Action{
				{Path: "/admin/task-logs", Method: "GET"},
			},
		},
		{
			Name:  PermTaskLogDelete,
			Group: "task_log",
			Actions: []permissions.Action{
				{Path: "/admin/task-logs", Method: "DELETE"},
			},
		},
	}
}

// Write length / shape bounds, mirroring v11 TaskWriteValidate (mb_strlen /
// strlen, i.e. rune counts for the length caps; the action regex is ASCII).
const (
	nameMaxLength        = 100
	actionMaxLength      = 50
	iconMaxLength        = 255
	descriptionMaxLength = 255
)

// i18n field bounds, mirroring v11 TaskService::I18N_FIELDS = ['name',
// 'description'] with I18N_MAX_LENGTH_OVERRIDES = ['name' => 100] and
// ContentI18nRepository::FIELD_MAX_LENGTHS['description'] = 255.
const (
	i18nNameMaxLength        = 100
	i18nDescriptionMaxLength = 255
)

// timeLayout is the v11 datetime string form (date('Y-m-d H:i:s')).
const timeLayout = "2006-01-02 15:04:05"

// dateLayout is the v11 date string form (date('Y-m-d')), used for the
// task_log.log_date DATE column.
const dateLayout = "2006-01-02"

// maxInt is the largest int on this platform, used by paginateAdmin to reject
// a hostile (page, perPage) whose (page-1)*perPage would overflow int before
// the bounds check could run.
const maxInt = int(^uint(0) >> 1)

// phpTrimChars is PHP trim()'s default character mask `" \t\n\r\0\x0B"`, the
// trim applied by v11 ContentI18nRepository::guardedString to i18n fields.
const phpTrimChars = " \t\n\r\x00\x0B"

// DefaultAllowLangs is the v11 nine-language list (config/lang.php
// allow_lang_list). It is the allow-list for task_i18n language keys.
var DefaultAllowLangs = []string{"zh-Hans", "zh-Hant", "en", "ja", "ko", "de", "es", "fr", "pt"}

// LangPolicy is the language configuration boundary for task_i18n
// normalization: which languages are allowed and which one is the site default
// (an i18n entry for the default language is rejected — its content is the
// main-table fields, never a task_i18n row — mirroring v11
// ContentI18nRepository::normalize). It is injected so the integrator can wire
// the real config (config lang.allow_lang_list + lang.default); the zero value
// falls back to the nine v11 languages with zh-Hans default.
type LangPolicy struct {
	// AllowLangs is the allowed language list. Empty means DefaultAllowLangs.
	AllowLangs []string
	// Default is the site default language. Empty means "zh-Hans".
	Default string
}

// allows reports whether lang is in the allowed language list.
func (p LangPolicy) allows(lang string) bool {
	langs := p.AllowLangs
	if len(langs) == 0 {
		langs = DefaultAllowLangs
	}
	for _, l := range langs {
		if l == lang {
			return true
		}
	}
	return false
}

// defaultLang returns the effective default language.
func (p LangPolicy) defaultLang() string {
	if p.Default == "" {
		return "zh-Hans"
	}
	return p.Default
}

// TaskFilter narrows the admin task list (v11 TaskService::adminList filters).
// A nil field means "no filter"; wd is the keyword searched as a literal
// substring over name and action.
type TaskFilter struct {
	Status *int
	Type   *int
	WD     string
}

// AdminStore is the persistence boundary for the task admin CRUD. A GORM
// adapter implements it in production against the v11 task / task_log /
// task_i18n tables; in-memory test doubles back tests and local dev. Create and
// Save are the write paths and own the task row + task_i18n write as one atomic
// unit (v11 create/update wrap both in a single Db::transaction); Delete owns
// the existence-check + reference-check + delete (task + task_i18n cascade) as
// one atomic unit.
type AdminStore interface {
	// List returns every task row in no particular order (without i18n); the
	// service applies the filters, the sort (type asc, then sort asc, then id
	// asc) and the pagination, keeping those rules a single reusable, testable
	// concern.
	List(ctx context.Context) ([]AdminTask, error)
	// Find returns the task with the given id (including its task_i18n
	// translations), or found=false.
	Find(ctx context.Context, id int64) (*AdminTask, bool, error)
	// Create inserts one task row and its i18n translations in one transaction
	// and returns the refreshed (re-read) row including i18n. The caller
	// supplies the full row (including timestamps); the adapter owns the id
	// assignment. i18n is the already-normalized translation write (nil/empty =
	// no i18n change). A task.uk_action unique-constraint violation returns
	// ErrTaskActionDuplicate.
	Create(ctx context.Context, t AdminTask, i18n TaskI18nWrite) (*AdminTask, error)
	// Save rewrites the full task row for id and writes the i18n translations
	// in one transaction, then returns the refreshed (re-read) row including
	// i18n. The service pre-checks existence via Find; a missing id is a data
	// race the adapter surfaces as ErrAdminNotFound. A task.uk_action unique-
	// constraint violation returns ErrTaskActionDuplicate. The adapter must
	// return the committed row after the update, and must not treat a zero-
	// RowsAffected update as a miss (MySQL without CLIENT_FOUND_ROWS reports 0
	// rows for a same-value update while the row still exists).
	Save(ctx context.Context, id int64, t AdminTask, i18n TaskI18nWrite) (*AdminTask, error)
	// Delete atomically removes the task. The adapter must perform the
	// existence check, the task_log reference check, the task delete and the
	// task_i18n cascade delete in one transaction (locking the task row with
	// SELECT ... FOR UPDATE on MySQL so concurrent admin writes serialize;
	// SQLite strips the clause and serializes writers through its own write
	// lock), so two concurrent deletes of the same row yield exactly one success
	// and one not_found. It returns:
	//
	//	nil                 — deleted (task_i18n cascaded);
	//	ErrAdminNotFound    — no such row (not_found takes priority over in_use);
	//	ErrTaskInUse        — referenced by task_log.
	Delete(ctx context.Context, id int64) error
}

// AdminService implements the D18 任务后台 CRUD slice on top of an AdminStore.
// It owns the validation, normalization, filter/sort/pagination and
// reference-protection decisions; the store owns persistence. The clock is
// injectable and defaults to time.Now, mirroring v11's date('Y-m-d H:i:s') in
// the server's local time. The language policy for task_i18n normalization is
// injectable (LangPolicy); the zero value falls back to the v11 nine-language /
// zh-Hans default.
type AdminService struct {
	store AdminStore
	now   func() time.Time
	langs LangPolicy
}

// NewAdminService builds a task admin CRUD service over the given store with
// the default clock and the v11 default language policy.
func NewAdminService(store AdminStore) *AdminService {
	return &AdminService{store: store, now: time.Now}
}

// NewAdminServiceWithLangs builds a task admin CRUD service over the given
// store with an explicit language policy (config lang.allow_lang_list +
// lang.default). The integrator wires it once that config is available; tests
// may pass a custom policy to exercise the allow-list / default-lang rules.
func NewAdminServiceWithLangs(store AdminStore, langs LangPolicy) *AdminService {
	return &AdminService{store: store, now: time.Now, langs: langs}
}

// List returns the tasks ordered type asc, sort asc, id asc, optionally
// narrowed by status and/or type and/or a keyword over name/action, paginated
// with a 1-indexed page and perPage. Total counts every matching row (not just
// the current page), mirroring v11 TaskService::adminList's {items,total}
// shape. A status outside {0,1}, a type outside {1,2} or a wd longer than 100
// runes returns ErrAdminValidation. An out-of-range page or a page/perPage
// below 1 yields an empty (non-nil) items slice, exactly like the sibling
// slices (the HTTP adapter enforces page>=1 and the per_page bound).
func (s *AdminService) List(ctx context.Context, f TaskFilter, page, perPage int) ([]AdminTask, int, error) {
	if f.Status != nil && *f.Status != StatusDisabled && *f.Status != StatusEnabled {
		return nil, 0, ErrAdminValidation
	}
	if f.Type != nil && *f.Type != TypeDaily && *f.Type != TypeOnboarding {
		return nil, 0, ErrAdminValidation
	}
	if utf8.RuneCountInString(f.WD) > nameMaxLength {
		return nil, 0, ErrAdminValidation
	}

	rows, err := s.store.List(ctx)
	if err != nil {
		return nil, 0, err
	}

	filtered := make([]AdminTask, 0, len(rows))
	for _, t := range rows {
		if f.Status != nil && t.Status != *f.Status {
			continue
		}
		if f.Type != nil && t.Type != *f.Type {
			continue
		}
		if f.WD != "" && !strings.Contains(t.Name, f.WD) && !strings.Contains(t.Action, f.WD) {
			continue
		}
		filtered = append(filtered, t)
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		if filtered[i].Type != filtered[j].Type {
			return filtered[i].Type < filtered[j].Type
		}
		if filtered[i].Sort != filtered[j].Sort {
			return filtered[i].Sort < filtered[j].Sort
		}
		return filtered[i].ID < filtered[j].ID
	})

	return paginateTasks(filtered, page, perPage), len(filtered), nil
}

// Detail returns the task with the given id (including its i18n translations —
// v11 adminDetail「含译文」), or ErrAdminNotFound (not_found, 404) when it does
// not exist.
func (s *AdminService) Detail(ctx context.Context, id int64) (*AdminTask, error) {
	t, found, err := s.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrAdminNotFound
	}
	return t, nil
}

// Create validates and normalizes the input (including the optional i18n write)
// and inserts a task plus its translations in one transaction. name/type/
// action/points/target are required (name ≤100 runes, type ∈ {1,2}, action ≤50
// runes of [a-zA-Z0-9_], points ≥0, target ≥1); the optional fields default per
// v11 normalize (icon/description "", sort 0, status 1). A violation returns
// ErrAdminValidation (validation_failed, 422); a duplicate action returns
// ErrTaskActionDuplicate (task_action_duplicate, 422). The returned row is the
// post-create full row including i18n.
func (s *AdminService) Create(ctx context.Context, in WriteInput) (*AdminTask, error) {
	if err := validateWrite(in); err != nil {
		return nil, err
	}
	i18n, err := normalizeI18n(in.I18n, s.langs)
	if err != nil {
		return nil, err
	}

	row := normalizeWrite(in)
	now := s.now().Format(timeLayout)
	row.CreatedAt = now
	row.UpdatedAt = now
	return s.store.Create(ctx, row, i18n)
}

// Update validates the submitted fields (full replace, the same required set
// as create) and rewrites the whole row, preserving the original created_at
// (v11 update only rewrites updated_at; created_at is immutable). The v11
// controller validates the shape and field values before the service's
// existence check, so an invalid field returns ErrAdminValidation
// (validation_failed) even when the id is unknown; an unknown id with a valid
// payload returns ErrAdminNotFound; a duplicate action returns
// ErrTaskActionDuplicate; an invalid i18n write returns ErrAdminValidation
// (after the existence check, mirroring v11 update's assertExists-before-
// normalizeI18n order). The returned row is the post-update full row including
// i18n.
func (s *AdminService) Update(ctx context.Context, id int64, in WriteInput) (*AdminTask, error) {
	if err := validateWrite(in); err != nil {
		return nil, err
	}

	existing, found, err := s.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrAdminNotFound
	}

	i18n, err := normalizeI18n(in.I18n, s.langs)
	if err != nil {
		return nil, err
	}

	row := normalizeWrite(in)
	row.ID = id
	row.CreatedAt = existing.CreatedAt
	row.UpdatedAt = s.now().Format(timeLayout)
	return s.store.Save(ctx, id, row, i18n)
}

// Delete removes a task by delegating to the store's atomic Delete. The store
// performs the existence check (ErrAdminNotFound), the task_log reference check
// (ErrTaskInUse, task_in_use) and the delete (task + task_i18n cascade) in one
// unit of work; a missing id surfaces not_found, never in_use. This keeps the
// reference protection the task contract requires atomic (v11's delete omits
// the guard and leaves orphaned task_log rows).
func (s *AdminService) Delete(ctx context.Context, id int64) error {
	return s.store.Delete(ctx, id)
}

// validateWrite enforces the v11 TaskWriteValidate rules. The same rules apply
// to create and update (PUT is a full replace; there is no sceneUpdate that
// drops the required rules).
func validateWrite(in WriteInput) error {
	if in.Name == nil || *in.Name == "" {
		return ErrAdminValidation
	}
	if in.Type == nil || (*in.Type != TypeDaily && *in.Type != TypeOnboarding) {
		return ErrAdminValidation
	}
	if in.Action == nil || *in.Action == "" {
		return ErrAdminValidation
	}
	if in.Points == nil || *in.Points < 0 {
		return ErrAdminValidation
	}
	if in.Target == nil || *in.Target < 1 {
		return ErrAdminValidation
	}
	if utf8.RuneCountInString(*in.Name) > nameMaxLength {
		return ErrAdminValidation
	}
	if !validAction(*in.Action) {
		return ErrAdminValidation
	}
	if in.Icon != nil && utf8.RuneCountInString(*in.Icon) > iconMaxLength {
		return ErrAdminValidation
	}
	if in.Description != nil && utf8.RuneCountInString(*in.Description) > descriptionMaxLength {
		return ErrAdminValidation
	}
	if in.Status != nil && *in.Status != StatusDisabled && *in.Status != StatusEnabled {
		return ErrAdminValidation
	}
	return nil
}

// validAction mirrors v11 TaskWriteValidate's action regex
// `/^[a-zA-Z0-9_]+$/` (ASCII letters, digits and underscore only), with the
// 50-rune length cap enforced here too.
func validAction(s string) bool {
	if utf8.RuneCountInString(s) > actionMaxLength {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z':
		case c >= 'A' && c <= 'Z':
		case c >= '0' && c <= '9':
		case c == '_':
		default:
			return false
		}
	}
	return true
}

// normalizeWrite produces the full task row from a write input, applying the
// v11 defaults for the optional fields (icon/description "", sort 0, status 1).
// The required fields are dereferenced directly (validateWrite has already
// guaranteed they are non-nil).
func normalizeWrite(in WriteInput) AdminTask {
	row := AdminTask{
		Name:   *in.Name,
		Type:   *in.Type,
		Action: *in.Action,
		Points: *in.Points,
		Target: *in.Target,
		Status: StatusEnabled,
	}
	if in.Icon != nil {
		row.Icon = *in.Icon
	}
	if in.Description != nil {
		row.Description = *in.Description
	}
	if in.Sort != nil {
		row.Sort = *in.Sort
	}
	if in.Status != nil {
		row.Status = *in.Status
	}
	return row
}

// normalizeI18n validates and normalizes the i18n write payload, mirroring v11
// ContentI18nRepository::normalize with TaskService::I18N_FIELDS =
// ['name', 'description']:
//
//   - a nil or empty raw write means "no i18n change" (v11 empty array);
//   - each language must be one of the allowed languages and must NOT be the
//     default language (its content is the main-table fields), else
//     ErrAdminValidation;
//   - a nil entry is the explicit delete of that language's row (preserved);
//   - a non-nil entry has both name (≤100 runes) and description (≤255 runes)
//     trimmed and checked for FormatCharGuard-disallowed characters, else
//     ErrAdminValidation.
//
// The returned map carries only the submitted languages; the store upserts or
// deletes exactly those rows and leaves absent languages untouched.
func normalizeI18n(raw TaskI18nWrite, langs LangPolicy) (TaskI18nWrite, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	result := make(TaskI18nWrite, len(raw))
	for lang, entry := range raw {
		if !langs.allows(lang) || lang == langs.defaultLang() {
			return nil, ErrAdminValidation
		}
		if entry == nil {
			result[lang] = nil // explicit delete
			continue
		}
		name, err := guardedI18nString(entry.Name, i18nNameMaxLength)
		if err != nil {
			return nil, err
		}
		desc, err := guardedI18nString(entry.Description, i18nDescriptionMaxLength)
		if err != nil {
			return nil, err
		}
		result[lang] = &TaskI18nText{Name: name, Description: desc}
	}
	return result, nil
}

// guardedI18nString mirrors v11 ContentI18nRepository::guardedString: trim the
// value with PHP trim()'s default mask, then reject a rune count over max or
// any FormatCharGuard-disallowed character.
func guardedI18nString(s string, max int) (string, error) {
	s = strings.Trim(s, phpTrimChars)
	if utf8.RuneCountInString(s) > max {
		return "", ErrAdminValidation
	}
	if hasDisallowedChar(s) {
		return "", ErrAdminValidation
	}
	return s, nil
}

// hasDisallowedChar is the single-line port of v11 FormatCharGuard::PATTERN:
// ASCII controls (\x00-\x1F) and DEL (\x7F), Unicode line/paragraph separators
// U+2028/U+2029, and the Unicode Cf (Format) category — except the three
// explicitly allowed code points U+200C (ZWNJ), U+200D (ZWJ) and U+00AD (soft
// hyphen).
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

// The wd keyword match is strings.Contains (a literal substring search): v11
// escapes %, _ and \ before feeding the keyword to LIKE, which reduces the
// match to a literal substring search — exactly what strings.Contains does.
// paginateTasks slices rows for a 1-indexed page of perPage items. A page past
// the end returns an empty (non-nil) slice; page or perPage below 1 also
// return an empty slice. A (page, perPage) whose offset would overflow int
// returns an empty slice rather than panicking or mis-slicing.
func paginateTasks(rows []AdminTask, page, perPage int) []AdminTask {
	if page < 1 || perPage < 1 {
		return []AdminTask{}
	}
	if page-1 > maxInt/perPage {
		return []AdminTask{}
	}
	start := (page - 1) * perPage
	if start >= len(rows) {
		return []AdminTask{}
	}
	end := start + perPage
	if end > len(rows) {
		end = len(rows)
	}
	return rows[start:end]
}
