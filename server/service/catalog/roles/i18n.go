package roles

import (
	"context"
	"strings"
	"unicode/utf8"
)

// MID is the role module id (v11 MeiliMid::ROLE). The role table has no
// type_id / tags / classes, so this is used only for the Meili sync boundary
// and the shared recycle-bin mid.
const MID = 9

// CacheDomain is the cache-version / page-cache domain of the role module
// (v11 CacheKey::bumpDomain('role') / invalidateContent('role', id, null)).
const CacheDomain = "role"

// I18nInput is one language's submitted translation. The role_i18n table has
// exactly three translatable columns (name/remarks/content).
type I18nInput struct {
	Name    string
	Remarks string
	Content string
}

// I18nRow is one stored role_i18n row.
type I18nRow struct {
	Name    string
	Remarks string
	Content string
}

// I18nEntry is one language translation in the role detail view.
type I18nEntry struct {
	Name    string
	Remarks string
	Content string
}

// Detail is the full role detail view: the main-table row plus its i18n.
type Detail struct {
	Role
	I18n map[string]I18nEntry
}

// WriteInvalidator is the write-after cache/index invalidation sink for
// create/update, mirroring v11 RoleService::save's tail: bumpDomain('role'),
// invalidateContent('role', id, null) (role has no category, so categoryID is
// nil) and Meili syncOne(MidRole, id). A nil sink is a no-op and failures are
// swallowed (the write is already committed).
type WriteInvalidator interface {
	BumpDomain(ctx context.Context, domain string) error
	InvalidateContent(ctx context.Context, domain string, id int32, categoryID *int32) error
	SyncMeili(ctx context.Context, mid int, ids []int32)
}

// RoleContentStore extends RoleStore with the i18n read and the atomic
// main+i18n write. Adapters that only back the main-table CRUD implement
// RoleStore alone; the service then writes the main table only and reports an
// empty i18n on detail (contract-test mode).
type RoleContentStore interface {
	RoleStore
	// I18n returns the stored role_i18n rows for id, keyed by lang.
	I18n(ctx context.Context, id uint32) (map[string]I18nRow, error)
	// InsertWithI18n inserts the main row plus its role_i18n rows in ONE
	// transaction and returns the assigned id.
	InsertWithI18n(ctx context.Context, r Role, i18n map[string]*I18nRow) (uint32, error)
	// UpdateWithI18n rewrites the main row and writes/deletes the submitted
	// role_i18n languages in ONE transaction.
	UpdateWithI18n(ctx context.Context, id uint32, r Role, i18n map[string]*I18nRow) error
}

// WithInvalidator injects the write-after invalidation sink.
func WithInvalidator(w WriteInvalidator) Option {
	return func(m *Manager) { m.invalidator = w }
}

// normalizeI18n normalizes the submitted i18n map into stored rows: a nil
// language entry marks deletion; the three scalar fields are guarded and the
// content is sanitized via the Manager's purify hook.
func (m *Manager) normalizeI18n(raw map[string]*I18nInput) (map[string]*I18nRow, error) {
	out := make(map[string]*I18nRow, len(raw))
	for lang, in := range raw {
		if in == nil {
			out[lang] = nil
			continue
		}
		row := &I18nRow{}
		var err error
		if row.Name, err = guardString(in.Name, NameMaxLength); err != nil {
			return nil, err
		}
		if row.Remarks, err = guardString(in.Remarks, RemarksMaxLength); err != nil {
			return nil, err
		}
		if len(in.Content) > ContentMaxBytes {
			return nil, ErrValidationFailed
		}
		if m.purify != nil {
			row.Content = m.purify(in.Content)
		} else {
			row.Content = in.Content
		}
		out[lang] = row
	}
	return out, nil
}

// guardString trims, then rejects an over-long value or a FormatCharGuard
// disallowed character (the i18n fields reuse the same guard as mergeString).
func guardString(s string, maxLen int) (string, error) {
	v := strings.Trim(s, phpTrimChars)
	if utf8.RuneCountInString(v) > maxLen || hasDisallowedChar(v) {
		return "", ErrValidationFailed
	}
	return v, nil
}

// toI18nEntry formats a stored i18n row into the detail view.
func toI18nEntry(r I18nRow) I18nEntry {
	return I18nEntry{Name: r.Name, Remarks: r.Remarks, Content: r.Content}
}
