package publish

import "strings"

// RuleType discriminates the enabled auto-audit rules (vod_audit_rule.type).
type RuleType string

// The three rule types evaluated by the audit pass.
const (
	RuleTitleKeyword RuleType = "title_keyword"
	RulePicEmpty     RuleType = "pic_empty"
	RulePicInvalid   RuleType = "pic_invalid"
)

// RuleAction is what a matched rule does to the vod (vod_audit_rule.action).
type RuleAction int

// Rule actions: keep pending (0), approve (1), reject (2).
const (
	ActionPending RuleAction = 0 // 待审
	ActionApprove RuleAction = 1 // 通过
	ActionReject  RuleAction = 2 // 驳回
)

// Rule is an enabled auto-audit rule. The caller must supply rules already
// sorted (v11: sort ASC, id ASC); the audit pass uses the first match.
type Rule struct {
	ID      int
	Type    RuleType
	Pattern string
	Action  RuleAction
	Remark  string
}

// remarkMaxLength matches vod.audit_remark column width: the default reject
// text is truncated to this many runes.
const remarkMaxLength = 255

// DefaultRejectRemark is the fallback text used when a rejecting rule has no
// remark of its own. v11 derives it from lang("vod.auto_reject"); the service
// layer injects the localized string here before calling ApplyAudit. The pure
// package only enforces the truncation.
var DefaultRejectRemark = "vod.auto_reject"

// Result is the final status/remark decided by the audit pass.
type Result struct {
	Status Status
	Remark string
	// RuleID is the matched rule's ID, or 0 when no rule matched.
	RuleID int
}

// ApplyAudit mirrors v11 applyOnSave: it decides the final status and
// audit_remark from the normalized status plus the enabled rules. Call it
// after Normalize/NormalizeTouched. remark is the trimmed, column-width
// audit_remark resolved by the caller (new rows default to "").
func ApplyAudit(status Status, remark string, isNew bool, rules []Rule, name, sub, pic, picThumb string) Result {
	// Approved/draft/scheduled statuses and an existing rejected row are
	// final; the rule pass is skipped (v11 applyAudit early returns).
	if status == StatusApproved || status == StatusDraft || status == StatusScheduled {
		return finalize(status, remark, 0)
	}
	if !isNew && status == StatusRejected {
		return finalize(status, remark, 0)
	}

	for _, rule := range rules {
		if !rule.Evaluate(name, sub, pic, picThumb) {
			continue
		}
		switch rule.Action {
		case ActionReject:
			return finalize(StatusRejected, defaultRejectRemark(rule.Remark), rule.ID)
		case ActionApprove:
			return finalize(StatusApproved, remark, rule.ID)
		default:
			r := rule.Remark
			if r == "" {
				r = remark
			}
			return finalize(StatusPending, r, rule.ID)
		}
	}

	// No rule matched: the normalized status is kept unchanged.
	return finalize(status, remark, 0)
}

// finalize applies v11 "已审清空 remark": an approved status always carries an
// empty audit_remark; published_at clearing is the caller's (normalize) job.
func finalize(status Status, remark string, ruleID int) Result {
	if status == StatusApproved {
		remark = ""
	}
	return Result{Status: status, Remark: remark, RuleID: ruleID}
}

// defaultRejectRemark picks the rule's own remark or the localized default and
// truncates to remarkMaxLength runes (v11 mb_substr semantics).
func defaultRejectRemark(ruleRemark string) string {
	r := ruleRemark
	if r == "" {
		r = DefaultRejectRemark
	}
	runes := []rune(r)
	if len(runes) > remarkMaxLength {
		runes = runes[:remarkMaxLength]
	}
	return string(runes)
}

// Evaluate reports whether the rule matches the given vod fields.
func (r Rule) Evaluate(name, sub, pic, picThumb string) bool {
	switch r.Type {
	case RuleTitleKeyword:
		return matchTitleKeyword(r.Pattern, name, sub)
	case RulePicEmpty:
		return strings.TrimSpace(pic) == "" && strings.TrimSpace(picThumb) == ""
	case RulePicInvalid:
		return isPicInvalid(pic)
	default:
		return false
	}
}

// matchTitleKeyword implements v11 title_keyword: any non-empty keyword split
// from the pattern (on [\r\n|,，;；]+) that is a substring of the lowercased
// "name sub" haystack matches.
func matchTitleKeyword(pattern, name, sub string) bool {
	haystack := strings.ToLower(strings.TrimSpace(name + " " + sub))
	for _, kw := range splitKeywords(pattern) {
		kw = strings.TrimSpace(kw)
		if kw != "" && strings.Contains(haystack, strings.ToLower(kw)) {
			return true
		}
	}
	return false
}

// splitKeywords splits a title_keyword pattern on runs of the v11 delimiter
// set, dropping empty segments.
func splitKeywords(pattern string) []string {
	return strings.FieldsFunc(pattern, func(r rune) bool {
		switch r {
		case '\r', '\n', '|', ',', '，', ';', '；':
			return true
		}
		return false
	})
}

// isPicInvalid implements v11 pic_invalid: pic is non-empty and either carries
// the nopic/no_pic marker, or has neither a valid prefix (http(s)://, /,
// upload/) nor an image extension.
func isPicInvalid(pic string) bool {
	pic = strings.TrimSpace(pic)
	if pic == "" {
		return false
	}
	lower := strings.ToLower(pic)
	if strings.Contains(lower, "nopic") || strings.Contains(lower, "no_pic") {
		return true
	}
	hasValidPrefix := strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "/") ||
		strings.HasPrefix(lower, "upload/")
	hasImageSuffix := strings.HasSuffix(lower, ".jpg") ||
		strings.HasSuffix(lower, ".jpeg") ||
		strings.HasSuffix(lower, ".png") ||
		strings.HasSuffix(lower, ".gif") ||
		strings.HasSuffix(lower, ".webp") ||
		strings.HasSuffix(lower, ".bmp")
	return !hasValidPrefix && !hasImageSuffix
}
