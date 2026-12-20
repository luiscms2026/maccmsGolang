package staticbuild

import (
	"context"
	"testing"
)

// intPtr is a tiny --limit pointer helper.
func intPtr(v int) *int { return &v }

// newCommandHarness builds a Command over synthetic providers with the given
// static config and content.
func newCommandHarness(cfg StaticConfig, content *fakeContent) (*Command, *memStore) {
	store := newMemStore()
	cmd := NewCommand(defaultURLRule(), &fakeDomains{mainDomain: "main.example"},
		content, &fakeMeta{domain: "https://main.example"}, store, &fixedConfig{cfg: cfg})
	return cmd, store
}

func TestRunInvalidScope(t *testing.T) {
	cmd, _ := newCommandHarness(StaticConfig{Enabled: true}, &fakeContent{})
	for _, bad := range []string{"", "all", "Vod", "HOME", "typo"} {
		if _, err := cmd.Run(context.Background(), bad, nil); err == nil {
			t.Fatalf("Run(scope=%q) err = nil, want --scope error", bad)
		}
	}
}

func TestRunLimitZeroNegative(t *testing.T) {
	cmd, store := newCommandHarness(StaticConfig{Enabled: true}, &fakeContent{vods: []VodRow{{ID: 1}}})
	for _, bad := range []int{0, -1} {
		if _, err := cmd.Run(context.Background(), ScopeVod, intPtr(bad)); err == nil {
			t.Fatalf("Run(--limit=%d) err = nil, want --limit error", bad)
		}
	}
	if len(store.objects) != 0 {
		t.Fatalf("limit<1 wrote %d objects, want 0", len(store.objects))
	}
}

func TestRunResolvesDefaultLimitFromConfig(t *testing.T) {
	cmd, store := newCommandHarness(StaticConfig{Enabled: true, DefaultLimitVod: 2}, &fakeContent{
		vods: []VodRow{{ID: 1}, {ID: 2}, {ID: 3}},
	})
	out, err := cmd.Run(context.Background(), ScopeVod, nil)
	if err != nil {
		t.Fatalf("Run(nil limit) err = %v", err)
	}
	if want := "scope=vod domain=main.example generated=2 limit=2 interrupted=no"; out != want {
		t.Fatalf("Run output = %q, want %q", out, want)
	}
	if _, ok := store.objects["static/main.example/vod/3.json"]; ok {
		t.Fatal("vod/3.json written despite default_limit_vod=2")
	}
}

func TestRunHomeIgnoresExplicitLimit(t *testing.T) {
	// v11: scope=home is always 1, ignoring an explicit --limit.
	cmd, store := newCommandHarness(StaticConfig{Enabled: true}, &fakeContent{})
	out, err := cmd.Run(context.Background(), ScopeHome, intPtr(99))
	if err != nil {
		t.Fatalf("Run(home, limit=99) err = %v", err)
	}
	if want := "scope=home domain=main.example generated=1 limit=1 interrupted=no"; out != want {
		t.Fatalf("Run output = %q, want %q", out, want)
	}
	if _, ok := store.objects["static/main.example/home/index.json"]; !ok {
		t.Fatal("home artifact not written")
	}
}

func TestRunDisabledFailsClosed(t *testing.T) {
	cmd, store := newCommandHarness(StaticConfig{Enabled: false}, &fakeContent{vods: []VodRow{{ID: 1}}})
	if _, err := cmd.Run(context.Background(), ScopeVod, nil); err == nil {
		t.Fatal("Run(disabled) err = nil, want disabled error")
	}
	if len(store.objects) != 0 {
		t.Fatalf("disabled Run wrote %d objects, want 0", len(store.objects))
	}
}

func TestRunNoDomainSkips(t *testing.T) {
	store := newMemStore()
	cmd := NewCommand(defaultURLRule(), &fakeDomains{mainDomain: ""}, &fakeContent{}, &fakeMeta{}, store, &fixedConfig{cfg: StaticConfig{Enabled: true}})
	out, err := cmd.Run(context.Background(), ScopeVod, intPtr(10))
	if err != nil {
		t.Fatalf("Run(no domain) err = %v, want nil (exit-0 skip)", err)
	}
	if out != "未生成任何产物：no_domain" {
		t.Fatalf("Run output = %q, want skip message", out)
	}
}

func TestRunMissingDepsFailsClosed(t *testing.T) {
	cfg := &fixedConfig{cfg: StaticConfig{Enabled: true}}
	if _, err := NewCommand(nil, nil, nil, nil, nil, nil).Run(context.Background(), ScopeVod, nil); err == nil {
		t.Fatal("Run(nil deps) err = nil, want ErrNotWired")
	}
	_ = cfg
}

func TestRunOutputOnSuccess(t *testing.T) {
	cmd, _ := newCommandHarness(StaticConfig{Enabled: true}, &fakeContent{vods: []VodRow{{ID: 1}, {ID: 2}}})
	out, err := cmd.Run(context.Background(), ScopeVod, intPtr(2))
	if err != nil {
		t.Fatalf("Run err = %v", err)
	}
	if want := "scope=vod domain=main.example generated=2 limit=2 interrupted=no"; out != want {
		t.Fatalf("Run output = %q, want %q", out, want)
	}
}

func TestParseArgs(t *testing.T) {
	t.Run("scope_only", func(t *testing.T) {
		scope, limit, err := ParseArgs([]string{"--scope=vod"})
		if err != nil || scope != "vod" || limit != nil {
			t.Fatalf("ParseArgs(--scope=vod) = %q/%v/%v, want vod/nil/nil", scope, limit, err)
		}
	})
	t.Run("scope_and_limit", func(t *testing.T) {
		scope, limit, err := ParseArgs([]string{"--scope=vod", "--limit=5"})
		if err != nil || scope != "vod" || limit == nil || *limit != 5 {
			t.Fatalf("ParseArgs(--scope=vod --limit=5) = %q/%v/%v", scope, limit, err)
		}
	})
	t.Run("missing_scope", func(t *testing.T) {
		if _, _, err := ParseArgs([]string{"--limit=5"}); err == nil {
			t.Fatal("ParseArgs(--limit=5) err = nil, want missing-scope error")
		}
	})
	t.Run("scope_missing_value", func(t *testing.T) {
		if _, _, err := ParseArgs([]string{"--scope"}); err == nil {
			t.Fatal("ParseArgs(--scope) err = nil, want missing-value error")
		}
	})
	t.Run("limit_non_integer", func(t *testing.T) {
		if _, _, err := ParseArgs([]string{"--scope=vod", "--limit=abc"}); err == nil {
			t.Fatal("ParseArgs(--limit=abc) err = nil, want integer parse error")
		}
	})
	t.Run("unknown_arg", func(t *testing.T) {
		if _, _, err := ParseArgs([]string{"--scope=vod", "--bogus"}); err == nil {
			t.Fatal("ParseArgs(--bogus) err = nil, want unknown-argument error")
		}
	})
}
