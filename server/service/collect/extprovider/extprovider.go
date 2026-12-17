// Package extprovider implements the D10 外部数据源（ext_provider）CRUD 与校验
// slice: the v11 ExtProviderService create/update/delete partial-update
// semantics together with the field validation performed before persisting an
// external data-source provider row
// (app/common/service/ext/ExtProviderService.php:38,117,132,148,167,220).
//
// The slice reproduces v11 faithfully:
//
//   - `type` 首批只实现 `api`（v11 取舍 11）：`scrape`/`federation` 是已登记
//     但未实装的接入方式，保存时直接 422 `ext_provider_type_unsupported` 且不落库；
//     完全未知的 type 是 `validation_failed`（422）；
//   - `code` 是数据源标识，唯一键（uk_code），创建后不可修改（更新提交不同
//     code 是 `validation_failed`）；重复 code 由适配层把唯一约束冲突映射回
//     `validation_failed`（v11 捕获 DuplicateException 后抛 ValidationFailed）；
//   - `conf` 是字段白名单 JSON：`url`/`mid` 必填，`appid`/`appkey`/`param`/
//     `collect_type`/`remark` 可选；`url` 必须是 http(s):// 绝对地址，
//     `mid` 限于 [1,2,8,9,11,12]（与 collect 的 mid 取值一致）；
//   - `appkey` 是出站鉴权密钥：读取时掩码，回写占位串 `********` 按"未修改"
//     处理（SecretMask::hide/isMask，:684,696 口径）。
//
// The package is self-contained: persistence is expressed through the Store
// interface so a later GORM adapter can plug the `ext_provider` table (with its
// uk_code unique key) without touching this package. Tests run against an
// in-memory store with synthetic values only; no database, network or real
// credentials are involved.
//
// The ext_sync_job 参数快照与 ext_sync_log 运行日志模型 live in the sibling
// file syncjob.go; their HTTP endpoints (V28805–V28960) and the queue dispatch
// (app/common/job/Ext/SyncJob) are the integrator's wiring concern and are not
// part of this slice.
//
// Out of scope here and left to later slices / the integrator: the
// /admin/ext-providers HTTP handler, the Casbin `ext.*` permission points, the
// route registration, and the GORM Store adapter. V28603–V28960 remain unwired
// (HTTP controllers/routes are registered centrally by the integrator, not by
// this pure service package).
package extprovider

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
	CodeValidation      = "validation_failed"             // v11 ErrorCode::ValidationFailed, HTTP 422
	CodeNotFound        = "not_found"                     // v11 ErrorCode::NotFound, HTTP 404
	CodeTypeUnsupported = "ext_provider_type_unsupported" // v11 ErrorCode::ExtProviderTypeUnsupported, HTTP 422
)

// Sentinel errors. They are returned directly (unwrapped) or wrapped with
// fmt.Errorf("%w", ...) so callers can use errors.Is; Code maps them back to
// their v11 machine codes.
var (
	ErrValidation      = errors.New("extprovider: validation_failed")
	ErrNotFound        = errors.New("extprovider: not_found")
	ErrTypeUnsupported = errors.New("extprovider: ext_provider_type_unsupported")
	// ErrCodeConflict is the store-level unique-key conflict surfaced by the
	// adapter when inserting a code that already exists (v11 catches think
	// DuplicateException on the uk_code unique key). The service maps it back to
	// ErrValidation (validation_failed, HTTP 422), exactly like v11.
	ErrCodeConflict = errors.New("extprovider: store uk_code conflict")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrTypeUnsupported):
		return CodeTypeUnsupported
	case errors.Is(err, ErrValidation):
		return CodeValidation
	default:
		return ""
	}
}

// Type values for the ext_provider.type column.
const (
	// TypeAPI is the maccms-protocol resource station (the only implemented
	//接入方式 in v11, 取舍 11).
	TypeAPI = "api"
	// TypeScrape is the declared-but-unimplemented scrape 接入方式.
	TypeScrape = "scrape"
	// TypeFederation is the declared-but-unimplemented federation 接入方式.
	TypeFederation = "federation"
)

// AllowedTypes mirrors ExtProviderService::ALLOWED_TYPES — the registered type
// vocabulary. scrape/federation are legal vocabulary but saving them is
// ErrTypeUnsupported (v11 取舍 11).
var AllowedTypes = []string{TypeAPI, TypeScrape, TypeFederation}

// AllowedMids mirrors ExtProviderService::CONF_ALLOWED_MID (==
// CollectService::ALLOWED_MID): 自定义资源站可含 actor/role/website (issue
// #766). MidComment (13) is the ingest pseudo-mid and is deliberately not a
// provider mid.
var AllowedMids = []int{
	int(dedupe.MidVod), int(dedupe.MidArt), int(dedupe.MidActor),
	int(dedupe.MidRole), int(dedupe.MidWebsite), int(dedupe.MidManga),
}

// ConfCollectType values for the conf.collect_type field: 1=json, 2=xml.
const (
	ConfCollectTypeJSON = 1
	ConfCollectTypeXML  = 2
)

// Field bounds mirrored from ExtProviderService private constants.
const (
	codeMaxLength   = 32
	nameMaxLength   = 80
	appFieldMax     = 60
	paramMaxLength  = 255
	remarkMaxLength = 255
	urlMaxLength    = 255
)

// SecretMask is the fixed placeholder returned for a non-empty conf.appkey, and
// the string an admin write must treat as "unchanged". It must stay
// byte-identical to collectcfg.SecretMask and v11 SecretMask::MASK.
const SecretMask = "********"

// codeRe mirrors ExtProviderService::assertCode:
// ^[A-Za-z0-9_-]{1,32}$.
var codeRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

// Conf is the normalized ext_provider.conf JSON object (v11 assertConf
// output): url and mid are required, collect_type defaults to 1, the rest
// default to "". AppKey holds the plaintext secret in Row; the admin-facing
// Item masks it.
type Conf struct {
	URL         string `json:"url"`
	Mid         int    `json:"mid"`
	CollectType int    `json:"collect_type"`
	AppID       string `json:"appid"`
	AppKey      string `json:"appkey"`
	Param       string `json:"param"`
	Remark      string `json:"remark"`
}

// ConfWrite is the conf input payload. A non-nil pointer field is "present": it
// is validated. A nil field is "absent": url/mid are required (nil is rejected),
// collect_type defaults to 1, and appid/appkey/param/remark default to "".
// This mirrors v11's array_key_exists-based conf handling.
type ConfWrite struct {
	URL         *string `json:"url"`
	Mid         *int    `json:"mid"`
	AppID       *string `json:"appid"`
	AppKey      *string `json:"appkey"`
	Param       *string `json:"param"`
	CollectType *int    `json:"collect_type"`
	Remark      *string `json:"remark"`
}

// Write is the create/update payload. A non-nil pointer field is "present": it
// is validated and written. A nil field is "absent": on create it receives the
// documented default (code/name/conf required), on update it keeps the stored
// value (partial update). This mirrors v11's array_key_exists-based $data
// handling.
type Write struct {
	Code    *string    `json:"code"`
	Name    *string    `json:"name"`
	Enabled *int       `json:"enabled"`
	Type    *string    `json:"type"`
	Conf    *ConfWrite `json:"conf"`
}

// Row is a fully-materialized ext_provider record (the stored representation).
// Conf.AppKey holds the plaintext secret; the admin-facing Item masks it.
type Row struct {
	ID        int64
	Code      string
	Name      string
	Enabled   int
	Type      string
	Conf      Conf
	CreatedAt string
	UpdatedAt string
}

// Item is the admin-facing ext_provider detail (v11 ExtProviderService::format):
// conf.appkey is masked and the pending_binding handoff field is dropped.
type Item struct {
	ID        int64  `json:"id"`
	Code      string `json:"code"`
	Name      string `json:"name"`
	Enabled   int    `json:"enabled"`
	Type      string `json:"type"`
	Conf      Conf   `json:"conf"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// Page is a paginated list result.
type Page struct {
	Items []Item `json:"items"`
	Total int64  `json:"total"`
}

// Store is the persistence boundary for the ext_provider table. A GORM adapter
// implements it in production (with the uk_code unique key); MemoryStore backs
// tests and local dev. The adapter owns the surrounding transaction and row
// lock: v11 wraps every create/update/delete in DeadlockRetry +
// Db::transaction with lock(true) on the row.
type Store interface {
	// Find returns the raw row (plaintext Conf.AppKey) or ErrNotFound.
	Find(ctx context.Context, id int64) (*Row, error)
	// Insert persists a new row and returns its assigned id. It must return
	// ErrCodeConflict when the code already exists (the uk_code unique key).
	Insert(ctx context.Context, row Row) (int64, error)
	// Update writes only the changed fields of patch and must return
	// ErrNotFound when the row does not exist. The adapter owns updated_at.
	Update(ctx context.Context, id int64, patch Write) error
	// Delete removes the row, or ErrNotFound when it does not exist.
	Delete(ctx context.Context, id int64) error
	// List returns rows (v11 orders by id asc), page is 1-based, and the total
	// count.
	List(ctx context.Context, page, perPage int) ([]Row, int64, error)
}

// Service implements the D10 external data-source provider CRUD slice.
type Service struct {
	store Store
}

// New returns a Service backed by the given store.
func New(store Store) *Service { return &Service{store: store} }

// List returns the ext_provider rows ordered by id asc, paginated, with the
// conf.appkey masked.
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

// Detail returns the admin-facing detail (masked conf.appkey) or ErrNotFound.
func (s *Service) Detail(ctx context.Context, id int64) (*Item, error) {
	row, err := s.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	return format(row), nil
}

// Create validates the payload and inserts a new ext_provider row, returning
// the admin-facing detail (masked conf.appkey). A scrape/federation type is
// ErrTypeUnsupported (422) and nothing is persisted; a duplicate code is
// ErrValidation (422).
func (s *Service) Create(ctx context.Context, w Write) (*Item, error) {
	row, err := s.persist(ctx, nil, w)
	if err != nil {
		return nil, err
	}
	return format(row), nil
}

// Update applies a partial update to the ext_provider row (only present fields
// are written) and returns the admin-facing detail (masked conf.appkey).
func (s *Service) Update(ctx context.Context, id int64, w Write) (*Item, error) {
	row, err := s.persist(ctx, &id, w)
	if err != nil {
		return nil, err
	}
	return format(row), nil
}

// Delete removes the ext_provider row, or ErrNotFound when it does not exist.
func (s *Service) Delete(ctx context.Context, id int64) error {
	return s.store.Delete(ctx, id)
}

// persist implements the v11 ExtProviderService::save/persist partial-update
// pipeline. It reads the existing row (for updates), validates every present
// field, then inserts or writes the changed fields only.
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

	// code (required on create, primary-key semantics — immutable on update).
	var code string
	if w.Code != nil {
		c, err := assertCode(*w.Code)
		if err != nil {
			return nil, err
		}
		if !isNew && c != existing.Code {
			return nil, fmt.Errorf("%w: code is immutable", ErrValidation)
		}
		code = c
	} else if isNew {
		return nil, fmt.Errorf("%w: code is required", ErrValidation)
	} else {
		code = existing.Code
	}

	// name (required on create).
	var name string
	if w.Name != nil {
		n, err := validateGuardedString(*w.Name, nameMaxLength, true)
		if err != nil {
			return nil, err
		}
		name = n
	} else if isNew {
		return nil, fmt.Errorf("%w: name is required", ErrValidation)
	} else {
		name = existing.Name
	}

	// enabled (default 1, only 0/1 allowed).
	var enabled int
	if w.Enabled != nil {
		if *w.Enabled != 0 && *w.Enabled != 1 {
			return nil, fmt.Errorf("%w: enabled must be 0 or 1, got %d", ErrValidation, *w.Enabled)
		}
		enabled = *w.Enabled
	} else if isNew {
		enabled = 1
	} else {
		enabled = existing.Enabled
	}

	// type (default api; scrape/federation are ErrTypeUnsupported, unknown is
	// ErrValidation).
	var typ string
	if w.Type != nil {
		t := *w.Type
		if !isAllowedType(t) {
			return nil, fmt.Errorf("%w: unknown type %q", ErrValidation, t)
		}
		if t != TypeAPI {
			return nil, ErrTypeUnsupported
		}
		typ = t
	} else if isNew {
		typ = TypeAPI
	} else {
		typ = existing.Type
	}

	// conf (required on create).
	var conf Conf
	if w.Conf != nil {
		c, err := normalizeConf(*w.Conf)
		if err != nil {
			return nil, err
		}
		// Mask round-trip: a placeholder appkey write is treated as "unchanged"
		// and the real key is restored from the locked row.
		if c.AppKey == SecretMask && existing != nil {
			c.AppKey = existing.Conf.AppKey
		}
		conf = c
	} else if isNew {
		return nil, fmt.Errorf("%w: conf is required", ErrValidation)
	} else {
		conf = existing.Conf
	}

	patch := Write{
		Code:    &code,
		Name:    &name,
		Enabled: &enabled,
		Type:    &typ,
		Conf:    &ConfWrite{},
	}
	patch.Conf.URL = &conf.URL
	patch.Conf.Mid = &conf.Mid
	patch.Conf.AppID = &conf.AppID
	patch.Conf.AppKey = &conf.AppKey
	patch.Conf.Param = &conf.Param
	patch.Conf.CollectType = &conf.CollectType
	patch.Conf.Remark = &conf.Remark

	if isNew {
		row := Row{
			Code:    code,
			Name:    name,
			Enabled: enabled,
			Type:    typ,
			Conf:    conf,
		}
		newID, err := s.store.Insert(ctx, row)
		if err != nil {
			if errors.Is(err, ErrCodeConflict) {
				return nil, fmt.Errorf("%w: code %q already exists", ErrValidation, code)
			}
			return nil, err
		}
		return s.store.Find(ctx, newID)
	}

	if err := s.store.Update(ctx, *id, patch); err != nil {
		if errors.Is(err, ErrCodeConflict) {
			return nil, fmt.Errorf("%w: code %q already exists", ErrValidation, code)
		}
		return nil, err
	}
	return s.store.Find(ctx, *id)
}

// isAllowedType reports whether t is in the registered type vocabulary.
func isAllowedType(t string) bool {
	for _, a := range AllowedTypes {
		if a == t {
			return true
		}
	}
	return false
}

// isAllowedMid reports whether mid is a provider conf mid.
func isAllowedMid(mid int) bool {
	for _, a := range AllowedMids {
		if a == mid {
			return true
		}
	}
	return false
}

// assertCode mirrors v11 assertCode: ^[A-Za-z0-9_-]{1,32}$.
func assertCode(value string) (string, error) {
	if !codeRe.MatchString(value) {
		return "", fmt.Errorf("%w: code must match ^[A-Za-z0-9_-]{1,32}$", ErrValidation)
	}
	return value, nil
}

// normalizeConf mirrors v11 assertConf: url/mid required, collect_type in
// [1,2] (default 1), appid/appkey (<=60), param (<=255), remark (<=255).
func normalizeConf(c ConfWrite) (Conf, error) {
	if c.URL == nil {
		return Conf{}, fmt.Errorf("%w: conf.url is required", ErrValidation)
	}
	u, err := validateURL(*c.URL)
	if err != nil {
		return Conf{}, err
	}

	if c.Mid == nil {
		return Conf{}, fmt.Errorf("%w: conf.mid is required", ErrValidation)
	}
	mid := *c.Mid
	if !isAllowedMid(mid) {
		return Conf{}, fmt.Errorf("%w: conf.mid must be one of [1,2,8,9,11,12], got %d", ErrValidation, mid)
	}

	collectType := ConfCollectTypeJSON
	if c.CollectType != nil {
		if *c.CollectType != ConfCollectTypeJSON && *c.CollectType != ConfCollectTypeXML {
			return Conf{}, fmt.Errorf("%w: conf.collect_type must be 1 or 2, got %d", ErrValidation, *c.CollectType)
		}
		collectType = *c.CollectType
	}

	appID := ""
	if c.AppID != nil {
		v, err := validateGuardedString(*c.AppID, appFieldMax, false)
		if err != nil {
			return Conf{}, err
		}
		appID = v
	}

	appKey := ""
	if c.AppKey != nil {
		v, err := validateGuardedString(*c.AppKey, appFieldMax, false)
		if err != nil {
			return Conf{}, err
		}
		appKey = v
	}

	param := ""
	if c.Param != nil {
		v, err := validateGuardedString(*c.Param, paramMaxLength, false)
		if err != nil {
			return Conf{}, err
		}
		param = v
	}

	remark := ""
	if c.Remark != nil {
		v, err := validateGuardedString(*c.Remark, remarkMaxLength, false)
		if err != nil {
			return Conf{}, err
		}
		remark = v
	}

	return Conf{
		URL:         u,
		Mid:         mid,
		CollectType: collectType,
		AppID:       appID,
		AppKey:      appKey,
		Param:       param,
		Remark:      remark,
	}, nil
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

// format returns the admin-facing Item for a raw row, masking conf.appkey and
// dropping the pending_binding handoff field (which is never stored in Conf
// anyway).
func format(row *Row) *Item {
	conf := row.Conf
	conf.AppKey = maskAppKey(row.Conf.AppKey)
	return &Item{
		ID:        row.ID,
		Code:      row.Code,
		Name:      row.Name,
		Enabled:   row.Enabled,
		Type:      row.Type,
		Conf:      conf,
		CreatedAt: row.CreatedAt,
		UpdatedAt: row.UpdatedAt,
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

// cloneRow returns a defensive copy of r so stored state is never shared with
// callers. Conf is all value types (string/int), so a plain struct copy is
// already a deep copy.
func cloneRow(r Row) Row {
	return r
}

// applyPatch writes the non-nil fields of patch into r.
func applyPatch(r *Row, patch Write) {
	if patch.Code != nil {
		r.Code = *patch.Code
	}
	if patch.Name != nil {
		r.Name = *patch.Name
	}
	if patch.Enabled != nil {
		r.Enabled = *patch.Enabled
	}
	if patch.Type != nil {
		r.Type = *patch.Type
	}
	if patch.Conf != nil {
		if patch.Conf.URL != nil {
			r.Conf.URL = *patch.Conf.URL
		}
		if patch.Conf.Mid != nil {
			r.Conf.Mid = *patch.Conf.Mid
		}
		if patch.Conf.AppID != nil {
			r.Conf.AppID = *patch.Conf.AppID
		}
		if patch.Conf.AppKey != nil {
			r.Conf.AppKey = *patch.Conf.AppKey
		}
		if patch.Conf.Param != nil {
			r.Conf.Param = *patch.Conf.Param
		}
		if patch.Conf.CollectType != nil {
			r.Conf.CollectType = *patch.Conf.CollectType
		}
		if patch.Conf.Remark != nil {
			r.Conf.Remark = *patch.Conf.Remark
		}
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

// SeedRow registers a pre-existing ext_provider row (used by tests to stage
// update/duplicate scenarios). The id is taken from row.ID.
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

// Insert implements Store. It enforces the uk_code unique key: inserting a code
// that already exists returns ErrCodeConflict.
func (m *MemoryStore) Insert(_ context.Context, row Row) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.rows {
		if r.Code == row.Code {
			return 0, ErrCodeConflict
		}
	}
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

// Update implements Store. It enforces the uk_code unique key for any code
// change (defensive: the service never rewrites code, but a stray adapter must
// not corrupt the unique key).
func (m *MemoryStore) Update(_ context.Context, id int64, patch Write) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[id]
	if !ok {
		return ErrNotFound
	}
	if patch.Code != nil && *patch.Code != r.Code {
		for _, other := range m.rows {
			if other.ID != id && other.Code == *patch.Code {
				return ErrCodeConflict
			}
		}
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

// List implements Store (v11 orders by id asc).
func (m *MemoryStore) List(_ context.Context, page, perPage int) ([]Row, int64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	total := int64(len(m.rows))
	ids := make([]int64, 0, len(m.rows))
	for id := range m.rows {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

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
