package aicontent

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/suggestion"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/hooks"
)

func testCtx() context.Context { return context.Background() }

// updatePayload builds a vod.before_save update payload: a non-nil integer id
// plus the submitted top-level fields.
func updatePayload(id int64, data map[string]any) map[string]any {
	if data == nil {
		data = map[string]any{}
	}
	return map[string]any{"id": id, "data": data}
}

// createPayload builds a vod.before_save create payload: no id.
func createPayload(data map[string]any) map[string]any {
	if data == nil {
		data = map[string]any{}
	}
	return map[string]any{"data": data}
}

func TestPluginMetadata(t *testing.T) {
	p := NewPlugin(nil)
	if p.Slug() != "aicontent" {
		t.Fatalf("Slug() = %q, want aicontent", p.Slug())
	}
	if !reflect.DeepEqual(p.Hooks(), []string{hooks.HookVodBeforeSave}) {
		t.Fatalf("Hooks() = %v, want [%s]", p.Hooks(), hooks.HookVodBeforeSave)
	}
}

func TestHandleWrongHookIsNoop(t *testing.T) {
	enq := NewRecordingEnqueuer()
	repo := NewMemoryRepo()
	repo.SeedVod(1, Vod{})
	svc := New(func() Config { return Config{Enabled: true, Types: SupportedTypes()} }, repo, enq)
	p := NewPlugin(svc)

	out, drop, err := p.Handle(testCtx(), hooks.HookVodAfterSave, updatePayload(1, nil))
	if err != nil || drop {
		t.Fatalf("Handle(wrong hook) = drop %v err %v, want neither", drop, err)
	}
	if out != nil {
		t.Fatalf("out = %v, want nil", out)
	}
	if got := enq.Calls(); len(got) != 0 {
		t.Fatalf("enqueued %d times for a non-matching hook", len(got))
	}
}

// TestHandleUpdateDoubleEmptyDescriptionEnqueues is the core acceptance: an
// update whose blurb (summary/description) is empty in the current row and not
// given by the submit enqueues exactly one pending summary suggestion.
func TestHandleUpdateDoubleEmptyDescriptionEnqueues(t *testing.T) {
	enq := NewRecordingEnqueuer()
	repo := NewMemoryRepo()
	repo.SeedVod(1, Vod{Name: "已有标题", Blurb: "", Content: ""})
	svc := New(func() Config { return Config{Enabled: true, Types: SupportedTypes()} }, repo, enq)
	p := NewPlugin(svc)

	out, drop, err := p.Handle(testCtx(), hooks.HookVodBeforeSave, updatePayload(1, map[string]any{"name": "已有标题"}))
	if err != nil || drop || out != nil {
		t.Fatalf("Handle = out %v drop %v err %v, want nil false nil", out, drop, err)
	}

	calls := enq.Calls()
	// The vod has a non-empty name and no tags are configured; only blurb and
	// content are empty. With all four types configured, both are queued.
	wantTypes := map[string]bool{}
	for _, c := range calls {
		if c.Mid != midVod {
			t.Fatalf("enqueue mid = %d, want %d", c.Mid, midVod)
		}
		if len(c.RIDs) != 1 || c.RIDs[0] != 1 {
			t.Fatalf("enqueue rids = %v, want [1]", c.RIDs)
		}
		wantTypes[c.Type] = true
	}
	if !wantTypes[suggestion.TypeSummary] {
		t.Fatalf("summary (description) was not enqueued; calls = %v", calls)
	}
}

func TestHandleOnlyDescriptionMissingEnqueuesSummaryOnly(t *testing.T) {
	enq := NewRecordingEnqueuer()
	repo := NewMemoryRepo()
	repo.SeedVod(1, Vod{Name: "标题", Blurb: "", Content: "正文"})
	repo.SeedTags(1, []string{"动作"})
	svc := New(func() Config { return Config{Enabled: true, Types: SupportedTypes()} }, repo, enq)
	p := NewPlugin(svc)

	if _, _, err := p.Handle(testCtx(), hooks.HookVodBeforeSave, updatePayload(1, nil)); err != nil {
		t.Fatal(err)
	}
	calls := enq.Calls()
	if len(calls) != 1 || calls[0].Type != suggestion.TypeSummary {
		t.Fatalf("calls = %v, want exactly one summary enqueue", calls)
	}
}

func TestHandleCreateNoEnqueue(t *testing.T) {
	enq := NewRecordingEnqueuer()
	repo := NewMemoryRepo()
	// Seed a vod with empty descriptive fields so that a mis-detected create
	// (id defaulting to an existing row) would enqueue; the create guard must
	// short-circuit before any row is consulted.
	repo.SeedVod(1, Vod{})
	svc := New(func() Config { return Config{Enabled: true, Types: SupportedTypes()} }, repo, enq)
	p := NewPlugin(svc)

	// Create without id.
	if _, _, err := p.Handle(testCtx(), hooks.HookVodBeforeSave, createPayload(map[string]any{"name": "新片"})); err != nil {
		t.Fatal(err)
	}
	// Create with a nil id (v11 `$payload['id'] ?? null` → null → not int).
	if _, _, err := p.Handle(testCtx(), hooks.HookVodBeforeSave, map[string]any{"id": nil, "data": map[string]any{"name": "新片"}}); err != nil {
		t.Fatal(err)
	}
	if got := enq.Calls(); len(got) != 0 {
		t.Fatalf("enqueued %d times for a create, want 0", len(got))
	}
}

func TestHandleConfigDisabledNoEnqueue(t *testing.T) {
	enq := NewRecordingEnqueuer()
	repo := NewMemoryRepo()
	repo.SeedVod(1, Vod{})
	svc := New(func() Config { return Config{Enabled: false, Types: SupportedTypes()} }, repo, enq)
	p := NewPlugin(svc)

	if _, _, err := p.Handle(testCtx(), hooks.HookVodBeforeSave, updatePayload(1, nil)); err != nil {
		t.Fatal(err)
	}
	if got := enq.Calls(); len(got) != 0 {
		t.Fatalf("enqueued %d times while disabled, want 0", len(got))
	}
}

func TestHandleTypesFilteredToSupported(t *testing.T) {
	enq := NewRecordingEnqueuer()
	repo := NewMemoryRepo()
	repo.SeedVod(1, Vod{})
	svc := New(func() Config {
		// seo_title / type_id are not in SUPPORTED_TYPES and must be dropped;
		// summary is kept; a duplicate summary is collapsed.
		return Config{Enabled: true, Types: []string{suggestion.TypeSeoTitle, suggestion.TypeSummary, suggestion.TypeTypeID, suggestion.TypeSummary}}
	}, repo, enq)
	p := NewPlugin(svc)

	if _, _, err := p.Handle(testCtx(), hooks.HookVodBeforeSave, updatePayload(1, nil)); err != nil {
		t.Fatal(err)
	}
	calls := enq.Calls()
	if len(calls) != 1 || calls[0].Type != suggestion.TypeSummary {
		t.Fatalf("calls = %v, want exactly one summary enqueue (unsupported types dropped, duplicate collapsed)", calls)
	}
}

func TestHandleEmptyTypesNoEnqueue(t *testing.T) {
	enq := NewRecordingEnqueuer()
	repo := NewMemoryRepo()
	repo.SeedVod(1, Vod{})
	svc := New(func() Config { return Config{Enabled: true, Types: []string{suggestion.TypeSeoTitle}} }, repo, enq)
	p := NewPlugin(svc)

	if _, _, err := p.Handle(testCtx(), hooks.HookVodBeforeSave, updatePayload(1, nil)); err != nil {
		t.Fatal(err)
	}
	if got := enq.Calls(); len(got) != 0 {
		t.Fatalf("enqueued %d times with an all-unsupported type set, want 0", len(got))
	}
}

func TestHandleIncomingNonEmptyNoEnqueue(t *testing.T) {
	enq := NewRecordingEnqueuer()
	repo := NewMemoryRepo()
	repo.SeedVod(1, Vod{Name: "", Blurb: "", Content: ""})
	svc := New(func() Config { return Config{Enabled: true, Types: SupportedTypes()} }, repo, enq)
	p := NewPlugin(svc)

	// This submit fills name, blurb and content; tags key absent but there are
	// seeded tags, so nothing is missing.
	repo.SeedTags(1, []string{"动作"})
	if _, _, err := p.Handle(testCtx(), hooks.HookVodBeforeSave, updatePayload(1, map[string]any{
		"name": "标题", "blurb": "简介", "content": "正文",
	})); err != nil {
		t.Fatal(err)
	}
	if got := enq.Calls(); len(got) != 0 {
		t.Fatalf("enqueued %d times for a fully-filled submit, want 0: %v", len(got), got)
	}
}

func TestHandleCurrentValueNotEmptyNoEnqueue(t *testing.T) {
	enq := NewRecordingEnqueuer()
	repo := NewMemoryRepo()
	repo.SeedVod(1, Vod{Name: "标题", Blurb: "已有简介", Content: "正文"})
	repo.SeedTags(1, []string{"动作"})
	svc := New(func() Config { return Config{Enabled: true, Types: SupportedTypes()} }, repo, enq)
	p := NewPlugin(svc)

	// No field given this time, but every current field is already non-empty.
	if _, _, err := p.Handle(testCtx(), hooks.HookVodBeforeSave, updatePayload(1, nil)); err != nil {
		t.Fatal(err)
	}
	if got := enq.Calls(); len(got) != 0 {
		t.Fatalf("enqueued %d times for a non-empty current row, want 0", len(got))
	}
}

func TestHandleTagExplicitSubmitNeverMissing(t *testing.T) {
	enq := NewRecordingEnqueuer()
	repo := NewMemoryRepo()
	repo.SeedVod(1, Vod{Name: "标题", Blurb: "简介", Content: "正文"})
	svc := New(func() Config { return Config{Enabled: true, Types: []string{suggestion.TypeTag}} }, repo, enq)
	p := NewPlugin(svc)

	// `tags` present (even empty) is an explicit choice: never auto-queued.
	if _, _, err := p.Handle(testCtx(), hooks.HookVodBeforeSave, updatePayload(1, map[string]any{"tags": []string{}})); err != nil {
		t.Fatal(err)
	}
	if got := enq.Calls(); len(got) != 0 {
		t.Fatalf("enqueued %d times for an explicit tags submit, want 0", len(got))
	}
}

func TestHandleVodNotFoundNoEnqueue(t *testing.T) {
	enq := NewRecordingEnqueuer()
	repo := NewMemoryRepo()
	svc := New(func() Config { return Config{Enabled: true, Types: SupportedTypes()} }, repo, enq)
	p := NewPlugin(svc)

	if _, _, err := p.Handle(testCtx(), hooks.HookVodBeforeSave, updatePayload(999, nil)); err != nil {
		t.Fatal(err)
	}
	if got := enq.Calls(); len(got) != 0 {
		t.Fatalf("enqueued %d times for a missing vod, want 0", len(got))
	}
}

// TestHandleEnqueueErrorPropagates proves the budget-rejection contract at the
// Handle level: an Enqueue error (ai_daily_quota_exceeded) is returned, so the
// dispatcher can isolate it. The save is not blocked — see the dispatcher test.
func TestHandleEnqueueErrorPropagates(t *testing.T) {
	enq := NewRecordingEnqueuer()
	enq.SetErr(suggestion.ErrDailyQuotaExceeded)
	repo := NewMemoryRepo()
	repo.SeedVod(1, Vod{})
	svc := New(func() Config { return Config{Enabled: true, Types: []string{suggestion.TypeSummary}} }, repo, enq)
	p := NewPlugin(svc)

	_, _, err := p.Handle(testCtx(), hooks.HookVodBeforeSave, updatePayload(1, nil))
	if !errors.Is(err, suggestion.ErrDailyQuotaExceeded) {
		t.Fatalf("Handle err = %v, want ErrDailyQuotaExceeded", err)
	}
	if got := enq.Calls(); len(got) != 1 {
		t.Fatalf("enqueued %d times, want 1 (the failing call)", len(got))
	}
}

// TestHandleRepoErrorPropagates proves a repository read error also surfaces
// (so it can be isolated), instead of silently enqueuing or swallowing.
func TestHandleRepoErrorPropagates(t *testing.T) {
	repo := NewMemoryRepo()
	repo.SeedVod(1, Vod{})
	boom := errors.New("vod read failed")
	repo.SetFindErr(boom)
	svc := New(func() Config { return Config{Enabled: true, Types: SupportedTypes()} }, repo, NewRecordingEnqueuer())
	p := NewPlugin(svc)

	_, _, err := p.Handle(testCtx(), hooks.HookVodBeforeSave, updatePayload(1, nil))
	if !errors.Is(err, boom) {
		t.Fatalf("Handle err = %v, want the FindVod error", err)
	}
}

// TestDispatcherIsolatesEnqueueError is the "预算拒绝不阻塞保存" acceptance at
// the dispatcher level: an aicontent enqueue error is isolated into Failures
// and the dispatch returns no error, so the surrounding save flow continues.
func TestDispatcherIsolatesEnqueueError(t *testing.T) {
	enq := NewRecordingEnqueuer()
	enq.SetErr(suggestion.ErrDailyQuotaExceeded)
	repo := NewMemoryRepo()
	repo.SeedVod(1, Vod{})
	svc := New(func() Config { return Config{Enabled: true, Types: SupportedTypes()} }, repo, enq)

	d := &hooks.Dispatcher{Enabled: func() ([]hooks.Plugin, error) {
		return []hooks.Plugin{NewPlugin(svc)}, nil
	}}

	// Notify is the observation-style dispatch used by a save flow: an isolated
	// listener failure must not surface as an error.
	if err := d.Notify(testCtx(), hooks.HookVodBeforeSave, updatePayload(1, nil)); err != nil {
		t.Fatalf("Notify err = %v, want nil (non-blocking hook isolates the failure)", err)
	}

	res, err := d.Filter(testCtx(), hooks.HookVodBeforeSave, updatePayload(1, nil))
	if err != nil {
		t.Fatalf("Filter err = %v, want nil", err)
	}
	if len(res.Failures) != 1 || res.Failures[0].Slug != "aicontent" {
		t.Fatalf("Failures = %v, want exactly the aicontent failure isolated", res.Failures)
	}
	// The payload is untouched: the plugin contributes nothing, even on failure.
	if _, injected := res.Payload["suggested"]; injected {
		t.Fatalf("payload was mutated by the plugin: %v", res.Payload)
	}
}

// TestHandleNeverContributesPayload proves "不自动回写/发布": the plugin never
// returns a payload contribution, so the save cannot pick up generated content.
func TestHandleNeverContributesPayload(t *testing.T) {
	enq := NewRecordingEnqueuer()
	repo := NewMemoryRepo()
	repo.SeedVod(1, Vod{})
	svc := New(func() Config { return Config{Enabled: true, Types: SupportedTypes()} }, repo, enq)
	p := NewPlugin(svc)

	payload := updatePayload(1, map[string]any{"seed": 1})
	out, drop, err := p.Handle(testCtx(), hooks.HookVodBeforeSave, payload)
	if err != nil || drop {
		t.Fatalf("Handle = drop %v err %v, want neither", drop, err)
	}
	if out != nil {
		t.Fatalf("out = %v, want nil (never writes back into the save)", out)
	}
	// The original payload map is untouched.
	if id, _ := payload["id"].(int64); id != 1 || len(payload) != 2 {
		t.Fatalf("input payload mutated: %v", payload)
	}
	if data, ok := payload["data"].(map[string]any); !ok || data["seed"] != 1 || len(data) != 1 {
		t.Fatalf("input payload data mutated: %v", payload["data"])
	}
}

// TestD07 is the D07 domain entry point for this slice. It runs the aicontent
// acceptance assertions of inventory.json#D07.gaps[3]: update + double-empty
// description enqueues a pending suggestion, create does not enqueue, content
// is never auto-written/published, and a budget rejection does not block the
// save.
func TestD07(t *testing.T) {
	t.Run("G_update_double_empty_description_enqueues", TestHandleUpdateDoubleEmptyDescriptionEnqueues)
	t.Run("G_only_description_missing_enqueues_summary", TestHandleOnlyDescriptionMissingEnqueuesSummaryOnly)
	t.Run("G_create_no_enqueue", TestHandleCreateNoEnqueue)
	t.Run("G_config_disabled_no_enqueue", TestHandleConfigDisabledNoEnqueue)
	t.Run("G_types_filtered_to_supported", TestHandleTypesFilteredToSupported)
	t.Run("G_incoming_nonempty_no_enqueue", TestHandleIncomingNonEmptyNoEnqueue)
	t.Run("G_current_nonempty_no_enqueue", TestHandleCurrentValueNotEmptyNoEnqueue)
	t.Run("G_tag_explicit_submit_never_missing", TestHandleTagExplicitSubmitNeverMissing)
	t.Run("G_vod_not_found_no_enqueue", TestHandleVodNotFoundNoEnqueue)
	t.Run("G_enqueue_error_propagates", TestHandleEnqueueErrorPropagates)
	t.Run("G_repo_error_propagates", TestHandleRepoErrorPropagates)
	t.Run("G_dispatcher_isolates_budget_rejection", TestDispatcherIsolatesEnqueueError)
	t.Run("G_never_contributes_payload", TestHandleNeverContributesPayload)
}
