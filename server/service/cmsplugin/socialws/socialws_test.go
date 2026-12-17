package socialws

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/hooks"
	"github.com/flipped-aurora/gin-vue-admin/server/service/sse"
)

func testCtx() context.Context { return context.Background() }

func newTestPlugin(cfg Config, limiter Limiter) *Plugin {
	return NewPlugin(limiter, ConfigFunc(func(context.Context) (Config, error) { return cfg, nil }))
}

// fullConfig returns a Config with every field set (so a test can override only
// the fields it cares about and never depends on cross-test residue).
func fullConfig() Config {
	return Config{
		ChatMax: 30, ChatWindow: 3600,
		PMMax: 20, PMWindow: 3600,
		NotifyMax: 60, NotifyWindow: 3600,
	}
}

func TestThrottleDomainForMapped(t *testing.T) {
	cases := []struct {
		event  string
		domain string
	}{
		{sse.EventTypeChatMessageCreated, DomainChat},
		{sse.EventTypePMReceived, DomainPM},
		{sse.EventTypeNotifyCreated, DomainNotify},
	}

	seen := map[string]bool{}
	for _, c := range cases {
		got, ok := ThrottleDomainFor(c.event)
		if !ok || got != c.domain {
			t.Fatalf("ThrottleDomainFor(%q) = (%q, %v), want (%q, true)", c.event, got, ok, c.domain)
		}
		seen[got] = true
	}
	// The three domains must be pairwise distinct — a duplicate would make
	// unrelated social events share one counter (the domain-isolation promise).
	if len(seen) != 3 {
		t.Fatalf("mapped domains not pairwise distinct: %v", seen)
	}
}

func TestThrottleDomainForUnmapped(t *testing.T) {
	for _, event := range []string{
		sse.EventTypeResyncRequired,
		sse.EventTypeDiagnosticTick,
		sse.EventTypeDanmakuCreated,
		sse.EventTypeDynamicsCreated,
		sse.EventTypeFollowCreated,
		"",
		"not.a.real.event.type",
	} {
		if _, ok := ThrottleDomainFor(event); ok {
			t.Fatalf("ThrottleDomainFor(%q) mapped, want unmapped (pass through)", event)
		}
	}
}

func TestDefaultConfigMatchesV11(t *testing.T) {
	want := Config{
		ChatMax: 30, ChatWindow: 10,
		PMMax: 20, PMWindow: 60,
		NotifyMax: 60, NotifyWindow: 60,
	}
	if got := DefaultConfig(); got != want {
		t.Fatalf("DefaultConfig() = %+v, want %+v", got, want)
	}
}

func TestConfigLimitsFor(t *testing.T) {
	cfg := Config{ChatMax: 5, ChatWindow: 9, PMMax: 6, PMWindow: 61, NotifyMax: 7, NotifyWindow: 62}

	cases := []struct {
		domain string
		max    int
		window int
	}{
		{DomainChat, 5, 9},
		{DomainPM, 6, 61},
		{DomainNotify, 7, 62},
		{"socialws_unknown", 0, 0},
	}
	for _, tc := range cases {
		max, window := cfg.LimitsFor(tc.domain)
		if max != tc.max || window != tc.window {
			t.Fatalf("LimitsFor(%q) = (%d, %d), want (%d, %d)", tc.domain, max, window, tc.max, tc.window)
		}
	}
}

func TestPluginMetadata(t *testing.T) {
	p := NewPlugin(NewMemoryLimiter(nil), nil)
	if p.Slug() != "socialws" {
		t.Fatalf("Slug() = %q, want socialws", p.Slug())
	}
	if !reflect.DeepEqual(p.Hooks(), []string{hooks.HookSseBeforePublish}) {
		t.Fatalf("Hooks() = %v, want [%s]", p.Hooks(), hooks.HookSseBeforePublish)
	}
}

func TestHandleNonTargetHookNoContribution(t *testing.T) {
	p := NewPlugin(NewMemoryLimiter(nil), nil)
	out, drop, err := p.Handle(testCtx(), hooks.HookVodAfterSave, map[string]any{
		"event_type": sse.EventTypeChatMessageCreated, "channel": "room:vod:1",
	})
	if err != nil || drop || out != nil {
		t.Fatalf("Handle(non-target hook) = (out=%v, drop=%v, err=%v), want no contribution", out, drop, err)
	}
}

func TestHandleUnmappedEventPassesThrough(t *testing.T) {
	lim := NewMemoryLimiter(nil)
	p := newTestPlugin(fullConfig(), lim)

	out, drop, err := p.Handle(testCtx(), hooks.HookSseBeforePublish, map[string]any{
		"event_type": sse.EventTypeDiagnosticTick, "channel": "room:vod:1",
	})
	if err != nil || drop || out != nil {
		t.Fatalf("Handle(unmapped) = (out=%v, drop=%v, err=%v), want pass through", out, drop, err)
	}
	if n := len(lim.Counts()); n != 0 {
		t.Fatalf("limiter touched %d times for unmapped event, want 0", n)
	}
}

func TestHandleNonStringEventTypePassesThrough(t *testing.T) {
	lim := NewMemoryLimiter(nil)
	p := newTestPlugin(fullConfig(), lim)

	// Non-string event_type → treated as empty → unmapped → pass through.
	out, drop, err := p.Handle(testCtx(), hooks.HookSseBeforePublish, map[string]any{
		"event_type": 12345, "channel": "room:vod:1",
	})
	if err != nil || drop || out != nil {
		t.Fatalf("Handle(non-string event_type) = (out=%v, drop=%v, err=%v), want pass through", out, drop, err)
	}
	if n := len(lim.Counts()); n != 0 {
		t.Fatalf("limiter touched %d times for non-string event_type, want 0", n)
	}
}

func TestHandleEmptyOrNonStringChannelPassesThrough(t *testing.T) {
	lim := NewMemoryLimiter(nil)
	p := newTestPlugin(fullConfig(), lim)

	for _, channel := range []any{"", 42, nil} {
		out, drop, err := p.Handle(testCtx(), hooks.HookSseBeforePublish, map[string]any{
			"event_type": sse.EventTypeChatMessageCreated, "channel": channel,
		})
		if err != nil || drop || out != nil {
			t.Fatalf("Handle(channel=%v) = (out=%v, drop=%v, err=%v), want pass through", channel, out, drop, err)
		}
	}
	if n := len(lim.Counts()); n != 0 {
		t.Fatalf("limiter touched %d times for empty channel, want 0", n)
	}
}

func TestHandleZeroLimitDisablesThrottle(t *testing.T) {
	lim := NewMemoryLimiter(nil)

	// chat_max = 0: threshold zero disables chat throttle (v11 "0 = unlimited").
	p := newTestPlugin(func() Config { c := fullConfig(); c.ChatMax = 0; return c }(), lim)
	for i := 0; i < 5; i++ {
		out, drop, err := p.Handle(testCtx(), hooks.HookSseBeforePublish, map[string]any{
			"event_type": sse.EventTypeChatMessageCreated, "channel": "room:vod:1",
		})
		if err != nil || drop || out != nil {
			t.Fatalf("Handle(chat_max=0, #%d) = (drop=%v, err=%v), want pass through", i, drop, err)
		}
	}

	// chat_window = 0: window zero disables chat throttle too.
	p2 := newTestPlugin(func() Config { c := fullConfig(); c.ChatWindow = 0; return c }(), lim)
	for i := 0; i < 5; i++ {
		_, drop, err := p2.Handle(testCtx(), hooks.HookSseBeforePublish, map[string]any{
			"event_type": sse.EventTypeChatMessageCreated, "channel": "room:vod:1",
		})
		if err != nil || drop {
			t.Fatalf("Handle(chat_window=0, #%d) = (drop=%v, err=%v), want pass through", i, drop, err)
		}
	}
}

func TestHandleWithinThresholdNoDrop(t *testing.T) {
	lim := NewMemoryLimiter(nil)
	p := newTestPlugin(fullConfig(), lim) // chat_max = 30

	for i := 0; i < 3; i++ {
		out, drop, err := p.Handle(testCtx(), hooks.HookSseBeforePublish, map[string]any{
			"event_type": sse.EventTypeChatMessageCreated, "channel": "room:vod:1",
		})
		if err != nil || drop || out != nil {
			t.Fatalf("Handle(within threshold, #%d) = (out=%v, drop=%v, err=%v), want pass through", i, out, drop, err)
		}
	}
}

func TestHandleOverThresholdDrops(t *testing.T) {
	lim := NewMemoryLimiter(nil)
	p := newTestPlugin(func() Config { c := fullConfig(); c.ChatMax = 1; return c }(), lim)

	first, drop, err := p.Handle(testCtx(), hooks.HookSseBeforePublish, map[string]any{
		"event_type": sse.EventTypeChatMessageCreated, "channel": "room:vod:1",
	})
	if err != nil || drop || first != nil {
		t.Fatalf("first event = (out=%v, drop=%v, err=%v), want pass through", first, drop, err)
	}

	second, drop, err := p.Handle(testCtx(), hooks.HookSseBeforePublish, map[string]any{
		"event_type": sse.EventTypeChatMessageCreated, "channel": "room:vod:1",
	})
	if err != nil || !drop || second != nil {
		t.Fatalf("second event = (out=%v, drop=%v, err=%v), want drop (count 2 > max 1)", second, drop, err)
	}
}

func TestHandleDomainIsolation(t *testing.T) {
	lim := NewMemoryLimiter(nil)
	p := newTestPlugin(func() Config {
		c := fullConfig()
		c.ChatMax, c.ChatWindow = 1, 3600
		c.PMMax, c.PMWindow = 1, 3600
		return c
	}(), lim)

	chatChannel := "room:vod:100"
	pmChannel := "user:200"

	// Exhaust the chat domain on chatChannel.
	if _, drop, _ := p.Handle(testCtx(), hooks.HookSseBeforePublish, map[string]any{"event_type": sse.EventTypeChatMessageCreated, "channel": chatChannel}); drop {
		t.Fatal("first chat event unexpectedly dropped")
	}
	if _, drop, _ := p.Handle(testCtx(), hooks.HookSseBeforePublish, map[string]any{"event_type": sse.EventTypeChatMessageCreated, "channel": chatChannel}); !drop {
		t.Fatal("second chat event (over chat_max=1) not dropped")
	}

	// A pm event on its own channel is unaffected by the chat domain's state.
	if _, drop, err := p.Handle(testCtx(), hooks.HookSseBeforePublish, map[string]any{"event_type": sse.EventTypePMReceived, "channel": pmChannel}); err != nil || drop {
		t.Fatalf("pm event dropped/errored despite isolated domain: drop=%v err=%v", drop, err)
	}
}

func TestHandleWindowValueConveyedPerDomain(t *testing.T) {
	spy := &spyLimiter{}
	p := newTestPlugin(func() Config {
		return Config{
			ChatMax: 1000, ChatWindow: 11,
			PMMax: 1000, PMWindow: 22,
			NotifyMax: 1000, NotifyWindow: 33,
		}
	}(), spy)

	chatChannel := "room:vod:300"
	pmChannel := "user:400"
	notifyChannel := "user:500"

	for _, c := range []struct{ event, channel string }{
		{sse.EventTypeChatMessageCreated, chatChannel},
		{sse.EventTypePMReceived, pmChannel},
		{sse.EventTypeNotifyCreated, notifyChannel},
	} {
		if _, drop, err := p.Handle(testCtx(), hooks.HookSseBeforePublish, map[string]any{"event_type": c.event, "channel": c.channel}); err != nil || drop {
			t.Fatalf("Handle(%s) = (drop=%v, err=%v), want pass through", c.event, drop, err)
		}
	}

	byDomain := map[string]spyCall{}
	for _, call := range spy.calls {
		byDomain[call.domain] = call
	}

	want := map[string]spyCall{
		DomainChat:   {domain: DomainChat, identity: chatChannel, window: 11},
		DomainPM:     {domain: DomainPM, identity: pmChannel, window: 22},
		DomainNotify: {domain: DomainNotify, identity: notifyChannel, window: 33},
	}
	if !reflect.DeepEqual(byDomain, want) {
		t.Fatalf("limiter calls = %+v, want %+v", byDomain, want)
	}
}

func TestHandleLimiterErrorPropagates(t *testing.T) {
	p := newTestPlugin(fullConfig(), errLimiter{})
	_, _, err := p.Handle(testCtx(), hooks.HookSseBeforePublish, map[string]any{
		"event_type": sse.EventTypeChatMessageCreated, "channel": "room:vod:1",
	})
	if err == nil {
		t.Fatal("Handle() with failing limiter returned nil error, want error (dispatcher isolates → pass through)")
	}
}

func TestHandleNilLimiterErrors(t *testing.T) {
	p := NewPlugin(nil, nil)
	_, _, err := p.Handle(testCtx(), hooks.HookSseBeforePublish, map[string]any{
		"event_type": sse.EventTypeChatMessageCreated, "channel": "room:vod:1",
	})
	if !errors.Is(err, ErrLimiterNotWired) {
		t.Fatalf("Handle() with nil limiter err = %v, want ErrLimiterNotWired", err)
	}
}

func TestHandleConfigErrorPropagates(t *testing.T) {
	boom := errors.New("config boom")
	p := NewPlugin(NewMemoryLimiter(nil), ConfigFunc(func(context.Context) (Config, error) {
		return Config{}, boom
	}))
	_, _, err := p.Handle(testCtx(), hooks.HookSseBeforePublish, map[string]any{
		"event_type": sse.EventTypeChatMessageCreated, "channel": "room:vod:1",
	})
	if !errors.Is(err, boom) {
		t.Fatalf("Handle() with failing config err = %v, want the config error", err)
	}
}

func TestMemoryLimiterFixedWindowResets(t *testing.T) {
	now := time.Unix(1000, 0)
	lim := NewMemoryLimiter(func() time.Time { return now })

	// window = 10s
	c1, err := lim.IncrementFixedWindow(testCtx(), "d", "i", 10)
	if err != nil || c1 != 1 {
		t.Fatalf("first = (%d, %v), want (1, nil)", c1, err)
	}
	now = now.Add(5 * time.Second)
	c2, err := lim.IncrementFixedWindow(testCtx(), "d", "i", 10)
	if err != nil || c2 != 2 {
		t.Fatalf("second (within window) = (%d, %v), want (2, nil)", c2, err)
	}
	// Cross the fixed-window boundary: start(1000) + 10s <= now.
	now = now.Add(5 * time.Second) // t=1010
	c3, err := lim.IncrementFixedWindow(testCtx(), "d", "i", 10)
	if err != nil || c3 != 1 {
		t.Fatalf("third (after reset) = (%d, %v), want (1, nil)", c3, err)
	}
}

func TestMemoryLimiterDomainsAreSeparateKeys(t *testing.T) {
	lim := NewMemoryLimiter(nil)
	if _, err := lim.IncrementFixedWindow(testCtx(), "d1", "i", 60); err != nil {
		t.Fatal(err)
	}
	c, err := lim.IncrementFixedWindow(testCtx(), "d2", "i", 60)
	if err != nil || c != 1 {
		t.Fatalf("different domain count = (%d, %v), want (1, nil)", c, err)
	}
	if _, err := lim.IncrementFixedWindow(testCtx(), "d1", "other", 60); err != nil {
		t.Fatal(err)
	}
}

type spyCall struct {
	domain   string
	identity string
	window   int
}

type spyLimiter struct {
	calls []spyCall
}

func (s *spyLimiter) IncrementFixedWindow(_ context.Context, domain, identity string, windowSeconds int) (int, error) {
	s.calls = append(s.calls, spyCall{domain: domain, identity: identity, window: windowSeconds})
	return 1, nil
}

type errLimiter struct{}

func (errLimiter) IncrementFixedWindow(context.Context, string, string, int) (int, error) {
	return 0, errors.New("limiter boom")
}
