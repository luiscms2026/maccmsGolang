// Package replaceflag implements the D02 「批量精确替换 flag」 slice for
// POST /admin/vods/replace-flag (v11 Vod.php:175 → VodService::replaceFlag,
// app/common/service/VodService.php:2506).
//
// replaceFlag replaces every exact occurrence of the play/download source
// `flag` value `old` with `new`, in vod_play_source and vod_down_source,
// scoped by play / down / both. The rules mirror v11 exactly:
//
//   - the request accepts only the keys old / new / scope;
//   - old and new are required, non-null strings, normalized through
//     normalizePlayCode (trim; a pure-digit code gains a trailing "_"; then the
//     whole code must match ^[A-Za-z0-9_-]{1,30}$);
//   - after normalization old == new is rejected with validation_failed (422);
//   - scope defaults to both; when present it must be the string play, down or
//     both (a null scope is the same as absent, per PHP `?? 'both'`);
//   - the replacement is an exact match (WHERE flag = old), never a substring
//     replace;
//   - rows are processed id-ascending in chunks of 1000, each chunk updated
//     under deadlock retry while re-checking flag = old, so a row changed
//     concurrently is never clobbered and the loop always terminates;
//   - when either table's affected count is positive the vod public-cache
//     domain is bumped exactly once, after the work, and never on a failure.
//
// The package depends only on the D02 vod entity models (VodPlaySource /
// VodDownSource) and a *gorm.DB; the HTTP adapter owns permission checks,
// request binding and the response envelope. Until that adapter lands, tests
// exercise the service against a temp-file SQLite database with synthetic rows.
package replaceflag

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
)

// CodeValidationFailed is the single machine code for every rejection in this
// slice (v11 ErrorCode::ValidationFailed → HTTP 422).
const CodeValidationFailed = "validation_failed"

// Scope constants, mirroring v11's ['play', 'down', 'both'] set.
const (
	ScopePlay = "play"
	ScopeDown = "down"
	ScopeBoth = "both"
)

// chunkSize mirrors v11 VodService::BATCH_CHUNK_SIZE (1000): each id-ascending
// update batch covers at most this many rows.
const chunkSize = 1000

// deadlockRetryLimit mirrors v11 DeadlockRetry::RETRY_LIMIT.
const deadlockRetryLimit = 3

// Request is the raw replace-flag request body decoded as a JSON object. Keys
// hold raw JSON values so presence stays distinguishable from null, matching
// v11's array_key_exists + === null checks.
type Request map[string]json.RawMessage

// Parsed is the validated, normalized replace-flag request. Old and New are the
// final play-code values (post normalizePlayCode); Scope is always one of
// ScopePlay / ScopeDown / ScopeBoth.
type Parsed struct {
	Old   string
	New   string
	Scope string
}

// Result mirrors v11's return shape {play, down}: the number of rows updated in
// each source table.
type Result struct {
	Play int `json:"play"`
	Down int `json:"down"`
}

// ValidationError is a structured replace-flag validation failure. Code is
// always CodeValidationFailed; Field carries the offending request key for the
// unknown-key case (v11 issue #1719), empty otherwise.
type ValidationError struct {
	Code  string
	Field string
}

func (e *ValidationError) Error() string {
	if e.Field != "" {
		return e.Code + ": " + e.Field
	}
	return e.Code
}

// ValidationCode returns the machine code of a ValidationError, or "" if err is
// not one. It is the cheap assertion hook for tests and HTTP adapters.
func ValidationCode(err error) string {
	var ve *ValidationError
	if errors.As(err, &ve) {
		return ve.Code
	}
	return ""
}

// playCodeRe is v11 normalizePlayCode's final shape check.
var playCodeRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,30}$`)

// fieldNameRe mirrors v11 RequestKeyName::forField: only an identifier-shaped
// key is reflected back in the failure envelope `field`.
var fieldNameRe = regexp.MustCompile(`\A[A-Za-z0-9_]{1,64}\z`)

// Validate enforces the replace-flag request rules in v11 replaceFlag order and
// returns the normalized request. It never touches storage.
func Validate(req Request) (*Parsed, error) {
	// 1. Unknown keys (v11 assertNoUnknownKeys(['old','new','scope'])).
	for k := range req {
		if k != "old" && k != "new" && k != "scope" {
			return nil, &ValidationError{Code: CodeValidationFailed, Field: fieldName(k)}
		}
	}

	// 2. old and new are required and non-null (v11 array_key_exists + === null).
	oldRaw, hasOld := req["old"]
	newRaw, hasNew := req["new"]
	if !hasOld || !hasNew || isJSONNull(oldRaw) || isJSONNull(newRaw) {
		return nil, &ValidationError{Code: CodeValidationFailed}
	}

	// 3. Normalize both codes (v11 normalizePlayCode(..., true)).
	old, err := requiredCode(oldRaw)
	if err != nil {
		return nil, &ValidationError{Code: CodeValidationFailed}
	}
	new, err := requiredCode(newRaw)
	if err != nil {
		return nil, &ValidationError{Code: CodeValidationFailed}
	}

	// 4. old == new (post normalization) is a no-op and rejected.
	if old == new {
		return nil, &ValidationError{Code: CodeValidationFailed}
	}

	// 5. scope: absent or null defaults to both; otherwise it must be a string
	//    in the set (v11 `$data['scope'] ?? 'both'` then is_string + in_array).
	scope := ScopeBoth
	if raw, ok := req["scope"]; ok && !isJSONNull(raw) {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil || (s != ScopePlay && s != ScopeDown && s != ScopeBoth) {
			return nil, &ValidationError{Code: CodeValidationFailed}
		}
		scope = s
	}

	return &Parsed{Old: old, New: new, Scope: scope}, nil
}

// requiredCode decodes a required string code and normalizes it (v11
// normalizePlayCode with required=true). A non-string value (number, bool,
// object, array) is rejected exactly as PHP is_string rejects it.
func requiredCode(raw json.RawMessage) (string, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", errors.New("code must be a string")
	}
	return normalizePlayCode(s, true)
}

// normalizePlayCode mirrors v11 normalizePlayCode: trim, reject empty when
// required, append "_" to pure-digit codes, then require
// ^[A-Za-z0-9_-]{1,30}$. It does not check that the code exists in the
// player/play_server dictionaries (v11 intentionally allows unknown codes).
func normalizePlayCode(s string, required bool) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		if required {
			return "", errors.New("code required")
		}
		return "", nil
	}
	if isDigits(s) {
		s += "_"
	}
	if !playCodeRe.MatchString(s) {
		return "", errors.New("code format invalid")
	}
	return s, nil
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

func isDigits(s string) bool {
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

func fieldName(k string) string {
	if fieldNameRe.MatchString(k) {
		return k
	}
	return ""
}

// PostCommit is the non-transactional side-effect sink invoked exactly once per
// successful Replace that changed at least one row. Nil funcs are no-ops. The
// real cache implementation belongs to 05 and is injected by the integrator.
type PostCommit struct {
	// BumpDomain invalidates the vod public-cache domain (v11
	// cacheKey->bumpDomain('vod')).
	BumpDomain func(ctx context.Context, domain string)
}

// Service implements the D02 replace-flag entry. It is the single owner of the
// two source-table updates; validation is the pure Validate function.
type Service struct {
	db   *gorm.DB
	post PostCommit
}

// New builds a Service on db with the given post-commit sink.
func New(db *gorm.DB, post PostCommit) *Service {
	return &Service{db: db, post: post}
}

// Replace applies the validated replace-flag request (v11 replaceFlag body):
// it updates the play source table unless scope is down, the down source table
// unless scope is play, and bumps the vod cache domain exactly once when at
// least one row changed.
func (s *Service) Replace(ctx context.Context, p Parsed) (Result, error) {
	var res Result
	var err error

	if p.Scope != ScopeDown {
		res.Play, err = s.replaceFlagInTable(ctx, &entity.VodPlaySource{}, p.Old, p.New)
		if err != nil {
			return res, err
		}
	}
	if p.Scope != ScopePlay {
		res.Down, err = s.replaceFlagInTable(ctx, &entity.VodDownSource{}, p.Old, p.New)
		if err != nil {
			return res, err
		}
	}

	if (res.Play > 0 || res.Down > 0) && s.post.BumpDomain != nil {
		s.post.BumpDomain(ctx, "vod")
	}
	return res, nil
}

// replaceFlagInTable mirrors v11 replaceFlagInTable for one source table: an
// exact match (WHERE flag = old, never substring), id-ascending in chunks of
// chunkSize, each chunk updated under deadlock retry while re-checking
// flag = old. The loop terminates because every updated row no longer matches
// flag = old; a zero-count chunk is a defensive exit (v11 break).
func (s *Service) replaceFlagInTable(ctx context.Context, model any, old, new string) (int, error) {
	total := 0
	for {
		var ids []uint64
		if err := s.db.WithContext(ctx).Model(model).
			Where("flag = ?", old).
			Order("id ASC").
			Limit(chunkSize).
			Pluck("id", &ids).Error; err != nil {
			return total, err
		}
		if len(ids) == 0 {
			break
		}

		var count int64
		err := s.withDeadlockRetry(func() error {
			res := s.db.WithContext(ctx).Model(model).
				Where("id IN ?", ids).
				Where("flag = ?", old).
				Update("flag", new)
			if res.Error != nil {
				return res.Error
			}
			count = res.RowsAffected
			return nil
		})
		if err != nil {
			return total, err
		}
		total += int(count)
		if count == 0 {
			// Defensive exit: every row just selected disappeared or changed
			// concurrently; stop rather than loop forever (v11 break).
			break
		}
	}
	return total, nil
}

// withDeadlockRetry retries work up to deadlockRetryLimit times on an InnoDB
// deadlock (1213) or serialization failure (SQLSTATE 40001), with a small
// attempt-scaled backoff. Other errors (including unique violations) propagate
// immediately. Mirrors v11 util/DeadlockRetry.
func (s *Service) withDeadlockRetry(work func() error) error {
	for attempt := 1; ; attempt++ {
		err := work()
		if err == nil || !isDeadlock(err) || attempt >= deadlockRetryLimit {
			return err
		}
		time.Sleep(time.Duration(attempt) * 10 * time.Millisecond)
	}
}

// isDeadlock reports whether err is a MySQL 1213 deadlock or 40001
// serialization failure.
func isDeadlock(err error) bool {
	var me *mysql.MySQLError
	if errors.As(err, &me) {
		return me.Number == 1213
	}
	s := err.Error()
	return strings.Contains(s, "1213") || strings.Contains(s, "40001")
}
