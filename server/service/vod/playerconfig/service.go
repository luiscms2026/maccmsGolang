package playerconfig

import (
	"context"
	"errors"
	"strings"
)

// Kind identifies one of the three dictionary tables.
type Kind int

// The three dictionaries.
const (
	KindPlayer Kind = iota + 1
	KindPlayServer
	KindDownloader
)

// String returns the table name (v11 ConcernsCodeDictionary::table()).
func (k Kind) String() string {
	switch k {
	case KindPlayer:
		return "player"
	case KindPlayServer:
		return "play_server"
	case KindDownloader:
		return "downloader"
	}
	return ""
}

// spec is the per-kind behaviour table (column whitelist, option keys, i18n
// field widths, reference tables and batch fields).
type spec struct {
	allowedKeys      []string
	scalarOptionKeys []string
	i18nFields       map[string]int
	referenceTables  [][2]string
	batchFieldKeys   []string
}

var specs = map[Kind]spec{
	KindPlayer: {
		allowedKeys:      []string{"code", "name", "show_name", "status", "sort", "target", "parse_url", "is_parse", "tip", "options"},
		scalarOptionKeys: []string{"description", "js"},
		i18nFields:       map[string]int{"show_name": 60, "description": 255, "tip": 255},
		referenceTables:  [][2]string{{"vod_play_source", "flag"}},
		batchFieldKeys:   []string{"status", "sort", "parse_url", "is_parse"},
	},
	KindPlayServer: {
		allowedKeys:      []string{"code", "name", "status", "sort", "options"},
		scalarOptionKeys: []string{"description", "tip"},
		i18nFields:       map[string]int{"name": 60, "description": 255, "tip": 255},
		referenceTables:  [][2]string{{"vod_play_source", "server"}, {"vod_down_source", "server"}},
		batchFieldKeys:   []string{"status", "sort"},
	},
	KindDownloader: {
		allowedKeys:      []string{"code", "name", "show_name", "status", "sort", "options"},
		scalarOptionKeys: []string{"description", "tip", "target", "is_parse", "parse_url"},
		i18nFields:       map[string]int{"show_name": 60, "description": 255, "tip": 255},
		referenceTables:  [][2]string{{"vod_down_source", "flag"}},
		batchFieldKeys:   []string{"status", "sort", "is_parse"},
	},
}

// ListResult is the paginated list output (v11 ApiResponse::paginated).
type ListResult struct {
	Items []map[string]any `json:"items"`
	Total int              `json:"total"`
}

// SortItem is one entry of the PATCH sorts payload ({code, sort}).
type SortItem struct {
	Code string
	Sort int
}

// Service implements the D02 dictionary CRUD slice for the three tables.
type Service struct {
	store Store
	langs LangPolicy
}

// New returns a Service backed by the given store. langs supplies the enabled
// languages and default language for options.i18n normalization (zero value
// uses the nine v11 languages with zh-Hans default).
func New(store Store, langs LangPolicy) *Service {
	return &Service{store: store, langs: langs}
}

// List returns the paginated dictionary rows ordered by (sort ASC, id ASC).
func (s *Service) List(ctx context.Context, kind Kind, page, perPage int) (*ListResult, error) {
	if page < 1 || perPage < 1 || perPage > 100 {
		return nil, ErrValidationFailed
	}
	rows, total, err := s.store.List(ctx, kind, page, perPage)
	if err != nil {
		return nil, err
	}
	items := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		items = append(items, format(kind, r))
	}
	return &ListResult{Items: items, Total: total}, nil
}

// Show returns the formatted row for a URL-path code (non-conforming code 404).
func (s *Service) Show(ctx context.Context, kind Kind, code string) (map[string]any, error) {
	code, err := normalizePathCode(code)
	if err != nil {
		return nil, err
	}
	return s.showByCode(ctx, kind, code)
}

// Create inserts a new dictionary row. A duplicate code (case-insensitive, the
// uk_code unique key) fails with the kind's *code_duplicate error.
func (s *Service) Create(ctx context.Context, kind Kind, data map[string]any) (map[string]any, error) {
	raw, _, err := stringField(data, "code")
	if err != nil {
		return nil, err
	}
	code, err := normalizeCode(raw)
	if err != nil {
		return nil, err
	}
	if _, found, err := s.store.FindByCode(ctx, kind, code); err != nil {
		return nil, err
	} else if found {
		return nil, kind.duplicateErr()
	}

	row, err := s.build(kind, data, code)
	if err != nil {
		return nil, err
	}
	if err := s.store.Insert(ctx, kind, row); err != nil {
		if errors.Is(err, ErrCodeConflict) {
			return nil, kind.duplicateErr()
		}
		return nil, err
	}
	return s.showByCode(ctx, kind, code)
}

// Update applies a partial update to the row identified by code. Only the keys
// present in data are changed; code is primary-key semantics and is never
// rewritten (a differing submitted code fails 422).
func (s *Service) Update(ctx context.Context, kind Kind, code string, data map[string]any) (map[string]any, error) {
	code, err := normalizePathCode(code)
	if err != nil {
		return nil, err
	}
	row, found, err := s.store.FindByCode(ctx, kind, code)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNotFound
	}
	if err := assertCodeUnchanged(code, data); err != nil {
		return nil, err
	}
	attrs, err := s.build(kind, mergeData(kind, *row, data), code)
	if err != nil {
		return nil, err
	}
	attrs.ID = row.ID
	if err := s.store.Update(ctx, kind, attrs); err != nil {
		return nil, err
	}
	return s.showByCode(ctx, kind, code)
}

// Delete removes the rows for the given codes as an all-or-nothing batch: any
// missing code fails 404, any code still referenced by a vod line fails with
// the kind's *in_use error (v11 ConcernsCodeDictionary::deleteByCodes).
func (s *Service) Delete(ctx context.Context, kind Kind, codes []string) error {
	codes, err := normalizeCodes(codes)
	if err != nil {
		return err
	}
	stored, err := s.store.LockedFind(ctx, kind, codes)
	if err != nil {
		return err
	}
	if len(stored) != len(codes) {
		return ErrNotFound
	}
	refs, err := s.store.Referenced(ctx, kind, specs[kind].referenceTables, stored)
	if err != nil {
		return err
	}
	for _, code := range stored {
		if refs[strings.ToLower(code)] {
			return kind.inUseErr()
		}
	}
	return s.store.DeleteByCodes(ctx, kind, stored)
}

// Batch applies one of the kind's batch fields to the given codes, only
// affecting the codes that exist, and returns the number of rows updated (v11
// batchUpdateFields — tolerant, not all-or-nothing).
func (s *Service) Batch(ctx context.Context, kind Kind, codes []string, data map[string]any) (int, error) {
	codes, err := normalizeCodes(codes)
	if err != nil {
		return 0, err
	}
	field, value, err := s.batchChoice(kind, data)
	if err != nil {
		return 0, err
	}
	stored, err := s.store.LockedFind(ctx, kind, codes)
	if err != nil {
		return 0, err
	}
	if len(stored) == 0 {
		return 0, nil
	}
	// is_parse is a top-level player column but lives in options for downloader
	// (v11 PlayerService::batchFields vs DownloaderService::batchIsParse).
	if field == "is_parse" && kind == KindDownloader {
		return s.store.UpdateOptionsIsParse(ctx, kind, stored, value.(int))
	}
	return s.store.UpdateFields(ctx, kind, stored, map[string]any{field: value})
}

// Sorts applies a one-shot per-code sort submission (v11 updateSorts): a
// missing or non-conforming code is skipped, the last occurrence of a code
// wins, and the number of rows actually updated is returned.
func (s *Service) Sorts(ctx context.Context, kind Kind, items []SortItem) (int, error) {
	if len(items) == 0 || len(items) > maxCodes {
		return 0, ErrValidationFailed
	}
	sorts := make(map[string]int, len(items))
	for _, item := range items {
		if item.Code == "" || item.Sort < 0 || item.Sort > maxSort {
			return 0, ErrValidationFailed
		}
		sorts[strings.ToLower(normalizeCodeLenient(item.Code))] = item.Sort
	}
	return s.store.UpdateSorts(ctx, kind, sorts)
}

// Import upserts a dictionary row: a new code creates it, an existing code
// updates it (v11 import — unconditional overwrite semantics).
func (s *Service) Import(ctx context.Context, kind Kind, data map[string]any) (map[string]any, error) {
	raw, ok := data["code"].(string)
	if !ok {
		return nil, ErrValidationFailed
	}
	code, err := normalizeCode(raw)
	if err != nil {
		return nil, err
	}
	data["code"] = code
	if _, found, err := s.store.FindByCode(ctx, kind, code); err != nil {
		return nil, err
	} else if !found {
		return s.Create(ctx, kind, data)
	}
	return s.Update(ctx, kind, code, data)
}

// Export returns the v11 JSON shape for a code (same as Show).
func (s *Service) Export(ctx context.Context, kind Kind, code string) (map[string]any, error) {
	return s.Show(ctx, kind, code)
}

// BatchDelete deletes the codes it can, skipping missing (not_found) and
// still-referenced (in_use) ones (v11 deleteSkipping).
func (s *Service) BatchDelete(ctx context.Context, kind Kind, codes []string) (*BatchDeleteResult, error) {
	codes, err := normalizeCodes(codes)
	if err != nil {
		return nil, err
	}
	stored, err := s.store.LockedFind(ctx, kind, codes)
	if err != nil {
		return nil, err
	}
	refs, err := s.store.Referenced(ctx, kind, specs[kind].referenceTables, stored)
	if err != nil {
		return nil, err
	}
	found := make(map[string]string, len(stored))
	for _, c := range stored {
		found[strings.ToLower(c)] = c
	}
	result := &BatchDeleteResult{}
	for _, code := range codes {
		storedCode, ok := found[strings.ToLower(code)]
		if !ok {
			result.Skipped = append(result.Skipped, BatchDeleteSkip{Code: code, Reason: "not_found"})
			continue
		}
		if refs[strings.ToLower(code)] {
			result.Skipped = append(result.Skipped, BatchDeleteSkip{Code: storedCode, Reason: "in_use"})
			continue
		}
		result.Deleted = append(result.Deleted, storedCode)
	}
	if len(result.Deleted) > 0 {
		if err := s.store.DeleteByCodes(ctx, kind, result.Deleted); err != nil {
			return nil, err
		}
	}
	return result, nil
}

// showByCode re-reads and formats a row (used by create/update to return the
// persisted shape).
func (s *Service) showByCode(ctx context.Context, kind Kind, code string) (map[string]any, error) {
	row, found, err := s.store.FindByCode(ctx, kind, code)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNotFound
	}
	return format(kind, *row), nil
}

// batchChoice validates the batch payload (codes excluded, exactly one field)
// and returns the chosen field and its normalized value (v11 batchFields).
func (s *Service) batchChoice(kind Kind, data map[string]any) (string, any, error) {
	sp := specs[kind]
	allowed := append([]string{"codes"}, sp.batchFieldKeys...)
	if err := assertNoUnknownKeys(data, allowed); err != nil {
		return "", nil, err
	}
	var chosen []string
	for _, f := range sp.batchFieldKeys {
		if _, present := data[f]; present {
			chosen = append(chosen, f)
		}
	}
	if len(chosen) != 1 {
		return "", nil, ErrValidationFailed
	}
	field := chosen[0]
	switch field {
	case "status":
		v, err := uintField(data, "status", 0, 0, 1)
		return field, v, err
	case "sort":
		v, err := uintField(data, "sort", 0, 0, maxSort)
		return field, v, err
	case "parse_url":
		v, _, err := stringField(data, "parse_url")
		if err != nil {
			return "", nil, err
		}
		if err := assertParseURL(v); err != nil {
			return "", nil, err
		}
		return field, v, nil
	case "is_parse":
		v, err := assertFlag(data["is_parse"])
		return field, v, err
	}
	return "", nil, ErrValidationFailed
}

// build validates and assembles a Row from a payload (v11 buildAttributes).
func (s *Service) build(kind Kind, data map[string]any, code string) (Row, error) {
	sp := specs[kind]
	if err := assertNoUnknownKeys(data, sp.allowedKeys); err != nil {
		return Row{}, err
	}

	name := ""
	if v, present, err := stringField(data, "name"); err != nil {
		return Row{}, err
	} else if present {
		name = strings.Trim(v, phpTrimChars)
	}
	if name == "" {
		name = code
	}
	if _, err := assertText(name, 60); err != nil {
		return Row{}, err
	}

	row := Row{Code: code, Name: name}
	var err error
	if row.Status, err = uintField(data, "status", 1, 0, 1); err != nil {
		return Row{}, err
	}
	if row.Sort, err = uintField(data, "sort", 0, 0, maxSort); err != nil {
		return Row{}, err
	}

	switch kind {
	case KindPlayer:
		if row.ShowName, err = trimmedTextField(data, "show_name", 60); err != nil {
			return Row{}, err
		}
		if row.Target, err = uintField(data, "target", 0, 0, 1); err != nil {
			return Row{}, err
		}
		if row.IsParse, err = uintField(data, "is_parse", 0, 0, 1); err != nil {
			return Row{}, err
		}
		if row.Tip, err = trimmedTextField(data, "tip", 255); err != nil {
			return Row{}, err
		}
		if row.ParseURL, err = parseURLField(data); err != nil {
			return Row{}, err
		}
	case KindDownloader:
		if row.ShowName, err = trimmedTextField(data, "show_name", 60); err != nil {
			return Row{}, err
		}
	}

	opts, err := s.optionsField(kind, data)
	if err != nil {
		return Row{}, err
	}
	row.Options = opts
	return row, nil
}

// parseURLField reads data["parse_url"] (default "") and validates it (player
// top-level column).
func parseURLField(data map[string]any) (string, error) {
	v, present, err := stringField(data, "parse_url")
	if err != nil || !present {
		return "", err
	}
	if err := assertParseURL(v); err != nil {
		return "", err
	}
	return v, nil
}

// optionsField reads and normalizes data["options"] for the kind. Absent →
// empty; present null → 422 (v11 arrayIfPresent).
func (s *Service) optionsField(kind Kind, data map[string]any) (Options, error) {
	sp := specs[kind]
	raw, present := data["options"]
	if !present {
		return nil, nil
	}
	if raw == nil {
		return nil, ErrValidationFailed
	}
	return normalizeOptions(raw, sp.scalarOptionKeys, sp.i18nFields, s.langs)
}

// mergeData overlays the submitted keys (except code) over the row's current
// fields, mirroring v11 *Service::mergedData. It always re-submits the full
// field set plus the decoded options so build re-validates everything.
func mergeData(kind Kind, row Row, data map[string]any) map[string]any {
	merged := map[string]any{}
	switch kind {
	case KindPlayer:
		merged["name"] = row.Name
		merged["show_name"] = row.ShowName
		merged["status"] = row.Status
		merged["sort"] = row.Sort
		merged["target"] = row.Target
		merged["parse_url"] = row.ParseURL
		merged["is_parse"] = row.IsParse
		merged["tip"] = row.Tip
	case KindPlayServer:
		merged["name"] = row.Name
		merged["status"] = row.Status
		merged["sort"] = row.Sort
	case KindDownloader:
		merged["name"] = row.Name
		merged["show_name"] = row.ShowName
		merged["status"] = row.Status
		merged["sort"] = row.Sort
	}
	if row.Options == nil {
		merged["options"] = map[string]any{}
	} else {
		merged["options"] = map[string]any(row.Options)
	}
	for k, v := range data {
		if k == "code" {
			continue
		}
		merged[k] = v
	}
	return merged
}

// format returns the v11 JSON shape of a row (v11 *Service::format).
func format(kind Kind, row Row) map[string]any {
	switch kind {
	case KindPlayer:
		return map[string]any{
			"code":      row.Code,
			"name":      row.Name,
			"show_name": row.ShowName,
			"status":    row.Status,
			"sort":      row.Sort,
			"target":    row.Target,
			"parse_url": row.ParseURL,
			"is_parse":  row.IsParse,
			"tip":       row.Tip,
			"options": map[string]any{
				"description": optString(row.Options, "description"),
				"js":          optString(row.Options, "js"),
				"i18n":        optI18n(row.Options),
			},
		}
	case KindPlayServer:
		return map[string]any{
			"code":   row.Code,
			"name":   row.Name,
			"status": row.Status,
			"sort":   row.Sort,
			"options": map[string]any{
				"description": optString(row.Options, "description"),
				"tip":         optString(row.Options, "tip"),
				"i18n":        optI18n(row.Options),
			},
		}
	case KindDownloader:
		return map[string]any{
			"code":      row.Code,
			"name":      row.Name,
			"show_name": row.ShowName,
			"status":    row.Status,
			"sort":      row.Sort,
			"options": map[string]any{
				"description": optString(row.Options, "description"),
				"tip":         optString(row.Options, "tip"),
				"target":      optInt(row.Options, "target"),
				"is_parse":    optInt(row.Options, "is_parse"),
				"parse_url":   optString(row.Options, "parse_url"),
				"i18n":        optI18n(row.Options),
			},
		}
	}
	return nil
}

// assertNoUnknownKeys enforces the top-level payload whitelist (v11
// assertNoUnknownKeys).
func assertNoUnknownKeys(data map[string]any, allowed []string) error {
	allowedSet := make(map[string]bool, len(allowed))
	for _, k := range allowed {
		allowedSet[k] = true
	}
	for k := range data {
		if !allowedSet[k] {
			return ErrValidationFailed
		}
	}
	return nil
}
