// Package schedule implements the D16 scheduled-task infrastructure slice: the
// explicit ScheduleRegistry (an immutable, hand-maintained list — never scanned
// from class directories or built from config strings), the manual-trigger
// ScheduleService (transaction + SELECT ... FOR UPDATE on the schedule_lock
// row), and the single-process ScheduleTickRunner scheduler loop.
//
// It mirrors v11 app/common/service/schedule/ScheduleRegistry.php,
// ScheduleService.php and app/common/command/ScheduleTick.php. The package is
// self-contained: the trigger/tick rules are expressed over a Store interface
// so a GORM adapter (gorm_store.go) plugs the real `schedule_lock` /
// `schedule_run` tables without touching the package logic. Tests run against
// synthetic values only — an in-memory store and a temp-file SQLite schema; no
// external database, network or real data is involved.
package schedule

// Frequency types known to the tick runner (v11
// ScheduleTick::KNOWN_FREQUENCY_TYPES). A registry entry whose type is none of
// these is dirty data: the tick runner reports it as a failure (never silently
// skips it) and returns a non-zero overall exit code.
const (
	TypeEveryCycle = "every_cycle"
	TypeDailyAt    = "daily_at"
	TypeHourlyAt   = "hourly_at"
)

// Frequency is the cadence of one registry entry.
//
//   - every_cycle: run every tick; IntervalSeconds is informational (the ~60s
//     loop rhythm), not a precise schedule.
//   - daily_at: run when the current HH:MM equals Time.
//   - hourly_at: run when the current minute-of-hour equals Minute.
type Frequency struct {
	Type            string `json:"type"`
	IntervalSeconds int    `json:"interval_seconds,omitempty"`
	Time            string `json:"time,omitempty"`
	Minute          int    `json:"minute,omitempty"`
}

// Entry is one explicitly-registered scheduled task. Toggleable is true only
// when the entry explicitly opted into per-task enable/disable (issue #395);
// non-toggleable core tasks never consult the schedule_lock.enabled column.
type Entry struct {
	Key         string
	Command     string
	Description string
	Frequency   Frequency
	Toggleable  bool
}

// Registry is the explicit scheduled-task registry. It is built once from a
// fixed slice; it never scans directories or builds class names from config.
type Registry struct {
	entries []Entry
	index   map[string]int
}

// NewRegistry builds a Registry from entries. The first occurrence of a key
// wins; later duplicates are ignored so All() keeps source order. The returned
// registry shares no mutable state with the caller (the slice is copied), so
// callers may pass their own synthetic entries in tests.
func NewRegistry(entries []Entry) *Registry {
	r := &Registry{
		entries: append([]Entry(nil), entries...),
		index:   make(map[string]int, len(entries)),
	}
	for i, e := range r.entries {
		if _, dup := r.index[e.Key]; !dup {
			r.index[e.Key] = i
		}
	}
	return r
}

// All returns every registered entry in registration order.
func (r *Registry) All() []Entry {
	out := make([]Entry, len(r.entries))
	copy(out, r.entries)
	return out
}

// Keys returns the registered keys in registration order.
func (r *Registry) Keys() []string {
	out := make([]string, len(r.entries))
	for i, e := range r.entries {
		out[i] = e.Key
	}
	return out
}

// Get returns the entry for key and whether it is registered.
func (r *Registry) Get(key string) (Entry, bool) {
	if i, ok := r.index[key]; ok {
		return r.entries[i], true
	}
	return Entry{}, false
}

// IsKnown reports whether key is registered.
func (r *Registry) IsKnown(key string) bool {
	_, ok := r.index[key]
	return ok
}

// IsToggleable reports whether key is registered and explicitly declared
// toggleable. Unregistered keys and non-toggleable entries return false.
func (r *Registry) IsToggleable(key string) bool {
	e, ok := r.Get(key)
	return ok && e.Toggleable
}

// DefaultRegistry returns the explicit production registry. The list mirrors
// the core of v11 ScheduleRegistry::ENTRIES — the every_cycle core tasks that
// ran in the 2026-09-17 scheduler loop, the daily/hourly maintenance tasks, and
// the two toggleable tasks (search_hot_refresh, update_check). Every entry here
// carries one of the three frequency types and both toggleable values, so the
// tick runner's rules are exercised against real registry data. The full v11
// 45-entry list is the integrator's concern and is deliberately not duplicated
// here.
func DefaultRegistry() *Registry {
	return NewRegistry(defaultEntries)
}

// defaultEntries is the explicit, hand-maintained schedule list. buffer_flush
// and update_check are the two keys the D16 acceptance assertions (G01/G03)
// exercise: buffer_flush is a non-toggleable core task; update_check is
// toggleable.
var defaultEntries = []Entry{
	{
		Key:         "buffer_flush",
		Command:     "buffer:flush-all",
		Description: "flush all async count buffers into business tables",
		Frequency:   Frequency{Type: TypeEveryCycle, IntervalSeconds: 60},
	},
	{
		Key:         "vod_publish_due",
		Command:     "vod:publish-due",
		Description: "publish videos whose scheduled publish time is due",
		Frequency:   Frequency{Type: TypeEveryCycle, IntervalSeconds: 60},
	},
	{
		Key:         "meili_check_tasks",
		Command:     "meili:check-tasks",
		Description: "check Meilisearch async index task status",
		Frequency:   Frequency{Type: TypeEveryCycle, IntervalSeconds: 60},
	},
	{
		Key:         "user_expire_vip",
		Command:     "user:expire-vip",
		Description: "clear expired member VIP group mappings",
		Frequency:   Frequency{Type: TypeEveryCycle, IntervalSeconds: 60},
	},
	{
		Key:         "collect_dispatch_due",
		Command:     "collect:dispatch-due",
		Description: "dispatch due external source sync tasks",
		Frequency:   Frequency{Type: TypeEveryCycle, IntervalSeconds: 60},
	},
	{
		Key:         "push_dispatch_due",
		Command:     "push:dispatch-due",
		Description: "dispatch due Web Push batches",
		Frequency:   Frequency{Type: TypeEveryCycle, IntervalSeconds: 60},
	},
	{
		Key:         "search_hot_refresh",
		Command:     "search:hot-refresh",
		Description: "refresh hot search words from buffered search keywords",
		Frequency:   Frequency{Type: TypeEveryCycle, IntervalSeconds: 60},
		Toggleable:  true,
	},
	{
		Key:         "update_check",
		Command:     "update:check",
		Description: "fetch and verify the official update manifest",
		Frequency:   Frequency{Type: TypeEveryCycle, IntervalSeconds: 900},
		Toggleable:  true,
	},
	{
		Key:         "user_profile_calc",
		Command:     "user:profile-calc",
		Description: "recalculate user profiles",
		Frequency:   Frequency{Type: TypeDailyAt, Time: "04:00"},
	},
	{
		Key:         "cj_history_prune",
		Command:     "cj:history-prune",
		Description: "prune expired custom-collect dedup history",
		Frequency:   Frequency{Type: TypeDailyAt, Time: "04:10"},
	},
	{
		Key:         "notify_prune",
		Command:     "notify:prune",
		Description: "prune expired site notifications",
		Frequency:   Frequency{Type: TypeDailyAt, Time: "04:20"},
	},
	{
		Key:         "chatroom_clean",
		Command:     "chatroom:clean",
		Description: "clean expired chatroom history messages",
		Frequency:   Frequency{Type: TypeHourlyAt, Minute: 20},
	},
	{
		Key:         "dashboard_refresh",
		Command:     "dashboard:refresh",
		Description: "recalculate dashboard aggregates into cache",
		Frequency:   Frequency{Type: TypeHourlyAt, Minute: 15},
	},
	{
		Key:         "metric_rollup",
		Command:     "metric:rollup",
		Description: "roll up minute metric samples into hourly buckets",
		Frequency:   Frequency{Type: TypeHourlyAt, Minute: 10},
	},
	{
		Key:         "metric_prune",
		Command:     "metric:prune",
		Description: "prune expired metric samples",
		Frequency:   Frequency{Type: TypeDailyAt, Time: "05:50"},
	},
	{
		Key:         "stat_rollup_hour",
		Command:     "stat:rollup-hour",
		Description: "roll up raw stat rows into hourly aggregates",
		Frequency:   Frequency{Type: TypeHourlyAt, Minute: 5},
	},
	{
		Key:         "stat_rollup_day",
		Command:     "stat:rollup-day",
		Description: "roll up hourly stats into daily aggregates",
		Frequency:   Frequency{Type: TypeDailyAt, Time: "00:05"},
	},
	{
		Key:         "stat_retention",
		Command:     "stat:retention",
		Description: "apply stat retention windows",
		Frequency:   Frequency{Type: TypeDailyAt, Time: "00:20"},
	},
	{
		Key:         "stat_prune",
		Command:     "stat:prune",
		Description: "prune expired raw stat rows",
		Frequency:   Frequency{Type: TypeDailyAt, Time: "05:30"},
	},
	{
		Key:         "security_prune",
		Command:     "security:prune",
		Description: "prune expired security events and anomaly rows",
		Frequency:   Frequency{Type: TypeDailyAt, Time: "06:10"},
	},
	{
		Key:         "sitemap_build",
		Command:     "sitemap:build",
		Description: "rebuild the SEO sitemap",
		Frequency:   Frequency{Type: TypeDailyAt, Time: "04:50"},
	},
	{
		Key:         "theme_display_sync_annex",
		Command:     "theme-display:sync-annex",
		Description: "sync theme display annexes",
		Frequency:   Frequency{Type: TypeDailyAt, Time: "04:35"},
	},
	{
		Key:         "template_prune_versions",
		Command:     "template:prune-versions",
		Description: "prune old template versions",
		Frequency:   Frequency{Type: TypeDailyAt, Time: "06:40"},
	},
	{
		Key:         "custom_schedule_dispatch",
		Command:     "custom-schedule:dispatch-due",
		Description: "dispatch due custom schedule tasks",
		Frequency:   Frequency{Type: TypeEveryCycle, IntervalSeconds: 60},
	},
}
