package hooks

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func ctx() context.Context { return context.Background() }

// fakePlugin is a synthetic listener for tests. Calls counts Handle
// invocations so dispatch order and short-circuiting can be asserted.
type fakePlugin struct {
	slug  string
	hooks []string
	fn    func(ctx context.Context, hook string, payload map[string]any) (map[string]any, bool, error)
	calls int
}

func (f *fakePlugin) Slug() string    { return f.slug }
func (f *fakePlugin) Hooks() []string { return f.hooks }
func (f *fakePlugin) Handle(ctx context.Context, hook string, payload map[string]any) (map[string]any, bool, error) {
	f.calls++
	if f.fn == nil {
		return nil, false, nil
	}
	return f.fn(ctx, hook, payload)
}

// recordingLogger captures log lines for assertions.
type recordingLogger struct {
	errors []string
	warns  []string
}

func (l *recordingLogger) Error(msg string) { l.errors = append(l.errors, msg) }
func (l *recordingLogger) Warn(msg string)  { l.warns = append(l.warns, msg) }

type metricObs struct {
	hook string
	slug string
	d    time.Duration
}

type recordingMetrics struct{ obs []metricObs }

func (m *recordingMetrics) ObserveHookDuration(hook, slug string, d time.Duration) {
	m.obs = append(m.obs, metricObs{hook: hook, slug: slug, d: d})
}

// fakeClock is a controllable time source for budget tests.
type fakeClock struct{ t time.Time }

func (c *fakeClock) Now() time.Time          { return c.t }
func (c *fakeClock) Advance(d time.Duration) { c.t = c.t.Add(d) }

func TestHookPoints(t *testing.T) {
	got := HookPoints()
	want := []string{
		HookAdminLoginPageData,
		HookVodBeforeSave,
		HookVodAfterSave,
		HookVodDetailOutput,
		HookUserAfterRegister,
		HookOrderAfterPay,
		HookSseBeforePublish,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("HookPoints() = %v, want %v", got, want)
	}
	if len(got) != 7 {
		t.Fatalf("HookPoints() has %d entries, want 7", len(got))
	}

	// The returned slice must be a copy, not the source of truth.
	got[0] = "mutated"
	if HookPoints()[0] != HookAdminLoginPageData {
		t.Fatal("HookPoints() returned the internal slice")
	}
}

func TestIsKnownAndBlocking(t *testing.T) {
	for _, h := range HookPoints() {
		if !IsKnown(h) {
			t.Fatalf("IsKnown(%q) = false, want true", h)
		}
		if IsBlocking(h) {
			t.Fatalf("IsBlocking(%q) = true, want false (all seven are non-blocking)", h)
		}
	}
	for _, h := range []string{"", "vod.before", "unknown.hook", "admin.login_page.data "} {
		if IsKnown(h) {
			t.Fatalf("IsKnown(%q) = true, want false", h)
		}
	}
}

func TestAssertKnown(t *testing.T) {
	t.Run("known hooks pass", func(t *testing.T) {
		if err := AssertKnown([]string{HookVodBeforeSave, HookSseBeforePublish}); err != nil {
			t.Fatalf("AssertKnown() = %v, want nil", err)
		}
	})

	t.Run("empty and nil pass", func(t *testing.T) {
		if err := AssertKnown(nil); err != nil {
			t.Fatalf("AssertKnown(nil) = %v, want nil", err)
		}
		if err := AssertKnown([]string{}); err != nil {
			t.Fatalf("AssertKnown(empty) = %v, want nil", err)
		}
	})

	t.Run("duplicate known hooks pass", func(t *testing.T) {
		if err := AssertKnown([]string{HookVodAfterSave, HookVodAfterSave}); err != nil {
			t.Fatalf("AssertKnown() = %v, want nil", err)
		}
	})

	t.Run("first unknown hook reported with code", func(t *testing.T) {
		err := AssertKnown([]string{HookVodBeforeSave, "no.such.hook", "also.unknown"})
		if err == nil {
			t.Fatal("AssertKnown() = nil, want unknown hook error")
		}
		if code := UnknownHookCode(err); code != CodeUnknownHook {
			t.Fatalf("UnknownHookCode() = %q, want %q", code, CodeUnknownHook)
		}
		var ue *UnknownHookError
		if !errors.As(err, &ue) {
			t.Fatalf("error is not *UnknownHookError: %T", err)
		}
		if ue.Hook != "no.such.hook" {
			t.Fatalf("UnknownHookError.Hook = %q, want %q (first unknown in input order)", ue.Hook, "no.such.hook")
		}
	})

	t.Run("unknown hook code on unrelated error is empty", func(t *testing.T) {
		if code := UnknownHookCode(errors.New("other")); code != "" {
			t.Fatalf("UnknownHookCode() = %q, want empty", code)
		}
	})
}

func TestFilterUnknownHook(t *testing.T) {
	d := &Dispatcher{}
	if _, err := d.Filter(ctx(), "no.such.hook", nil); !errors.Is(err, ErrUnknownHookPoint) {
		t.Fatalf("Filter() err = %v, want ErrUnknownHookPoint", err)
	}
	if err := d.Notify(ctx(), "no.such.hook", nil); !errors.Is(err, ErrUnknownHookPoint) {
		t.Fatalf("Notify() err = %v, want ErrUnknownHookPoint", err)
	}
}

func TestFilterMergeOrder(t *testing.T) {
	d := &Dispatcher{Enabled: func() ([]Plugin, error) {
		return []Plugin{
			&fakePlugin{slug: "a", hooks: []string{HookVodBeforeSave}, fn: func(_ context.Context, _ string, _ map[string]any) (map[string]any, bool, error) {
				return map[string]any{"key": "from-a", "only-a": true}, false, nil
			}},
			&fakePlugin{slug: "b", hooks: []string{HookVodBeforeSave}, fn: func(_ context.Context, _ string, _ map[string]any) (map[string]any, bool, error) {
				return map[string]any{"key": "from-b"}, false, nil
			}},
		}, nil
	}}

	input := map[string]any{"key": "original", "seed": 1}
	res, err := d.Filter(ctx(), HookVodBeforeSave, input)
	if err != nil {
		t.Fatal(err)
	}
	if res.Dropped {
		t.Fatal("Dropped = true, want false")
	}
	want := map[string]any{"key": "from-b", "only-a": true, "seed": 1}
	if !reflect.DeepEqual(res.Payload, want) {
		t.Fatalf("Payload = %v, want %v", res.Payload, want)
	}
	// The input payload must not be mutated.
	if !reflect.DeepEqual(input, map[string]any{"key": "original", "seed": 1}) {
		t.Fatalf("input payload was mutated: %v", input)
	}
}

func TestFilterOnlyMatchingListeners(t *testing.T) {
	var called []string
	d := &Dispatcher{Enabled: func() ([]Plugin, error) {
		return []Plugin{
			&fakePlugin{slug: "match", hooks: []string{HookVodBeforeSave}, fn: func(_ context.Context, _ string, _ map[string]any) (map[string]any, bool, error) {
				called = append(called, "match")
				return nil, false, nil
			}},
			&fakePlugin{slug: "other", hooks: []string{HookVodAfterSave}, fn: func(_ context.Context, _ string, _ map[string]any) (map[string]any, bool, error) {
				called = append(called, "other")
				return nil, false, nil
			}},
		}, nil
	}}

	if _, err := d.Filter(ctx(), HookVodBeforeSave, nil); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(called, []string{"match"}) {
		t.Fatalf("called = %v, want only the matching listener", called)
	}
}

func TestFilterDropShortCircuits(t *testing.T) {
	second := &fakePlugin{slug: "second", hooks: []string{HookSseBeforePublish}}
	d := &Dispatcher{Enabled: func() ([]Plugin, error) {
		return []Plugin{
			&fakePlugin{slug: "first", hooks: []string{HookSseBeforePublish}, fn: func(_ context.Context, _ string, _ map[string]any) (map[string]any, bool, error) {
				return map[string]any{"ignored": true}, true, nil
			}},
			second,
		}, nil
	}}

	res, err := d.Filter(ctx(), HookSseBeforePublish, map[string]any{"x": 1})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Dropped {
		t.Fatal("Dropped = false, want true")
	}
	if res.Payload != nil {
		t.Fatalf("Payload = %v, want nil after drop", res.Payload)
	}
	if second.calls != 0 {
		t.Fatalf("second listener called %d times, want 0 (drop short-circuits)", second.calls)
	}
}

func TestFilterFailureIsolation(t *testing.T) {
	boom := errors.New("boom")
	log := &recordingLogger{}
	metrics := &recordingMetrics{}
	d := &Dispatcher{
		Log:     log,
		Metrics: metrics,
		Enabled: func() ([]Plugin, error) {
			return []Plugin{
				&fakePlugin{slug: "bad", hooks: []string{HookVodBeforeSave}, fn: func(_ context.Context, _ string, _ map[string]any) (map[string]any, bool, error) {
					return nil, false, boom
				}},
				&fakePlugin{slug: "good", hooks: []string{HookVodBeforeSave}, fn: func(_ context.Context, _ string, _ map[string]any) (map[string]any, bool, error) {
					return map[string]any{"from-good": true}, false, nil
				}},
			}, nil
		},
	}

	res, err := d.Filter(ctx(), HookVodBeforeSave, map[string]any{"seed": 1})
	if err != nil {
		t.Fatalf("Filter() err = %v, want nil (failure is isolated)", err)
	}
	if res.Dropped {
		t.Fatal("Dropped = true, want false")
	}
	if res.Payload["from-good"] != true || res.Payload["seed"] != 1 {
		t.Fatalf("Payload = %v, want the good listener's contribution merged", res.Payload)
	}
	if len(res.Failures) != 1 || res.Failures[0].Slug != "bad" || !errors.Is(res.Failures[0].Err, boom) {
		t.Fatalf("Failures = %+v, want one isolated failure for bad", res.Failures)
	}
	if len(log.errors) != 1 || !strings.Contains(log.errors[0], "bad") || !strings.Contains(log.errors[0], "boom") {
		t.Fatalf("log.errors = %v, want one isolated-failure line naming bad and boom", log.errors)
	}
	if len(metrics.obs) != 2 {
		t.Fatalf("metrics.obs = %v, want one observation per invocation (including the failed one)", metrics.obs)
	}
}

func TestFilterPanicIsolation(t *testing.T) {
	log := &recordingLogger{}
	d := &Dispatcher{
		Log: log,
		Enabled: func() ([]Plugin, error) {
			return []Plugin{
				&fakePlugin{slug: "panicky", hooks: []string{HookVodBeforeSave}, fn: func(_ context.Context, _ string, _ map[string]any) (map[string]any, bool, error) {
					panic("kaboom")
				}},
				&fakePlugin{slug: "after", hooks: []string{HookVodBeforeSave}, fn: func(_ context.Context, _ string, _ map[string]any) (map[string]any, bool, error) {
					return map[string]any{"after": true}, false, nil
				}},
			}, nil
		},
	}

	res, err := d.Filter(ctx(), HookVodBeforeSave, nil)
	if err != nil {
		t.Fatalf("Filter() err = %v, want nil (panic is isolated)", err)
	}
	if res.Payload["after"] != true {
		t.Fatalf("Payload = %v, want the later listener's contribution", res.Payload)
	}
	if len(res.Failures) != 1 || res.Failures[0].Slug != "panicky" || !strings.Contains(res.Failures[0].Err.Error(), "kaboom") {
		t.Fatalf("Failures = %+v, want one isolated panic failure", res.Failures)
	}
	if len(log.errors) != 1 {
		t.Fatalf("log.errors = %v, want one isolated-failure line", log.errors)
	}
}

func TestFilterBudgetSkipsRemaining(t *testing.T) {
	clk := &fakeClock{t: time.Unix(0, 0)}
	log := &recordingLogger{}
	third := &fakePlugin{slug: "third", hooks: []string{HookVodBeforeSave}}
	d := &Dispatcher{
		Now: clk.Now,
		Log: log,
		Enabled: func() ([]Plugin, error) {
			return []Plugin{
				&fakePlugin{slug: "first", hooks: []string{HookVodBeforeSave}, fn: func(_ context.Context, _ string, _ map[string]any) (map[string]any, bool, error) {
					clk.Advance(300 * time.Millisecond)
					return nil, false, nil
				}},
				&fakePlugin{slug: "second", hooks: []string{HookVodBeforeSave}, fn: func(_ context.Context, _ string, _ map[string]any) (map[string]any, bool, error) {
					clk.Advance(250 * time.Millisecond) // cumulative 550ms > 500ms
					return nil, false, nil
				}},
				third,
			}, nil
		},
	}

	res, err := d.Filter(ctx(), HookVodBeforeSave, nil)
	if err != nil {
		t.Fatal(err)
	}
	if third.calls != 0 {
		t.Fatalf("third listener called %d times, want 0 (budget exhausted)", third.calls)
	}
	if !reflect.DeepEqual(res.Skipped, []string{"third"}) {
		t.Fatalf("Skipped = %v, want [third]", res.Skipped)
	}
	if res.Elapsed != 550*time.Millisecond {
		t.Fatalf("Elapsed = %v, want 550ms", res.Elapsed)
	}
	if len(log.warns) != 1 || !strings.Contains(log.warns[0], "third") || !strings.Contains(log.warns[0], "budget exceeded") {
		t.Fatalf("log.warns = %v, want one budget warning naming third", log.warns)
	}
}

func TestFilterBudgetNotExhaustedCallsAll(t *testing.T) {
	clk := &fakeClock{t: time.Unix(0, 0)}
	var called []string
	d := &Dispatcher{
		Now: clk.Now,
		Enabled: func() ([]Plugin, error) {
			return []Plugin{
				&fakePlugin{slug: "first", hooks: []string{HookVodBeforeSave}, fn: func(_ context.Context, _ string, _ map[string]any) (map[string]any, bool, error) {
					called = append(called, "first")
					clk.Advance(200 * time.Millisecond)
					return nil, false, nil
				}},
				&fakePlugin{slug: "second", hooks: []string{HookVodBeforeSave}, fn: func(_ context.Context, _ string, _ map[string]any) (map[string]any, bool, error) {
					called = append(called, "second")
					clk.Advance(299 * time.Millisecond) // cumulative 499ms < 500ms
					return nil, false, nil
				}},
			}, nil
		},
	}

	res, err := d.Filter(ctx(), HookVodBeforeSave, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(called, []string{"first", "second"}) {
		t.Fatalf("called = %v, want both listeners", called)
	}
	if len(res.Skipped) != 0 {
		t.Fatalf("Skipped = %v, want none", res.Skipped)
	}
}

func TestFilterBlockingRethrow(t *testing.T) {
	// The seven shipped hooks are all non-blocking; this test temporarily marks
	// one as blocking to exercise the rethrow path the mechanism must keep for
	// future blocking hooks (v11 BLOCKING_HOOK_POINTS).
	blockingHookPoints[HookVodBeforeSave] = struct{}{}
	defer delete(blockingHookPoints, HookVodBeforeSave)

	boom := errors.New("blocking boom")
	d := &Dispatcher{Enabled: func() ([]Plugin, error) {
		return []Plugin{
			&fakePlugin{slug: "bad", hooks: []string{HookVodBeforeSave}, fn: func(_ context.Context, _ string, _ map[string]any) (map[string]any, bool, error) {
				return nil, false, boom
			}},
		}, nil
	}}

	_, err := d.Filter(ctx(), HookVodBeforeSave, nil)
	if !errors.Is(err, boom) {
		t.Fatalf("Filter() err = %v, want the blocking error to propagate", err)
	}
}

func TestFilterEnabledErrorPropagates(t *testing.T) {
	upstream := errors.New("db down")
	d := &Dispatcher{Enabled: func() ([]Plugin, error) { return nil, upstream }}
	if _, err := d.Filter(ctx(), HookVodBeforeSave, nil); !errors.Is(err, upstream) {
		t.Fatalf("Filter() err = %v, want the Enabled() error", err)
	}
}

func TestFilterNoListeners(t *testing.T) {
	var d Dispatcher // Enabled nil
	res, err := d.Filter(ctx(), HookVodBeforeSave, map[string]any{"a": 1})
	if err != nil {
		t.Fatal(err)
	}
	if res.Dropped {
		t.Fatal("Dropped = true, want false")
	}
	if !reflect.DeepEqual(res.Payload, map[string]any{"a": 1}) {
		t.Fatalf("Payload = %v, want a shallow copy of input", res.Payload)
	}
}

func TestNotifyIgnoresResult(t *testing.T) {
	log := &recordingLogger{}
	var called []string
	d := &Dispatcher{
		Log: log,
		Enabled: func() ([]Plugin, error) {
			return []Plugin{
				&fakePlugin{slug: "bad", hooks: []string{HookVodAfterSave}, fn: func(_ context.Context, _ string, _ map[string]any) (map[string]any, bool, error) {
					called = append(called, "bad")
					return nil, false, errors.New("isolated")
				}},
				&fakePlugin{slug: "drop", hooks: []string{HookVodAfterSave}, fn: func(_ context.Context, _ string, _ map[string]any) (map[string]any, bool, error) {
					called = append(called, "drop")
					return nil, true, nil
				}},
				&fakePlugin{slug: "after-drop", hooks: []string{HookVodAfterSave}, fn: func(_ context.Context, _ string, _ map[string]any) (map[string]any, bool, error) {
					called = append(called, "after-drop")
					return nil, false, nil
				}},
			}, nil
		},
	}

	if err := d.Notify(ctx(), HookVodAfterSave, nil); err != nil {
		t.Fatalf("Notify() err = %v, want nil (isolated failure)", err)
	}
	// The isolated failure does not surface; the drop still short-circuits the
	// remaining listener, exactly like Filter.
	if !reflect.DeepEqual(called, []string{"bad", "drop"}) {
		t.Fatalf("called = %v, want [bad drop]", called)
	}
	if len(log.errors) != 1 {
		t.Fatalf("log.errors = %v, want one isolated-failure line", log.errors)
	}
}
