package auditrule

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/publish"
	"gorm.io/gorm"
)

// Machine codes produced by this package. The HTTP adapter maps them 1:1 to
// 422/404 responses; both codes match the v11 ErrorCode strings.
const (
	CodeValidationFailed = "validation_failed"
	CodeNotFound         = "not_found"
)

// codeError is a structured machine-code failure (HTTP mapping left to the
// adapter), mirroring the codeError shape of the sibling entity package.
type codeError struct{ Code string }

func (e *codeError) Error() string { return e.Code }

// Code returns the machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	var ce *codeError
	if errors.As(err, &ce) {
		return ce.Code
	}
	return ""
}

// Column-width and enum bounds mirroring v11 VodAuditRuleService::buildAttributes
// and the vod_audit_rule DDL.
const (
	nameMaxRunes    = 100
	patternMaxRunes = 500
	remarkMaxRunes  = 255
	sortMin         = -2147483648
	sortMax         = 2147483647
)

// validType reports whether t is one of the three v11 rule types.
func validType(t string) bool {
	switch t {
	case string(publish.RuleTitleKeyword), string(publish.RulePicEmpty), string(publish.RulePicInvalid):
		return true
	}
	return false
}

// validAction reports whether a is a v11 rule action (0待审 1通过 2驳回).
func validAction(a int) bool {
	return a == int(publish.ActionPending) || a == int(publish.ActionApprove) || a == int(publish.ActionReject)
}

// validStatus reports whether s is a v11 rule enable flag (0停用 1启用).
func validStatus(s int) bool { return s == 0 || s == 1 }

// runeLen returns the number of runes in s (PHP mb_strlen semantics).
func runeLen(s string) int { return len([]rune(s)) }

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

// Input carries the fields a create/update may submit. A nil pointer means
// "not submitted" (default for create, keep existing value for update),
// mirroring v11 array_key_exists presence checks. The HTTP adapter maps the
// wire values here and owns the unknown-key / null-value 422 checks that v11
// buildAttributes performs over the raw request array.
type Input struct {
	Name    *string
	Type    *string
	Pattern *string
	Action  *int
	Remark  *string
	Status  *int
	Sort    *int
}

// ListFilter is the optional rule-list filter (v11 VodAuditRule::index):
// status 0/1, type one of the three rule types, and a literal fuzzy wd over
// name/pattern/remark.
type ListFilter struct {
	Status *int
	Type   *string
	WD     *string
}

// RulePage is the rule-list result, mirroring the v11 {items, total} shape.
type RulePage struct {
	Items []Rule
	Total int64
}

// EnabledRule is one enabled rule (status=1), ordered (sort ASC, id ASC),
// carrying the id/name the hit record needs in addition to the match fields
// publish.ApplyAudit consumes (v11 enabledRules returns id/name/type/pattern/
// action/remark).
type EnabledRule struct {
	ID      int
	Name    string
	Type    publish.RuleType
	Pattern string
	Action  publish.RuleAction
	Remark  string
}

// Publish returns the publish.Rule view consumed by publish.ApplyAudit.
func (r EnabledRule) Publish() publish.Rule {
	return publish.Rule{ID: r.ID, Type: r.Type, Pattern: r.Pattern, Action: r.Action, Remark: r.Remark}
}

// ToPublish converts a slice of enabled rules to []publish.Rule in order.
func ToPublish(rules []EnabledRule) []publish.Rule {
	out := make([]publish.Rule, len(rules))
	for i, r := range rules {
		out[i] = r.Publish()
	}
	return out
}

// attributes is the resolved, validated column set of one rule write.
type attributes struct {
	name    string
	typ     string
	pattern string
	action  uint8
	remark  string
	status  uint8
	sort    int32
}

// Option customizes a Service.
type Option func(*Service)

// WithOnChange installs the cache-domain invalidation hook that v11 performs
// after each write (cacheKey->bumpDomain('vod_audit_rule')). The 300s enabled-
// rules cache is an integrator concern; this option is the seam through which
// it gets notified of a change.
func WithOnChange(fn func(ctx context.Context)) Option {
	return func(s *Service) { s.onChange = fn }
}

// Service is the D02 vod_audit_rule CRUD + enabled-rule assembly slice. It
// owns its persistence boundary through *gorm.DB (the production adapter is the
// GORM migration for vod_audit_rule). The cache-domain bump that v11 performs
// after each write is injected via WithOnChange and left to the integrator.
type Service struct {
	db       *gorm.DB
	now      func() time.Time
	onChange func(ctx context.Context)
}

// New builds a Service on db.
func New(db *gorm.DB, opts ...Option) *Service {
	s := &Service{db: db, now: time.Now}
	for _, o := range opts {
		o(s)
	}
	return s
}

// List returns a page of rules (v11 sort ASC, id DESC), optionally filtered.
func (s *Service) List(ctx context.Context, page, perPage int, f ListFilter) (RulePage, error) {
	// Rebuild the filtered query per operation (the Count select must not leak
	// into the Find), matching the sites/gormStore list idiom.
	q := func() *gorm.DB {
		d := s.db.WithContext(ctx).Model(&Rule{})
		if f.Status != nil {
			d = d.Where("status = ?", *f.Status)
		}
		if f.Type != nil {
			d = d.Where("type = ?", *f.Type)
		}
		if f.WD != nil && strings.TrimSpace(*f.WD) != "" {
			like := "%" + escapeLike(strings.TrimSpace(*f.WD)) + "%"
			d = d.Where("(name LIKE ? ESCAPE '!' OR pattern LIKE ? ESCAPE '!' OR remark LIKE ? ESCAPE '!')", like, like, like)
		}
		return d
	}

	var total int64
	if err := q().Count(&total).Error; err != nil {
		return RulePage{}, err
	}
	var items []Rule
	if err := q().Order("sort ASC, id DESC").
		Offset((page - 1) * perPage).Limit(perPage).
		Find(&items).Error; err != nil {
		return RulePage{}, err
	}
	return RulePage{Items: items, Total: total}, nil
}

// Create inserts a new rule from in. Unsubmitted keys fall to the v11 defaults
// (type=title_keyword, action=2, status=1, sort=0, name required).
func (s *Service) Create(ctx context.Context, in Input) (*Rule, error) {
	attrs, err := s.buildAttributes(in, nil)
	if err != nil {
		return nil, err
	}
	now := s.now()
	row := Rule{
		Name:      attrs.name,
		Type:      attrs.typ,
		Pattern:   attrs.pattern,
		Action:    attrs.action,
		Remark:    attrs.remark,
		Status:    attrs.status,
		Sort:      attrs.sort,
		CreatedAt: &now,
		UpdatedAt: &now,
	}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return nil, err
	}
	s.afterChange(ctx)
	return &row, nil
}

// Update rewrites the rule with the given id. Unsubmitted keys keep their
// stored values (v11 buildAttributes merge semantics); a missing id is a 404.
func (s *Service) Update(ctx context.Context, id uint32, in Input) (*Rule, error) {
	var existing Rule
	if err := s.db.WithContext(ctx).First(&existing, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, &codeError{Code: CodeNotFound}
		}
		return nil, err
	}
	attrs, err := s.buildAttributes(in, &existing)
	if err != nil {
		return nil, err
	}
	now := s.now()
	if err := s.db.WithContext(ctx).Model(&Rule{}).Where("id = ?", id).Updates(map[string]interface{}{
		"name":       attrs.name,
		"type":       attrs.typ,
		"pattern":    attrs.pattern,
		"action":     attrs.action,
		"remark":     attrs.remark,
		"status":     attrs.status,
		"sort":       attrs.sort,
		"updated_at": now,
	}).Error; err != nil {
		return nil, err
	}
	s.afterChange(ctx)

	var row Rule
	if err := s.db.WithContext(ctx).First(&row, id).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

// Delete removes the rule with the given id; a missing id is a 404 (v11
// findOrFail before delete).
func (s *Service) Delete(ctx context.Context, id uint32) error {
	if err := s.db.WithContext(ctx).First(&Rule{}, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return &codeError{Code: CodeNotFound}
		}
		return err
	}
	if err := s.db.WithContext(ctx).Delete(&Rule{}, id).Error; err != nil {
		return err
	}
	s.afterChange(ctx)
	return nil
}

// EnabledRules returns the enabled rules (status=1) ordered sort ASC, id ASC,
// ready to feed publish.ApplyAudit via ToPublish. It reads the table directly;
// the v11 300s cache and cache-domain bump are an integrator concern
// (WithOnChange gives the invalidation seam).
func (s *Service) EnabledRules(ctx context.Context) ([]EnabledRule, error) {
	var rows []Rule
	if err := s.db.WithContext(ctx).
		Where("status = ?", 1).
		Order("sort ASC, id ASC").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	rules := make([]EnabledRule, 0, len(rows))
	for _, r := range rows {
		rules = append(rules, EnabledRule{
			ID:      int(r.ID),
			Name:    r.Name,
			Type:    publish.RuleType(r.Type),
			Pattern: r.Pattern,
			Action:  publish.RuleAction(r.Action),
			Remark:  r.Remark,
		})
	}
	return rules, nil
}

// buildAttributes resolves and validates the rule columns (v11
// VodAuditRuleService::buildAttributes). existing is nil for create (defaults
// apply) and non-nil for update (unsubmitted keys keep stored values). Every
// rejection is a validation_failed 422; the call returns the resolved columns.
func (s *Service) buildAttributes(in Input, existing *Rule) (attributes, error) {
	a := attributes{
		typ:    string(publish.RuleTitleKeyword),
		action: uint8(publish.ActionReject),
		status: 1,
	}
	if existing != nil {
		a.name = existing.Name
		a.typ = existing.Type
		a.pattern = existing.Pattern
		a.action = existing.Action
		a.remark = existing.Remark
		a.status = existing.Status
		a.sort = existing.Sort
	}
	if in.Name != nil {
		a.name = *in.Name
	}
	if in.Type != nil {
		a.typ = *in.Type
	}
	if in.Pattern != nil {
		a.pattern = *in.Pattern
	}
	if in.Remark != nil {
		a.remark = *in.Remark
	}

	// action/status/sort are validated on the raw submitted int BEFORE any
	// narrowing cast (v11 assertEnumInt/assertSort run on the submitted value,
	// not on a pre-truncated one). Casting a too-large int to uint8/int32 first
	// would let 258 → 2, 256 → 0, 2147483648 → -2147483648 slip through the
	// enum/range checks; this is the P1 that the first review caught.
	action := int(a.action)
	status := int(a.status)
	sortVal := int64(a.sort)
	if in.Action != nil {
		action = *in.Action
		if !validAction(action) {
			return attributes{}, &codeError{Code: CodeValidationFailed}
		}
		a.action = uint8(action)
	}
	if in.Status != nil {
		status = *in.Status
		if !validStatus(status) {
			return attributes{}, &codeError{Code: CodeValidationFailed}
		}
		a.status = uint8(status)
	}
	if in.Sort != nil {
		sortVal = int64(*in.Sort)
		if sortVal < sortMin || sortVal > sortMax {
			return attributes{}, &codeError{Code: CodeValidationFailed}
		}
		a.sort = int32(sortVal)
	}

	// name: trim → required non-empty → ≤100 runes → FormatCharGuard.
	a.name = strings.TrimSpace(a.name)
	if a.name == "" {
		return attributes{}, &codeError{Code: CodeValidationFailed}
	}
	if runeLen(a.name) > nameMaxRunes || hasDisallowedChar(a.name) {
		return attributes{}, &codeError{Code: CodeValidationFailed}
	}

	// type: one of the three rule types.
	if !validType(a.typ) {
		return attributes{}, &codeError{Code: CodeValidationFailed}
	}

	// pattern: ≤500 runes; title_keyword requires a non-empty trimmed pattern.
	if runeLen(a.pattern) > patternMaxRunes {
		return attributes{}, &codeError{Code: CodeValidationFailed}
	}
	if a.typ == string(publish.RuleTitleKeyword) && strings.TrimSpace(a.pattern) == "" {
		return attributes{}, &codeError{Code: CodeValidationFailed}
	}

	// remark: trim → ≤255 runes → FormatCharGuard.
	a.remark = strings.TrimSpace(a.remark)
	if runeLen(a.remark) > remarkMaxRunes || hasDisallowedChar(a.remark) {
		return attributes{}, &codeError{Code: CodeValidationFailed}
	}

	return a, nil
}

func (s *Service) afterChange(ctx context.Context) {
	if s.onChange != nil {
		s.onChange(ctx)
	}
}

// escapeLike literalizes the LIKE wildcards `%` and `_` (and the escape
// character itself) so a search term matches them literally, mirroring v11
// VodAuditRuleService::list's strtr escaping. The escape character is `!`
// rather than backslash: MySQL 8.4 treats `\` as an escape inside string
// literals (so `ESCAPE '\'` is a 1064 syntax error), while SQLite's LIKE has
// no default escape character — `!` is unambiguous in both dialects, so one
// query string is portable and still yields the exact v11 literal-match
// semantics (a literal `\` needs no escaping once the escape char is `!`).
func escapeLike(s string) string {
	r := strings.NewReplacer(`!`, `!!`, `%`, `!%`, `_`, `!_`)
	return r.Replace(s)
}
