package hooks

import (
	"context"
	"errors"
	"testing"

	cmshooks "github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/hooks"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/mpt"
)

// fakeResolver is a synthetic Resolver double. It records the vod id it was
// asked to resolve and returns canned rule/unlock facts.
type fakeResolver struct {
	rule      *mpt.Rule
	ruleErr   error
	unlocked  bool
	unlockErr error
	vodID     int64
}

func (f *fakeResolver) ApplicableRule(_ context.Context, vodID int64) (*mpt.Rule, error) {
	f.vodID = vodID
	return f.rule, f.ruleErr
}

func (f *fakeResolver) IsUnlocked(_ context.Context, userID int64, scopeType string, scopeID int64) (bool, error) {
	return f.unlocked, f.unlockErr
}

type stringLogger struct{ lines []string }

func (l *stringLogger) Info(msg string) { l.lines = append(l.lines, msg) }

func detailPayload(vodID any, identity any, ext map[string]any) map[string]any {
	return map[string]any{"id": vodID, "identity": identity, "ext": ext}
}

func TestHandleDetailOutput(t *testing.T) {
	ctx := context.Background()
	rule := &mpt.Rule{ID: 7, ScopeType: mpt.ScopeType, ScopeID: 10, Points: 40, Status: mpt.RuleEnabled}

	t.Run("matched_rule_annotates_points_and_unlocked", func(t *testing.T) {
		res := &fakeResolver{rule: rule, unlocked: true}
		out, drop, err := NewPlugin(res, nil).Handle(ctx, cmshooks.HookVodDetailOutput, detailPayload(int64(100), "u:9", nil))
		if err != nil || drop {
			t.Fatalf("got (err=%v, drop=%v), want (nil, false)", err, drop)
		}
		if res.vodID != 100 {
			t.Fatalf("resolver saw vodID=%d, want 100", res.vodID)
		}
		ext, ok := out["ext"].(map[string]any)
		if !ok {
			t.Fatalf("out has no ext map: %#v", out)
		}
		if ext[KeyMptRequired] != true {
			t.Errorf("ext.mpt_required = %v, want true", ext[KeyMptRequired])
		}
		if ext[KeyMptUnlocked] != true {
			t.Errorf("ext.mpt_unlocked = %v, want true", ext[KeyMptUnlocked])
		}
		if ext[KeyMptRuleID] != int64(7) {
			t.Errorf("ext.mpt_rule_id = %v, want 7", ext[KeyMptRuleID])
		}
		if ext[KeyMptPoints] != int64(40) {
			t.Errorf("ext.mpt_points = %v, want 40", ext[KeyMptPoints])
		}
	})

	t.Run("guest_is_not_unlocked", func(t *testing.T) {
		res := &fakeResolver{rule: rule, unlocked: false}
		out, _, err := NewPlugin(res, nil).Handle(ctx, cmshooks.HookVodDetailOutput, detailPayload(int64(100), "ip:1.2.3.4", nil))
		if err != nil {
			t.Fatal(err)
		}
		ext := out["ext"].(map[string]any)
		if ext[KeyMptRequired] != true || ext[KeyMptUnlocked] != false {
			t.Fatalf("got required=%v unlocked=%v, want required=true unlocked=false", ext[KeyMptRequired], ext[KeyMptUnlocked])
		}
	})

	t.Run("no_rule_no_annotation", func(t *testing.T) {
		res := &fakeResolver{rule: nil}
		out, drop, err := NewPlugin(res, nil).Handle(ctx, cmshooks.HookVodDetailOutput, detailPayload(int64(100), "u:9", nil))
		if err != nil || drop || out != nil {
			t.Fatalf("got (out=%v, drop=%v, err=%v), want (nil, false, nil)", out, drop, err)
		}
	})

	t.Run("non_integer_id_no_annotation", func(t *testing.T) {
		for _, id := range []any{nil, "100", float64(100), 100.5} {
			out, _, err := NewPlugin(&fakeResolver{rule: rule}, nil).Handle(ctx, cmshooks.HookVodDetailOutput, detailPayload(id, "u:9", nil))
			if err != nil || out != nil {
				t.Fatalf("id=%v: got (out=%v, err=%v), want (nil, nil)", id, out, err)
			}
		}
	})

	t.Run("missing_id_no_annotation", func(t *testing.T) {
		out, _, err := NewPlugin(&fakeResolver{rule: rule}, nil).Handle(ctx, cmshooks.HookVodDetailOutput, map[string]any{"identity": "u:9", "ext": map[string]any{}})
		if err != nil || out != nil {
			t.Fatalf("got (out=%v, err=%v), want (nil, nil)", out, err)
		}
	})

	t.Run("resolver_error_propagates_for_dispatcher_isolation", func(t *testing.T) {
		want := errors.New("db down")
		out, _, err := NewPlugin(&fakeResolver{ruleErr: want}, nil).Handle(ctx, cmshooks.HookVodDetailOutput, detailPayload(int64(100), "u:9", nil))
		if !errors.Is(err, want) || out != nil {
			t.Fatalf("got (out=%v, err=%v), want (nil, %v)", out, err, want)
		}
	})

	t.Run("existing_ext_keys_preserved", func(t *testing.T) {
		ext := map[string]any{"other_plugin": "keep"}
		out, _, err := NewPlugin(&fakeResolver{rule: rule, unlocked: true}, nil).Handle(ctx, cmshooks.HookVodDetailOutput, detailPayload(int64(100), "u:9", ext))
		if err != nil {
			t.Fatal(err)
		}
		got := out["ext"].(map[string]any)
		if got["other_plugin"] != "keep" {
			t.Fatalf("existing ext key lost: %#v", got)
		}
		if got[KeyMptPoints] != int64(40) {
			t.Fatalf("mpt_points = %v, want 40", got[KeyMptPoints])
		}
	})
}

func TestHandleOrderAfterPay(t *testing.T) {
	ctx := context.Background()

	t.Run("observes_and_never_blocks", func(t *testing.T) {
		logger := &stringLogger{}
		out, drop, err := NewPlugin(nil, logger).Handle(ctx, cmshooks.HookOrderAfterPay, map[string]any{
			"order_code": "ORD-1", "user_id": int64(9), "points": int64(100),
		})
		if err != nil || drop || out != nil {
			t.Fatalf("got (out=%v, drop=%v, err=%v), want (nil, false, nil)", out, drop, err)
		}
		if len(logger.lines) != 1 {
			t.Fatalf("logger lines = %d, want 1", len(logger.lines))
		}
		want := "mpt.order_after_pay observed: order_code=ORD-1 user_id=9 points=100"
		if logger.lines[0] != want {
			t.Fatalf("log line = %q, want %q", logger.lines[0], want)
		}
	})

	t.Run("missing_fields_format_empty", func(t *testing.T) {
		logger := &stringLogger{}
		_, _, err := NewPlugin(nil, logger).Handle(ctx, cmshooks.HookOrderAfterPay, map[string]any{})
		if err != nil {
			t.Fatal(err)
		}
		if logger.lines[0] != "mpt.order_after_pay observed: order_code= user_id= points=" {
			t.Fatalf("log line = %q", logger.lines[0])
		}
	})

	t.Run("nil_logger_is_noop", func(t *testing.T) {
		out, drop, err := NewPlugin(nil, nil).Handle(ctx, cmshooks.HookOrderAfterPay, map[string]any{"order_code": "X", "user_id": 1, "points": 2})
		if err != nil || drop || out != nil {
			t.Fatalf("got (out=%v, drop=%v, err=%v), want (nil, false, nil)", out, drop, err)
		}
	})
}

func TestHandleUnknownHook(t *testing.T) {
	ctx := context.Background()
	out, drop, err := NewPlugin(&fakeResolver{rule: &mpt.Rule{ID: 1}}, nil).Handle(ctx, cmshooks.HookVodBeforeSave, map[string]any{"id": int64(1)})
	if err != nil || drop || out != nil {
		t.Fatalf("got (out=%v, drop=%v, err=%v), want (nil, false, nil)", out, drop, err)
	}
}

func TestParseUserID(t *testing.T) {
	cases := []struct {
		in   string
		want int64
	}{
		{"u:42", 42},
		{"u:0", 0},
		{"u:", 0},
		{"u:abc", 0},
		{"u:9x", 0},
		{"ip:1.2.3.4", 0},
		{"", 0},
		{"42", 0},
	}
	for _, c := range cases {
		if got := ParseUserID(c.in); got != c.want {
			t.Errorf("ParseUserID(%q) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestAsString(t *testing.T) {
	cases := []struct {
		in   any
		want string
	}{
		{nil, ""},
		{"abc", "abc"},
		{true, "1"},
		{false, ""},
		{int(7), "7"},
		{int64(100), "100"},
		{float64(100), "100"},
		{float64(100.5), "100.5"},
	}
	for _, c := range cases {
		if got := asString(c.in); got != c.want {
			t.Errorf("asString(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestServiceResolver(t *testing.T) {
	ctx := context.Background()
	repo := mpt.NewMemoryRepo()
	repo.SetEnabled(true)
	repo.AddRule(mpt.Rule{ID: 1, ScopeType: mpt.ScopeType, ScopeID: 10, Points: 40, Status: mpt.RuleEnabled})
	repo.AddUnlock(mpt.Unlock{UserID: 9, ScopeType: mpt.ScopeType, ScopeID: 10})
	svc := mpt.New(repo)

	r := &ServiceResolver{
		Service:   svc,
		VodTypeID: func(_ context.Context, vodID int64) (int64, bool, error) { return 10, true, nil },
	}

	t.Run("delegates_through_type_id", func(t *testing.T) {
		rule, err := r.ApplicableRule(ctx, 100)
		if err != nil || rule == nil || rule.ID != 1 {
			t.Fatalf("got (%v, %v), want rule id=1", rule, err)
		}
		unlocked, err := r.IsUnlocked(ctx, 9, mpt.ScopeType, 10)
		if err != nil || !unlocked {
			t.Fatalf("got (%v, %v), want (true, nil)", unlocked, err)
		}
	})

	t.Run("missing_vod_yields_no_rule", func(t *testing.T) {
		missing := &ServiceResolver{
			Service:   svc,
			VodTypeID: func(_ context.Context, vodID int64) (int64, bool, error) { return 0, false, nil },
		}
		rule, err := missing.ApplicableRule(ctx, 999)
		if err != nil || rule != nil {
			t.Fatalf("got (%v, %v), want (nil, nil)", rule, err)
		}
	})

	t.Run("nil_service_is_fail_closed", func(t *testing.T) {
		r := &ServiceResolver{}
		rule, err := r.ApplicableRule(ctx, 100)
		if err != nil || rule != nil {
			t.Fatalf("got (%v, %v), want (nil, nil)", rule, err)
		}
		unlocked, err := r.IsUnlocked(ctx, 9, mpt.ScopeType, 10)
		if err != nil || unlocked {
			t.Fatalf("got (%v, %v), want (false, nil)", unlocked, err)
		}
	})

	t.Run("nil_vod_lookup_is_fail_closed_for_rule", func(t *testing.T) {
		r := &ServiceResolver{Service: svc}
		rule, err := r.ApplicableRule(ctx, 100)
		if err != nil || rule != nil {
			t.Fatalf("got (%v, %v), want (nil, nil)", rule, err)
		}
		// IsUnlocked is not gated on the vod lookup and still delegates.
		unlocked, err := r.IsUnlocked(ctx, 9, mpt.ScopeType, 10)
		if err != nil || !unlocked {
			t.Fatalf("got (%v, %v), want (true, nil)", unlocked, err)
		}
	})

	t.Run("plugin_disabled_yields_no_rule", func(t *testing.T) {
		disabledRepo := mpt.NewMemoryRepo() // plugin disabled by default
		disabledRepo.AddRule(mpt.Rule{ID: 1, ScopeType: mpt.ScopeType, ScopeID: 10, Points: 40, Status: mpt.RuleEnabled})
		r := &ServiceResolver{
			Service:   mpt.New(disabledRepo),
			VodTypeID: func(_ context.Context, vodID int64) (int64, bool, error) { return 10, true, nil },
		}
		rule, err := r.ApplicableRule(ctx, 100)
		if err != nil || rule != nil {
			t.Fatalf("got (%v, %v), want (nil, nil) when plugin disabled", rule, err)
		}
	})
}

// TestDispatcherIntegration drives the real cmshooks.Dispatcher over the plugin
// to prove the two cross-cutting guarantees the task names: a resolver error is
// isolated (no annotation, no error to the caller) and the order.after_pay
// observation never blocks the main flow.
func TestDispatcherIntegration(t *testing.T) {
	ctx := context.Background()

	t.Run("resolver_error_isolated_no_annotation", func(t *testing.T) {
		plugin := NewPlugin(&fakeResolver{ruleErr: errors.New("db down")}, nil)
		d := &cmshooks.Dispatcher{
			Enabled: func() ([]cmshooks.Plugin, error) { return []cmshooks.Plugin{plugin}, nil },
		}
		res, err := d.Filter(ctx, cmshooks.HookVodDetailOutput, detailPayload(int64(100), "u:9", nil))
		if err != nil {
			t.Fatalf("Filter returned error, want isolated: %v", err)
		}
		if len(res.Failures) != 1 || res.Failures[0].Slug != "mpt" {
			t.Fatalf("failures = %+v, want one mpt failure", res.Failures)
		}
		if _, has := extMap(res.Payload["ext"])[KeyMptPoints]; has {
			t.Fatalf("failed listener contributed annotation: %#v", res.Payload)
		}
	})

	t.Run("order_after_pay_does_not_block", func(t *testing.T) {
		plugin := NewPlugin(nil, &stringLogger{})
		d := &cmshooks.Dispatcher{
			Enabled: func() ([]cmshooks.Plugin, error) { return []cmshooks.Plugin{plugin}, nil },
		}
		payload := map[string]any{"order_code": "ORD-1", "user_id": int64(9), "points": int64(100)}
		if err := d.Notify(ctx, cmshooks.HookOrderAfterPay, payload); err != nil {
			t.Fatalf("Notify returned error, want nil: %v", err)
		}
		// Notify discards the result; the payload contract is read-only. The
		// plugin contributed nothing, so the order flow is untouched.
	})

	t.Run("not_enabled_plugin_not_dispatched", func(t *testing.T) {
		// When the plugin is disabled the dispatcher's Enabled callback simply
		// omits it (plugin.status != 2), so no listener runs and no annotation
		// is contributed — the "未启用无标注" contract.
		d := &cmshooks.Dispatcher{
			Enabled: func() ([]cmshooks.Plugin, error) { return nil, nil },
		}
		res, err := d.Filter(ctx, cmshooks.HookVodDetailOutput, detailPayload(int64(100), "u:9", map[string]any{}))
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{KeyMptRequired, KeyMptUnlocked, KeyMptRuleID, KeyMptPoints} {
			if _, has := extMap(res.Payload["ext"])[k]; has {
				t.Fatalf("key %q present when plugin not enabled: %#v", k, res.Payload)
			}
		}
	})
}
