package cachepolicy

import "testing"

func boolPtr(b bool) *bool { return &b }

// TestTTLForDefaultMapping asserts the v11 default and mapping: with an
// unconfigured Config, home/category/detail all resolve to 3600, and the
// unknown page type "map" falls back to the detail TTL.
func TestTTLForDefaultMapping(t *testing.T) {
	p := New(Config{})
	for _, tt := range []struct {
		name string
		page PageType
		want int
	}{
		{"home defaults to ttl_home", PageHome, DefaultTTLSeconds},
		{"category defaults to ttl_category", PageCategory, DefaultTTLSeconds},
		{"detail defaults to ttl_detail", PageDetail, DefaultTTLSeconds},
		{"map falls back to ttl_detail", PageMap, DefaultTTLSeconds},
		{"unknown page type falls back to ttl_detail", PageType("gallery"), DefaultTTLSeconds},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := p.TTLFor(tt.page); got != tt.want {
				t.Fatalf("TTLFor(%q) = %d, want %d", tt.page, got, tt.want)
			}
		})
	}
}

// TestTTLForExplicitMapping asserts each page type reads its own config key.
func TestTTLForExplicitMapping(t *testing.T) {
	p := New(Config{TTLHome: 100, TTLDetail: 200, TTLCategory: 300})
	cases := map[PageType]int{
		PageHome:     100,
		PageDetail:   200,
		PageCategory: 300,
		PageMap:      200, // fallback to detail
	}
	for page, want := range cases {
		if got := p.TTLFor(page); got != want {
			t.Fatalf("TTLFor(%q) = %d, want %d", page, got, want)
		}
	}
}

// TestTTLForClampsToBounds asserts the documented [1, 86400] bounds.
func TestTTLForClampsToBounds(t *testing.T) {
	p := New(Config{TTLHome: -5, TTLDetail: 0, TTLCategory: 1000000})
	if got := p.TTLFor(PageHome); got != MinTTLSeconds {
		t.Fatalf("negative TTLHome clamped to %d, want %d", got, MinTTLSeconds)
	}
	if got := p.TTLFor(PageDetail); got != DefaultTTLSeconds {
		t.Fatalf("zero TTLDetail defaults to %d, want %d", got, DefaultTTLSeconds)
	}
	if got := p.TTLFor(PageCategory); got != MaxTTLSeconds {
		t.Fatalf("oversized TTLCategory clamped to %d, want %d", got, MaxTTLSeconds)
	}
}

// TestTTLForReadWriteCap asserts the 660-second ceiling when read-write
// separation is enabled, and that values already below the ceiling pass
// through unchanged.
func TestTTLForReadWriteCap(t *testing.T) {
	p := New(Config{TTLHome: 3600, TTLDetail: 3600, TTLCategory: 3600, ReadWriteSplit: true})
	if got := p.TTLFor(PageHome); got != ReadWriteCapTTLSeconds {
		t.Fatalf("read-write split caps 3600 to %d, got %d", ReadWriteCapTTLSeconds, got)
	}

	below := New(Config{TTLHome: 60, ReadWriteSplit: true})
	if got := below.TTLFor(PageHome); got != 60 {
		t.Fatalf("TTL below the cap must pass through, got %d", got)
	}

	noSplit := New(Config{TTLHome: 3600})
	if got := noSplit.TTLFor(PageHome); got != 3600 {
		t.Fatalf("without read-write split 3600 must stay 3600, got %d", got)
	}
}

// TestRenderOnlyPreviewBypass asserts the preview bypass: the theme designer
// preview forces a full bypass regardless of login state.
func TestRenderOnlyPreviewBypass(t *testing.T) {
	p := New(Config{})
	if !p.RenderOnly(Request{ThemeDesignPreview: true}) {
		t.Fatal("preview must bypass the cache")
	}
	if !p.RenderOnly(Request{ThemeDesignPreview: true, Authenticated: true}) {
		t.Fatal("preview must bypass the cache even when authenticated")
	}
	if p.RenderOnly(Request{}) {
		t.Fatal("an ordinary guest request must not bypass")
	}
}

// TestRenderOnlyLoginPopedomBypass asserts the login bypass condition 5:
// authenticated + popedom_filter bypasses; the filter alone does nothing.
func TestRenderOnlyLoginPopedomBypass(t *testing.T) {
	p := New(Config{})
	cases := []struct {
		name string
		r    Request
		want bool
	}{
		{"guest no filter", Request{}, false},
		{"guest with filter", Request{PopedomFilter: true}, false},
		{"authenticated no filter", Request{Authenticated: true}, false},
		{"authenticated with filter", Request{Authenticated: true, PopedomFilter: true}, true},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			if got := p.RenderOnly(tt.r); got != tt.want {
				t.Fatalf("RenderOnly(%+v) = %t, want %t", tt.r, got, tt.want)
			}
		})
	}
}

// TestSharedGuestAndDisabled asserts the shared flag for guests and the master
// switch.
func TestSharedGuestAndDisabled(t *testing.T) {
	enabled := New(Config{Enabled: true})
	if !enabled.Shared(Request{}) {
		t.Fatal("enabled + guest must be writable")
	}
	disabled := New(Config{Enabled: false})
	if disabled.Shared(Request{}) {
		t.Fatal("disabled cache must never be writable")
	}
	if disabled.Shared(Request{Authenticated: true}) {
		t.Fatal("disabled cache must never be writable for authenticated requests")
	}
}

// TestSharedAuthenticatedDefault asserts the safety baseline: with the default
// disable_for_authenticated=true, authenticated requests never write, and an
// explicit opt-out (false) re-enables writing.
func TestSharedAuthenticatedDefault(t *testing.T) {
	// Default (nil) resolves to disable=true.
	p := New(Config{Enabled: true})
	if p.Shared(Request{Authenticated: true}) {
		t.Fatal("default disable_for_authenticated must block authenticated writes")
	}

	explicitTrue := New(Config{Enabled: true, DisableForAuthenticated: boolPtr(true)})
	if explicitTrue.Shared(Request{Authenticated: true}) {
		t.Fatal("explicit disable_for_authenticated=true must block authenticated writes")
	}

	optOut := New(Config{Enabled: true, DisableForAuthenticated: boolPtr(false)})
	if !optOut.Shared(Request{Authenticated: true}) {
		t.Fatal("explicit disable_for_authenticated=false must allow authenticated writes")
	}
}
