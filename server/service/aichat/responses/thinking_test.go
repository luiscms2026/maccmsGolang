package responses

import (
	"context"
	"errors"
	"testing"
)

func TestRunThinkingToolLoop(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	recall := &fakeRecall{result: RecallResult{
		Cards:          []Card{card(10, "星际穿越", "马修"), card(11, "银翼杀手", "哈里森")},
		CandidateCount: 2,
		Sources:        map[string]any{"meili": "hit"},
	}}
	driver := &fakeDriver{results: []DriverResult{
		{ToolCalls: []ToolCall{{ID: "c1", Name: "catalog_search", Arguments: `{"query":"科幻"}`}}},
		{Text: "为你找到了这些科幻片。"},
	}}
	svc := newTestService(mem, fixedConfig(nil), recall, driver)

	turn, err := svc.Prepare(ctx, ThreadOwner{}, Request{Input: "找科幻片", SearchMode: ModeThinking})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	cw := &captureWriter{}
	svc.Run(ctx, turn, cw)

	if driver.calls != 2 {
		t.Fatalf("driver calls = %d, want 2", driver.calls)
	}
	if recall.calls != 1 {
		t.Fatalf("recall calls = %d, want 1 (catalog_search)", recall.calls)
	}
	if recall.lastQuery != "科幻" {
		t.Fatalf("catalog_search query = %q, want %q", recall.lastQuery, "科幻")
	}

	completed := mustFind(t, cw, EventCompleted)
	cresp := asMapVal(t, completed, "response")
	if strFieldVal(t, cresp, "output_text") != "为你找到了这些科幻片。" {
		t.Fatalf("output_text = %q", strFieldVal(t, cresp, "output_text"))
	}
	if strFieldVal(t, cresp, "strategy") != StrategyCatalogSearch {
		t.Fatalf("strategy = %q, want %q", strFieldVal(t, cresp, "strategy"), StrategyCatalogSearch)
	}
	movies, ok := cresp["movies"].([]Card)
	if !ok || len(movies) != 2 {
		t.Fatalf("movies = %#v, want 2 presented cards", cresp["movies"])
	}
}

func TestRunThinkingStreamsTextDelta(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	recall := &fakeRecall{result: RecallResult{Sources: map[string]any{}}}
	driver := &fakeDriver{
		events: func(req DriverRequest, on func(DriverEvent) error) error {
			if err := on(DriverEvent{Type: "text_delta", Text: "你好"}); err != nil {
				return err
			}
			return on(DriverEvent{Type: "text_delta", Text: "，找到了"})
		},
		results: []DriverResult{{Text: "你好，找到了"}},
	}
	svc := newTestService(mem, fixedConfig(nil), recall, driver)

	turn, _ := svc.Prepare(ctx, ThreadOwner{}, Request{Input: "x", SearchMode: ModeThinking})
	cw := &captureWriter{}
	svc.Run(ctx, turn, cw)

	deltas := cw.findAll(EventOutputTextDelta)
	if len(deltas) != 2 {
		t.Fatalf("output_text.delta count = %d, want 2", len(deltas))
	}
	if strFieldVal(t, deltas[0], "delta") != "你好" {
		t.Fatalf("delta[0] = %q", strFieldVal(t, deltas[0], "delta"))
	}
}

func TestRunThinkingStepLimit(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	recall := &fakeRecall{result: RecallResult{Cards: []Card{card(1, "a", "b")}, Sources: map[string]any{"meili": "hit"}}}
	// The model keeps asking for tools, but cap=1 forces step_limit.
	driver := &fakeDriver{results: []DriverResult{
		{ToolCalls: []ToolCall{{ID: "c1", Name: "catalog_search", Arguments: `{"query":"x"}`}}},
	}}
	svc := newTestService(mem, fixedConfig(func(c *Config) { c.LLMCallCap = 1 }), recall, driver)

	turn, _ := svc.Prepare(ctx, ThreadOwner{}, Request{Input: "x", SearchMode: ModeThinking})
	cw := &captureWriter{}
	svc.Run(ctx, turn, cw)

	completed := mustFind(t, cw, EventCompleted)
	cresp := asMapVal(t, completed, "response")
	if cresp["degraded"] != true {
		t.Fatalf("degraded = %v, want true", cresp["degraded"])
	}
	if strFieldVal(t, cresp, "degraded_reason") != "step_limit" {
		t.Fatalf("degraded_reason = %q, want step_limit", strFieldVal(t, cresp, "degraded_reason"))
	}
	if strFieldVal(t, cresp, "output_text") != labelStepLimit {
		t.Fatalf("output_text = %q, want step-limit label", strFieldVal(t, cresp, "output_text"))
	}
}

func TestRunThinkingUpstreamFailedRetryable(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	driver := &fakeDriver{err: errors.New("timeout")}
	svc := newTestService(mem, fixedConfig(nil), &fakeRecall{}, driver)

	turn, _ := svc.Prepare(ctx, ThreadOwner{}, Request{Input: "x", SearchMode: ModeThinking})
	cw := &captureWriter{}
	svc.Run(ctx, turn, cw)

	failed := mustFind(t, cw, EventFailed)
	errMap := asMapVal(t, asMapVal(t, failed, "response"), "error")
	if strFieldVal(t, errMap, "code") != CodeUpstreamFailed {
		t.Fatalf("code = %q, want ai_upstream_failed", strFieldVal(t, errMap, "code"))
	}
	if errMap["retryable"] != true {
		t.Fatalf("retryable = %v, want true", errMap["retryable"])
	}
}

func TestRunThinkingUpstreamFailedNonRetryable(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	driver := &fakeDriver{err: &NonRetryable{Err: errors.New("blocked url")}}
	svc := newTestService(mem, fixedConfig(nil), &fakeRecall{}, driver)

	turn, _ := svc.Prepare(ctx, ThreadOwner{}, Request{Input: "x", SearchMode: ModeThinking})
	cw := &captureWriter{}
	svc.Run(ctx, turn, cw)

	failed := mustFind(t, cw, EventFailed)
	errMap := asMapVal(t, asMapVal(t, failed, "response"), "error")
	if errMap["retryable"] != false {
		t.Fatalf("retryable = %v, want false for non-retryable", errMap["retryable"])
	}
}

func TestRunThinkingExpandedStrategy(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	recall := &fakeRecall{result: RecallResult{Cards: []Card{card(1, "a", "b")}, Sources: map[string]any{"meili": "hit"}}}
	expander := &fakeExpander{terms: []string{"科幻", "太空"}}
	driver := &fakeDriver{results: []DriverResult{
		{ToolCalls: []ToolCall{{ID: "c1", Name: "semantic_expand", Arguments: `{"query":"科幻"}`}}},
		{ToolCalls: []ToolCall{{ID: "c2", Name: "catalog_search", Arguments: `{"query":"科幻"}`}}},
		{Text: "done"},
	}}
	svc := New(Deps{
		Config: fixedConfig(nil), Threads: mem, Quota: mem, Actions: mem, Feedback: mem,
		Recall: recall, Expand: expander, Rerank: &fakeReranker{}, Federation: &fakeFederation{},
		Image: &fakeImage{}, Driver: driver, Variants: &fakeVariants{},
	})

	turn, _ := svc.Prepare(ctx, ThreadOwner{}, Request{Input: "x", SearchMode: ModeThinking})
	cw := &captureWriter{}
	svc.Run(ctx, turn, cw)

	completed := mustFind(t, cw, EventCompleted)
	cresp := asMapVal(t, completed, "response")
	if strFieldVal(t, cresp, "strategy") != StrategySemanticHybrid {
		t.Fatalf("strategy = %q, want %q (expanded)", strFieldVal(t, cresp, "strategy"), StrategySemanticHybrid)
	}
}

// TestRunThinkingCompletedSourcesEmptyArray locks the P1 fix that a thinking
// turn with no catalog_search completes with `sources: []` (v11 `AiAgentState
// ::$sources = []`), never `{}`.
func TestRunThinkingCompletedSourcesEmptyArray(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	driver := &fakeDriver{results: []DriverResult{{Text: "hi"}}}
	svc := newTestService(mem, fixedConfig(nil), &fakeRecall{}, driver)

	turn, _ := svc.Prepare(ctx, ThreadOwner{}, Request{Input: "x", SearchMode: ModeThinking})
	cw := &captureWriter{}
	svc.Run(ctx, turn, cw)

	completed := mustFind(t, cw, EventCompleted)
	cresp := asMapVal(t, completed, "response")
	sources, ok := cresp["sources"].([]any)
	if !ok {
		t.Fatalf("sources = %#v (%T), want [] (empty JSON array)", cresp["sources"], cresp["sources"])
	}
	if len(sources) != 0 {
		t.Fatalf("sources len = %d, want 0", len(sources))
	}
	// degraded_reason / empty_reason must be null, not "".
	if cresp["degraded_reason"] != nil {
		t.Fatalf("degraded_reason = %#v, want null", cresp["degraded_reason"])
	}
	if cresp["empty_reason"] != "no_match" {
		t.Fatalf("empty_reason = %#v, want no_match (cards empty)", cresp["empty_reason"])
	}
}

// TestRunThinkingDisconnectSilentRollback locks the fix that a client
// disconnect during a streamed thinking delta rolls back silently (no
// response.failed, no limiter failure accounting), matching v11's separate
// AiClientDisconnectedException catch.
func TestRunThinkingDisconnectSilentRollback(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	driver := &fakeDriver{
		events: func(req DriverRequest, on func(DriverEvent) error) error {
			return on(DriverEvent{Type: "text_delta", Text: "你好"})
		},
	}
	svc := newTestService(mem, fixedConfig(nil), &fakeRecall{}, driver)

	turn, _ := svc.Prepare(ctx, ThreadOwner{}, Request{Input: "x", SearchMode: ModeThinking})
	cw := &captureWriter{abortAt: 3} // response.created, run_event, then the delta
	svc.Run(ctx, turn, cw)

	if hasFrame(cw, EventFailed) {
		t.Fatal("disconnect during delta must not emit response.failed")
	}
	if mem.ThreadCount() != 0 {
		t.Fatalf("empty thread not discarded on disconnect, threads=%d", mem.ThreadCount())
	}
}
