// Package playerconfigstore is the production persistence adapter for the D02
// 「播放器／播放服务器／下载器」 dictionary slice: it binds playerconfig.Store
// to the real player / play_server / downloader tables (uk_code unique key) and
// the vod_play_source / vod_down_source reference checks, mirroring v11
// PlayerService / PlayServerService / DownloaderService and their shared
// ConcernsCodeDictionary trait.
//
// The adapter owns no schema: the three tables are created by the config-table
// migration (20260910000001_create_config_tables.php) and the two reference
// tables by the vod migration (20260910000004_create_vod_tables.php), both
// owned elsewhere. It only expresses the Store contract over that column shape.
//
// Codes are matched case-insensitively through LOWER(code) predicates so the
// adapter behaves the same on MySQL (utf8mb4_0900_ai_ci) and on the SQLite
// test dialector (where TEXT = is case-sensitive). The uk_code unique index is
// the last line of defence: a duplicate insert surfaces the driver's unique
// violation, which Insert maps to playerconfig.ErrCodeConflict exactly like v11
// insertRow() catching the MySQL 1062 DuplicateException. Sorts and the
// downloader options.is_parse rewrite run inside a single transaction, matching
// v11 updateSorts / batchIsParse's Db::transaction.
//
// created_at / updated_at are written by this adapter (v11 sets both on create
// and updated_at on every update) but are deliberately not read back into
// playerconfig.Row: the v11 JSON contract (format()) never surfaces them, so the
// Row's CreatedAt/UpdatedAt fields stay nil here rather than incurring dialector
// dependent datetime scanning.
package playerconfigstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/playerconfig"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// datetimeLayout is the v11 'Y-m-d H:i:s' literal written to created_at /
// updated_at (date('Y-m-d H:i:s')).
const datetimeLayout = "2006-01-02 15:04:05"

// GormStore adapts playerconfig.Store to a *gorm.DB. It owns no schema and
// performs no migrations.
type GormStore struct {
	db  *gorm.DB
	now func() time.Time
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db, now: time.Now}
}

// Compile-time assertion that GormStore satisfies playerconfig.Store.
var _ playerconfig.Store = (*GormStore)(nil)

// dictRow is the union scan shape for the three dictionary tables. Only the
// columns a kind actually carries are selected; the rest stay zero-valued.
// created_at / updated_at are intentionally not selected (see package doc).
type dictRow struct {
	ID       int32        `gorm:"column:id"`
	Code     string       `gorm:"column:code"`
	Name     string       `gorm:"column:name"`
	ShowName string       `gorm:"column:show_name"`
	Status   int          `gorm:"column:status"`
	Sort     int          `gorm:"column:sort"`
	Target   int          `gorm:"column:target"`
	ParseURL string       `gorm:"column:parse_url"`
	IsParse  int          `gorm:"column:is_parse"`
	Tip      string       `gorm:"column:tip"`
	Options  optionsField `gorm:"column:options"`
}

func (r dictRow) toRow() playerconfig.Row {
	return playerconfig.Row{
		ID:       r.ID,
		Code:     r.Code,
		Name:     r.Name,
		ShowName: r.ShowName,
		Status:   r.Status,
		Sort:     r.Sort,
		Target:   r.Target,
		ParseURL: r.ParseURL,
		IsParse:  r.IsParse,
		Tip:      r.Tip,
		Options:  playerconfig.Options(r.Options),
	}
}

// selectColumns is the per-kind read projection (no created_at/updated_at).
var selectColumns = map[playerconfig.Kind][]string{
	playerconfig.KindPlayer:     {"id", "code", "name", "show_name", "status", "sort", "target", "parse_url", "is_parse", "tip", "options"},
	playerconfig.KindPlayServer: {"id", "code", "name", "status", "sort", "options"},
	playerconfig.KindDownloader: {"id", "code", "name", "show_name", "status", "sort", "options"},
}

func tableOf(kind playerconfig.Kind) string { return kind.String() }

// List implements Store: rows ordered by (sort ASC, id ASC), paginated.
func (s *GormStore) List(ctx context.Context, kind playerconfig.Kind, page, perPage int) ([]playerconfig.Row, int, error) {
	var total int64
	if err := s.db.WithContext(ctx).Table(tableOf(kind)).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	rows, err := s.queryDictRows(ctx, kind, func(q *gorm.DB) *gorm.DB {
		return q.Order("sort ASC, id ASC").Offset((page - 1) * perPage).Limit(perPage)
	})
	if err != nil {
		return nil, 0, err
	}
	out := make([]playerconfig.Row, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.toRow())
	}
	return out, int(total), nil
}

// FindByCode implements Store: case-insensitive code lookup.
func (s *GormStore) FindByCode(ctx context.Context, kind playerconfig.Kind, code string) (*playerconfig.Row, bool, error) {
	rows, err := s.queryDictRows(ctx, kind, func(q *gorm.DB) *gorm.DB {
		return q.Where("LOWER(code) = LOWER(?)", code).Limit(1)
	})
	if err != nil {
		return nil, false, err
	}
	if len(rows) == 0 {
		return nil, false, nil
	}
	row := rows[0].toRow()
	return &row, true, nil
}

// Insert implements Store. A uk_code unique-key conflict maps to
// playerconfig.ErrCodeConflict (v11 insertRow catching DuplicateException).
func (s *GormStore) Insert(ctx context.Context, kind playerconfig.Kind, row playerconfig.Row) error {
	now := s.now().Format(datetimeLayout)
	enc, err := encodeOptionsValue(row.Options)
	if err != nil {
		return err
	}
	var res *gorm.DB
	switch kind {
	case playerconfig.KindPlayer:
		res = s.db.WithContext(ctx).Exec(
			"INSERT INTO player (code, name, show_name, status, sort, target, parse_url, is_parse, tip, options, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			row.Code, row.Name, row.ShowName, row.Status, row.Sort, row.Target, row.ParseURL, row.IsParse, row.Tip, enc, now, now)
	case playerconfig.KindPlayServer:
		res = s.db.WithContext(ctx).Exec(
			"INSERT INTO play_server (code, name, status, sort, options, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)",
			row.Code, row.Name, row.Status, row.Sort, enc, now, now)
	case playerconfig.KindDownloader:
		res = s.db.WithContext(ctx).Exec(
			"INSERT INTO downloader (code, name, show_name, status, sort, options, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
			row.Code, row.Name, row.ShowName, row.Status, row.Sort, enc, now, now)
	default:
		return fmt.Errorf("playerconfigstore: unknown kind %d", kind)
	}
	if isUniqueViolation(res.Error) {
		return playerconfig.ErrCodeConflict
	}
	return res.Error
}

// Update implements Store (by id, code never rewritten — v11 updates by id and
// unsets code first).
func (s *GormStore) Update(ctx context.Context, kind playerconfig.Kind, row playerconfig.Row) error {
	now := s.now().Format(datetimeLayout)
	enc, err := encodeOptionsValue(row.Options)
	if err != nil {
		return err
	}
	var res *gorm.DB
	switch kind {
	case playerconfig.KindPlayer:
		res = s.db.WithContext(ctx).Exec(
			"UPDATE player SET name = ?, show_name = ?, status = ?, sort = ?, target = ?, parse_url = ?, is_parse = ?, tip = ?, options = ?, updated_at = ? WHERE id = ?",
			row.Name, row.ShowName, row.Status, row.Sort, row.Target, row.ParseURL, row.IsParse, row.Tip, enc, now, row.ID)
	case playerconfig.KindPlayServer:
		res = s.db.WithContext(ctx).Exec(
			"UPDATE play_server SET name = ?, status = ?, sort = ?, options = ?, updated_at = ? WHERE id = ?",
			row.Name, row.Status, row.Sort, enc, now, row.ID)
	case playerconfig.KindDownloader:
		res = s.db.WithContext(ctx).Exec(
			"UPDATE downloader SET name = ?, show_name = ?, status = ?, sort = ?, options = ?, updated_at = ? WHERE id = ?",
			row.Name, row.ShowName, row.Status, row.Sort, enc, now, row.ID)
	default:
		return fmt.Errorf("playerconfigstore: unknown kind %d", kind)
	}
	return res.Error
}

// LockedFind implements Store: returns the stored (original-case) codes among
// the given codes, locked for update, in request order — the analogue of v11
// whereIn('code', codes)->lock(true)->column('code'). The FOR UPDATE clause is
// emitted on MySQL and stripped by the SQLite dialector.
func (s *GormStore) LockedFind(ctx context.Context, kind playerconfig.Kind, codes []string) ([]string, error) {
	if len(codes) == 0 {
		return nil, nil
	}
	lowers := make([]string, len(codes))
	for i, c := range codes {
		lowers[i] = strings.ToLower(c)
	}
	var rows []struct {
		Code string `gorm:"column:code"`
	}
	err := s.db.WithContext(ctx).
		Table(tableOf(kind)).
		Select("code").
		Where("LOWER(code) IN ?", lowers).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	byLower := make(map[string]string, len(rows))
	for _, r := range rows {
		byLower[strings.ToLower(r.Code)] = r.Code
	}
	out := make([]string, 0, len(codes))
	for _, c := range codes {
		if stored, ok := byLower[strings.ToLower(c)]; ok {
			out = append(out, stored)
		}
	}
	return out, nil
}

// Referenced implements Store: reports, per stored code (keyed by lower-case),
// whether any of the reference tables refs has a row referencing that code
// (case-insensitive, mirroring the flag/server column collation).
func (s *GormStore) Referenced(ctx context.Context, kind playerconfig.Kind, refs [][2]string, storedCodes []string) (map[string]bool, error) {
	result := make(map[string]bool, len(storedCodes))
	if len(storedCodes) == 0 || len(refs) == 0 {
		return result, nil
	}
	lowers := make([]string, len(storedCodes))
	for i, c := range storedCodes {
		lowers[i] = strings.ToLower(c)
	}
	for _, ref := range refs {
		table, column := ref[0], ref[1]
		var found []string
		err := s.db.WithContext(ctx).
			Table(table).
			Select(column).
			Where("LOWER("+column+") IN ?", lowers).
			Scan(&found).Error
		if err != nil {
			return nil, err
		}
		for _, f := range found {
			result[strings.ToLower(f)] = true
		}
	}
	return result, nil
}

// DeleteByCodes implements Store: removes the rows with the given stored codes.
func (s *GormStore) DeleteByCodes(ctx context.Context, kind playerconfig.Kind, storedCodes []string) error {
	if len(storedCodes) == 0 {
		return nil
	}
	lowers := make([]string, len(storedCodes))
	for i, c := range storedCodes {
		lowers[i] = strings.ToLower(c)
	}
	return s.db.WithContext(ctx).
		Table(tableOf(kind)).
		Where("LOWER(code) IN ?", lowers).
		Delete(&dictRow{}).Error
}

// UpdateSorts implements Store: sets sort for each lower-case code in one
// transaction (v11 updateSorts — one-shot per-code ordering, single commit).
// Missing codes match 0 rows and are skipped.
func (s *GormStore) UpdateSorts(ctx context.Context, kind playerconfig.Kind, sorts map[string]int) (int, error) {
	if len(sorts) == 0 {
		return 0, nil
	}
	now := s.now().Format(datetimeLayout)
	updated := 0
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for code, sortVal := range sorts {
			res := tx.Table(tableOf(kind)).
				Where("LOWER(code) = LOWER(?)", code).
				Updates(map[string]any{"sort": sortVal, "updated_at": now})
			if res.Error != nil {
				return res.Error
			}
			updated += int(res.RowsAffected)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return updated, nil
}

// UpdateFields implements Store: sets the given fields for the stored codes in
// one statement, returning the number of rows updated (v11 batchUpdateFields).
func (s *GormStore) UpdateFields(ctx context.Context, kind playerconfig.Kind, storedCodes []string, fields map[string]any) (int, error) {
	if len(storedCodes) == 0 {
		return 0, nil
	}
	lowers := make([]string, len(storedCodes))
	for i, c := range storedCodes {
		lowers[i] = strings.ToLower(c)
	}
	sets := make(map[string]any, len(fields)+1)
	for k, v := range fields {
		sets[k] = v
	}
	sets["updated_at"] = s.now().Format(datetimeLayout)
	res := s.db.WithContext(ctx).
		Table(tableOf(kind)).
		Where("LOWER(code) IN ?", lowers).
		Updates(sets)
	if res.Error != nil {
		return 0, res.Error
	}
	return int(res.RowsAffected), nil
}

// UpdateOptionsIsParse implements Store: rewrites options.is_parse for the
// stored codes (downloader batch is_parse) inside one transaction, mirroring
// v11 batchIsParse's read-rewrite-write per row.
func (s *GormStore) UpdateOptionsIsParse(ctx context.Context, kind playerconfig.Kind, storedCodes []string, isParse int) (int, error) {
	if len(storedCodes) == 0 {
		return 0, nil
	}
	now := s.now().Format(datetimeLayout)
	updated := 0
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, code := range storedCodes {
			var rec dictRow
			err := tx.Table(tableOf(kind)).
				Select("id", "options").
				Where("LOWER(code) = LOWER(?)", code).
				Clauses(clause.Locking{Strength: "UPDATE"}).
				Take(&rec).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			opts := playerconfig.Options(rec.Options)
			if opts == nil {
				opts = playerconfig.Options{}
			}
			opts["is_parse"] = isParse
			enc, err := encodeOptionsValue(opts)
			if err != nil {
				return err
			}
			res := tx.Table(tableOf(kind)).
				Where("id = ?", rec.ID).
				Updates(map[string]any{"options": enc, "updated_at": now})
			if res.Error != nil {
				return res.Error
			}
			updated += int(res.RowsAffected)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return updated, nil
}

// queryDictRows reads the per-kind projection through mutate.
func (s *GormStore) queryDictRows(ctx context.Context, kind playerconfig.Kind, mutate func(*gorm.DB) *gorm.DB) ([]dictRow, error) {
	cols, ok := selectColumns[kind]
	if !ok {
		return nil, fmt.Errorf("playerconfigstore: unknown kind %d", kind)
	}
	q := s.db.WithContext(ctx).Table(tableOf(kind)).Select(cols)
	q = mutate(q)
	var rows []dictRow
	if err := q.Scan(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// optionsField is the JSON codec for the options column. A nil/empty Options
// serializes to SQL NULL (v11 encodeOptions returns null for an empty array);
// a SQL NULL scans back to nil. Scan decodes the stored JSON into the typed
// playerconfig.Options (int for target/is_parse, I18n for i18n) so the
// formatter's type assertions keep working after a database round-trip.
type optionsField playerconfig.Options

// Scan implements sql.Scanner.
func (o *optionsField) Scan(src any) error {
	if src == nil {
		*o = nil
		return nil
	}
	var b []byte
	switch v := src.(type) {
	case []byte:
		b = v
	case string:
		b = []byte(v)
	default:
		return fmt.Errorf("playerconfigstore: cannot scan %T into options", src)
	}
	if len(b) == 0 {
		*o = nil
		return nil
	}
	opts, err := decodeOptionsJSON(b)
	if err != nil {
		return err
	}
	*o = optionsField(opts)
	return nil
}

// encodeOptionsValue returns the SQL value for an options map: nil for empty
// (v11 encodeOptions null) and the JSON text otherwise.
func encodeOptionsValue(opts playerconfig.Options) (any, error) {
	if len(opts) == 0 {
		return nil, nil
	}
	b, err := json.Marshal(map[string]any(opts))
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// decodeOptionsJSON decodes the stored options JSON into the typed Options
// shape: target/is_parse become int (JSON numbers decode to float64) and i18n
// becomes playerconfig.I18n, so playerconfig's optInt/optI18n keep working.
func decodeOptionsJSON(b []byte) (playerconfig.Options, error) {
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	if len(m) == 0 {
		return nil, nil
	}
	out := make(playerconfig.Options, len(m))
	for k, v := range m {
		switch k {
		case "target", "is_parse":
			out[k] = jsonNumberToInt(v)
		case "i18n":
			out[k] = decodeI18n(v)
		default:
			out[k] = v
		}
	}
	return out, nil
}

func decodeI18n(v any) playerconfig.I18n {
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	out := make(playerconfig.I18n, len(m))
	for lang, entryAny := range m {
		entry, ok := entryAny.(map[string]any)
		if !ok {
			continue
		}
		e := make(map[string]string, len(entry))
		for field, val := range entry {
			if s, ok := val.(string); ok {
				e[field] = s
			}
		}
		if len(e) > 0 {
			out[lang] = e
		}
	}
	return out
}

func jsonNumberToInt(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	}
	return 0
}

// isUniqueViolation reports whether err is a primary-key / unique-index
// conflict. glebarez/sqlite translates SQLITE_CONSTRAINT_* to
// gorm.ErrDuplicatedKey when TranslateError is on; the string check covers the
// raw driver error and the MySQL 1062 "Duplicate entry" text.
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	s := err.Error()
	return strings.Contains(s, "UNIQUE constraint failed") ||
		strings.Contains(s, "PRIMARY KEY constraint failed") ||
		strings.Contains(s, "Duplicate entry")
}
