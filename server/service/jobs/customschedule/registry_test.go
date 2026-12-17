package customschedule

import (
	"sort"
	"testing"
)

// v11 tests/Unit/Schedule/CustomScheduleActionRegistryTest.php: the explicit
// static list must contain exactly the 15 registered action types (11 v10
// 后台下拉框 configurable types + 3 issue-#48 incrementals + issue-#1456
// content_check), and IsKnown/Get behave per contract.
var expectedActionKeys = []string{
	"collect_run",
	"page_cache_prewarm",
	"cj_run",
	"cache_purge",
	"seo_push_batch",
	"ext_sync_run",
	"vod_publish_due",
	"analytics_rollup",
	"notify_vip_expiring",
	"push_broadcast_dispatch",
	"user_access_purge",
	"user_profile_calc",
	"content_quality_rebuild",
	"ai_annotate",
	"content_check",
}

func TestDefaultActionRegistryKeys(t *testing.T) {
	got := DefaultActionRegistry().Keys()
	if len(got) != len(expectedActionKeys) {
		t.Fatalf("len(Keys()) = %d, want %d (%v)", len(got), len(expectedActionKeys), got)
	}
	sort.Strings(got)
	want := append([]string(nil), expectedActionKeys...)
	sort.Strings(want)
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Keys()[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestActionRegistryIsKnown(t *testing.T) {
	r := DefaultActionRegistry()
	if !r.IsKnown("collect_run") {
		t.Fatal("IsKnown(collect_run) = false, want true")
	}
	if r.IsKnown("not_a_real_action") {
		t.Fatal("IsKnown(not_a_real_action) = true, want false")
	}
}

func TestActionRegistryGet(t *testing.T) {
	r := DefaultActionRegistry()
	entry, ok := r.Get("collect_run")
	if !ok {
		t.Fatal("Get(collect_run) not found")
	}
	if entry.ActionType != "collect_run" || entry.Description == "" {
		t.Fatalf("Get(collect_run) = %+v, want action_type and non-empty description", entry)
	}
	if _, ok := r.Get("not_a_real_action"); ok {
		t.Fatal("Get(not_a_real_action) found, want missing")
	}
}

func TestActionRegistryAllHaveDescription(t *testing.T) {
	for _, e := range DefaultActionRegistry().All() {
		if e.ActionType == "" || e.Description == "" {
			t.Fatalf("entry with empty action_type/description: %+v", e)
		}
	}
}

func TestNewActionRegistryCopiesInput(t *testing.T) {
	entries := []ActionEntry{{ActionType: "a", Description: "A"}}
	r := NewActionRegistry(entries)
	entries[0].ActionType = "mutated"
	if got := r.All()[0].ActionType; got != "a" {
		t.Fatalf("registry shares input slice: got %q, want %q", got, "a")
	}
}
