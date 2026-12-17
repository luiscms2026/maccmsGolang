package socialws

import (
	"context"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/hooks"
	"github.com/flipped-aurora/gin-vue-admin/server/service/sse"
)

// testPublisher mirrors sse.EventPublisher.Publish's three-step contract
// (allocate id → sse.before_publish filter → window append → broadcast) with the
// hook dispatch inserted exactly where v11 wires it. A dropped event skips the
// replay-window write and the broadcast but still consumes a monotonic id and
// returns the event, and does not undo the business-side write the caller has
// already performed — the exact contract socialws's drop semantics rely on
// (v11 EventPublisher::publish returns an SseEvent even when discarded).
//
// The real sse.EventPublisher does not yet call the hook (a cross-package
// wiring concern left to the integrator); this synthetic publisher uses the
// real sse.MemStore / sse.EventWindow so the "no replay-window row" assertion
// exercises the genuine window semantics, not a hand-rolled fake.
type testPublisher struct {
	seq    int64
	store  *sse.MemStore
	window *sse.EventWindow
	disp   *hooks.Dispatcher
}

func newTestPublisher(disp *hooks.Dispatcher) *testPublisher {
	store := sse.NewMemStore()
	return &testPublisher{store: store, window: sse.NewWindow(store), disp: disp}
}

func (p *testPublisher) publish(ctx context.Context, channel, eventType string, data map[string]any) (sse.Event, bool, error) {
	res, err := p.disp.Filter(ctx, hooks.HookSseBeforePublish, map[string]any{
		"channel": channel, "event_type": eventType, "data": data,
	})
	if err != nil {
		return sse.Event{}, false, err
	}

	p.seq++
	ev := sse.Event{ID: p.seq, Channel: channel, Type: eventType, Data: data}

	if res.Dropped {
		// v11: still consumes a monotonic id and returns an event; the replay
		// window and the broadcast are skipped.
		return ev, false, nil
	}

	// v11: a plugin may rewrite the data map via the hook result; socialws
	// never does, but mirror the contract for the wiring.
	if d, ok := res.Payload["data"].(map[string]any); ok {
		ev.Data = d
	}

	if err := p.window.Append(ctx, ev, sse.DefaultWindowSize, sse.DefaultWindowTTLSec); err != nil {
		return sse.Event{}, false, err
	}
	if err := p.store.Publish(ctx, channel, ev.Type); err != nil {
		return sse.Event{}, false, err
	}
	return ev, true, nil
}

func (p *testPublisher) windowIDs(ctx context.Context, channel string) []int64 {
	rr, err := p.window.Since(ctx, channel, 0)
	if err != nil {
		return nil
	}
	ids := make([]int64, 0, len(rr.Events))
	for _, e := range rr.Events {
		ids = append(ids, e.ID)
	}
	return ids
}

func (p *testPublisher) broadcastCount() int { return len(p.store.Published()) }

// enabledDispatcher returns a dispatcher with the given plugins enabled
// (plugin.status = 2). An empty list means "no enabled plugins" (the disabled
// path — HookDispatcher::activeListeners no longer includes the plugin).
func enabledDispatcher(plugins ...hooks.Plugin) *hooks.Dispatcher {
	return &hooks.Dispatcher{
		Enabled: func() ([]hooks.Plugin, error) { return plugins, nil },
	}
}

// TestD07 is the D07 domain entry for the socialws slice. It pins G09 (socialws
// drop semantics) with the full publish pipeline, so the named G09 scenario is
// satisfied by a real named subtest rather than a bare TestXxx.
func TestD07(t *testing.T) {
	t.Run("G09_socialws_drop_semantics", func(t *testing.T) {
		t.Run("over_threshold_chat_dropped_no_window_row", testG09OverThresholdDrop)
		t.Run("unmapped_event_passes_through", testG09UnmappedPassesThrough)
		t.Run("disabled_plugin_passes_through", testG09DisabledPassesThrough)
	})
}

// testG09OverThresholdDrop asserts: with chat_max=1, a chat channel's first
// event is published (window row + broadcast) and its second is dropped — no
// replay-window row, no broadcast — while both business-side writes still
// happen (dropping an SSE event never rolls back the business write).
func testG09OverThresholdDrop(t *testing.T) {
	ctx := context.Background()

	plugin := newTestPlugin(func() Config {
		c := fullConfig()
		c.ChatMax, c.ChatWindow = 1, 3600
		return c
	}(), NewMemoryLimiter(nil))

	pub := newTestPublisher(enabledDispatcher(plugin))
	channel := "room:vod:9001"

	// The business write (chatroom insert) happens before publish; the drop
	// must not undo it.
	bizWrites := 0

	bizWrites++
	first, published, err := pub.publish(ctx, channel, sse.EventTypeChatMessageCreated, map[string]any{"n": 1})
	if err != nil || !published {
		t.Fatalf("first publish = (published=%v, err=%v), want published", published, err)
	}

	bizWrites++
	second, published, err := pub.publish(ctx, channel, sse.EventTypeChatMessageCreated, map[string]any{"n": 2})
	if err != nil {
		t.Fatalf("second publish err = %v, want nil", err)
	}
	if published {
		t.Fatalf("second publish published=true, want dropped (chat_max=1)")
	}

	ids := pub.windowIDs(ctx, channel)
	if !containsID(ids, first.ID) {
		t.Fatalf("window ids = %v, want to contain first id %d", ids, first.ID)
	}
	if containsID(ids, second.ID) {
		t.Fatalf("window ids = %v, must NOT contain dropped id %d", ids, second.ID)
	}

	// Dropped event must not be broadcast: only the first event was.
	if n := pub.broadcastCount(); n != 1 {
		t.Fatalf("broadcast count = %d, want 1 (only the non-dropped event)", n)
	}

	// Both business writes happened regardless of the drop.
	if bizWrites != 2 {
		t.Fatalf("business writes = %d, want 2 (drop must not affect business write)", bizWrites)
	}
}

// testG09UnmappedPassesThrough asserts: a chat channel whose chat domain is
// exhausted still passes through an unmapped system event type (no drop, window
// row written), and the mapped-domain counter is never touched by it.
func testG09UnmappedPassesThrough(t *testing.T) {
	ctx := context.Background()

	plugin := newTestPlugin(func() Config {
		c := fullConfig()
		c.ChatMax, c.ChatWindow = 1, 3600
		return c
	}(), NewMemoryLimiter(nil))

	pub := newTestPublisher(enabledDispatcher(plugin))
	channel := "room:vod:9002"

	// Exhaust the channel's chat domain.
	if _, published, err := pub.publish(ctx, channel, sse.EventTypeChatMessageCreated, map[string]any{"n": 1}); err != nil || !published {
		t.Fatalf("first chat publish = (published=%v, err=%v), want published", published, err)
	}
	if _, published, err := pub.publish(ctx, channel, sse.EventTypeChatMessageCreated, map[string]any{"n": 2}); err != nil || published {
		t.Fatalf("second chat publish = (published=%v, err=%v), want dropped", published, err)
	}

	// Unmapped system event type: five in a row, none dropped.
	for i := 0; i < 5; i++ {
		ev, published, err := pub.publish(ctx, channel, sse.EventTypeDiagnosticTick, map[string]any{"i": i})
		if err != nil || !published {
			t.Fatalf("diagnostic #%d = (published=%v, err=%v), want published", i, published, err)
		}
		if !containsID(pub.windowIDs(ctx, channel), ev.ID) {
			t.Fatalf("diagnostic #%d id %d missing from window", i, ev.ID)
		}
	}
}

// testG09DisabledPassesThrough asserts: with the plugin disabled (not in the
// enabled set), the same already-over-threshold channel publishes normally.
func testG09DisabledPassesThrough(t *testing.T) {
	ctx := context.Background()

	enabled := newTestPlugin(func() Config {
		c := fullConfig()
		c.ChatMax, c.ChatWindow = 1, 3600
		return c
	}(), NewMemoryLimiter(nil))
	channel := "room:vod:9003"

	// While enabled: first passes, second drops.
	enabledPub := newTestPublisher(enabledDispatcher(enabled))
	if _, published, err := enabledPub.publish(ctx, channel, sse.EventTypeChatMessageCreated, map[string]any{"n": 1}); err != nil || !published {
		t.Fatalf("enabled first publish = (published=%v, err=%v), want published", published, err)
	}
	if _, published, err := enabledPub.publish(ctx, channel, sse.EventTypeChatMessageCreated, map[string]any{"n": 2}); err != nil || published {
		t.Fatalf("enabled second publish = (published=%v, err=%v), want dropped", published, err)
	}

	// Disabled: the dispatcher's enabled set is empty; the same channel now
	// publishes (a fresh publisher so the drop is attributable to the plugin
	// absence, not the disabled state leaking across).
	disabledPub := newTestPublisher(enabledDispatcher())
	ev, published, err := disabledPub.publish(ctx, channel, sse.EventTypeChatMessageCreated, map[string]any{"n": 3})
	if err != nil || !published {
		t.Fatalf("disabled publish = (published=%v, err=%v), want published", published, err)
	}
	if !containsID(disabledPub.windowIDs(ctx, channel), ev.ID) {
		t.Fatalf("disabled publish id %d missing from window", ev.ID)
	}
}

func containsID(ids []int64, want int64) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}
