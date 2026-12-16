// Package customschedule implements the D16 站长自定义定时任务 slice: the
// explicit CustomScheduleActionRegistry (an immutable, hand-maintained list —
// never scanned from class directories or built from config strings), the
// CustomScheduleTaskService (CRUD + batch status + single run), and the pure
// NextRunAt calculator (interval_sec / weeks / hours).
//
// It mirrors v11 app/common/service/schedule/CustomScheduleActionRegistry.php,
// CustomScheduleTaskService.php and CustomScheduleNextRunCalculator.php. The
// package is self-contained: validation and the run/claim rules are expressed
// over a Store interface so a GORM adapter (gorm_store.go) plugs the real
// `custom_schedule_task` table without touching the package logic. Tests run
// against synthetic values only — an in-memory store and a temp-file SQLite
// schema; no external database, network or real data is involved.
package customschedule

// ActionEntry is one explicitly-registered custom-schedule action type. It is
// the read-only directory the admin form renders as the "选动作类型" dropdown.
type ActionEntry struct {
	ActionType  string
	Description string
}

// ActionRegistry is the explicit action-type registry. It is built once from a
// fixed slice; it never scans directories or builds class names from config.
type ActionRegistry struct {
	entries []ActionEntry
	index   map[string]int
}

// NewActionRegistry builds an ActionRegistry from entries. The first occurrence
// of an action_type wins; later duplicates are ignored so All() keeps source
// order. The returned registry shares no mutable state with the caller.
func NewActionRegistry(entries []ActionEntry) *ActionRegistry {
	r := &ActionRegistry{
		entries: append([]ActionEntry(nil), entries...),
		index:   make(map[string]int, len(entries)),
	}
	for i, e := range r.entries {
		if _, dup := r.index[e.ActionType]; !dup {
			r.index[e.ActionType] = i
		}
	}
	return r
}

// All returns every registered entry in registration order.
func (r *ActionRegistry) All() []ActionEntry {
	out := make([]ActionEntry, len(r.entries))
	copy(out, r.entries)
	return out
}

// Keys returns the registered action types in registration order.
func (r *ActionRegistry) Keys() []string {
	out := make([]string, len(r.entries))
	for i, e := range r.entries {
		out[i] = e.ActionType
	}
	return out
}

// Get returns the entry for actionType and whether it is registered.
func (r *ActionRegistry) Get(actionType string) (ActionEntry, bool) {
	if i, ok := r.index[actionType]; ok {
		return r.entries[i], true
	}
	return ActionEntry{}, false
}

// IsKnown reports whether actionType is registered.
func (r *ActionRegistry) IsKnown(actionType string) bool {
	_, ok := r.index[actionType]
	return ok
}

// DefaultActionRegistry returns the explicit production registry. It mirrors
// v11 CustomScheduleActionRegistry::ENTRIES — the 11 v10 后台下拉框 configurable
// action types plus the three issue-#48 incrementally-registered types
// (user_profile_calc / content_quality_rebuild / ai_annotate) plus issue-#1456's
// content_check. The per-action handler/param normalization lives in each
// action's own domain (collect/seo/notify/…), so this slice registers the
// directory (action_type + description) only; the handler wiring is the
// integrator's concern and is deliberately not duplicated here.
func DefaultActionRegistry() *ActionRegistry {
	return NewActionRegistry(defaultActionEntries)
}

var defaultActionEntries = []ActionEntry{
	{ActionType: "collect_run", Description: "trigger one collect run for a source (equivalent to the admin collect button)"},
	{ActionType: "page_cache_prewarm", Description: "prewarm page cache (v10 make), reuses the static-warm task service"},
	{ActionType: "cj_run", Description: "batch-trigger the fetch-link/fetch-content stages of custom-rule collect nodes"},
	{ActionType: "cache_purge", Description: "clear cache (mode=full/all/tags)"},
	{ActionType: "seo_push_batch", Description: "batch-register SEO push tasks per module"},
	{ActionType: "ext_sync_run", Description: "dispatch one external source sync task immediately"},
	{ActionType: "vod_publish_due", Description: "publish due scheduled/draft videos"},
	{ActionType: "analytics_rollup", Description: "roll up metrics for a given hour/day granularity"},
	{ActionType: "notify_vip_expiring", Description: "notify paid members whose VIP is about to expire"},
	{ActionType: "push_broadcast_dispatch", Description: "dispatch pending Web Push batches"},
	{ActionType: "user_access_purge", Description: "purge/anonymize user access log rows past the retention window"},
	{ActionType: "user_profile_calc", Description: "recalculate member profiles (v10 user_profile)"},
	{ActionType: "content_quality_rebuild", Description: "rebuild content quality scores (v10 content_quality)"},
	{ActionType: "ai_annotate", Description: "batch-enqueue AI suggestions for content lacking them (v10 annotate)"},
	{ActionType: "content_check", Description: "daily content resource probing (v10 built-in content_check)"},
}
