// Package legacypage implements the LEGACY01 v10 legacy social entry gate: the
// comment/gbook enable switch for the index.php/comment|gbook/<action> compat
// routes. The write actions (report/digg/save) are D11 LegacyIndexSocialService;
// the ajax/report templates are theme-rendered. This slice only provides the
// enable gate + close text so the legacy route can fail closed without
// restoring the v10 protocol.
package legacypage

// IsEnabled mirrors the legacy gate: the v10 controller echo'd "<name> is close"
// and exited when config.<name>.status was false.
type StatusProvider func(name string) bool

// CloseText returns the v10 close body for a controller name ("comment"/"gbook").
func CloseText(name string) string {
	return name + " is close"
}

// DispatchKind is the action classification the legacy route uses to pick the
// renderer or the write service.
type DispatchKind int

const (
	// KindClose means the controller is disabled (200 plain-text "close").
	KindClose DispatchKind = iota
	// KindAjax means the ajax fragment template (comment/ajax / gbook/ajax).
	KindAjax
	// KindReport means the report template (gbook/report).
	KindReport
	// KindWrite means a write action (report/digg/savedata/commentSave) handled
	// by D11 LegacyIndexSocialService (v10 {code,msg} JSON).
	KindWrite
)

// Classify classifies a (controller, action) pair under the v10 legacy rule.
// status is the provider for config.<name>.status.
func Classify(controller, action string, status StatusProvider) DispatchKind {
	if status != nil && !status(controller) {
		return KindClose
	}
	switch {
	case action == "ajax":
		return KindAjax
	case controller == "gbook" && action == "report":
		return KindReport
	default:
		return KindWrite
	}
}
