// Package t37 is the wave-6 cross-package integration test for the read-only
// module server/service/cmsplugin/lulutheme (07 plugin domain, the live-nav
// switch slice). It treats lulutheme as a black box — only its exported API is
// used — and wires it to the real server/service/live/visibility module (13
// live domain), which owns the /live and /live/:id route reachability.
//
// The cross-module invariant under test is the issue #2322 separation: the
// lulutheme live_enabled switch gates ONLY the theme navigation's 直播 entry
// (LiveNav.Show), never the live routes. /live and /live/:id are core routes
// owned by the 13 domain, not lulutheme plugin routes, so direct access and
// already-shared/indexed links must stay reachable even when the nav entry is
// hidden. Across the package boundary this slice asserts:
//
//   - the nav decision (Show, Route) comes solely from lulutheme, and Route is
//     always "/live" — the list-page target the nav entry links to;
//   - the detail reachability (/live/:id) comes solely from the 13-domain
//     visibility rule (live.status=1), and is bit-for-bit independent of the
//     nav switch value;
//   - a published (status=1) channel stays directly reachable when the switch
//     is off (issues.md D13 acceptance: 导航开关关闭仍可直达已发布频道), while an
//     off-shelf or missing channel still 404s under the very same switch value.
//
// This deliberately does NOT re-test the white-box behaviors already covered by
// lulutheme/live_test.go (the coercion table, LiveNavFor separation on its own,
// the constants) or by live/visibility's own tests. It only asserts what an
// outside module observes across the boundary.
package t37

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/lulutheme"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/visibility"
)

// ——— composition fixture: the SSR/template consumer wire —————————————————

// renderer composes the two read-only modules the way the SSR template layer
// will: the nav-entry decision is delegated to lulutheme, and the detail-page
// reachability is delegated to the 13-domain visibility service. It owns no
// rule of its own — it is the thin cross-module wiring the integration test
// observes, nothing more.
type renderer struct {
	live *visibility.Service
}

// newRenderer seeds the 13-domain visibility store with synthetic live
// channels (id → live.status). Only synthetic ids/statuses are used; there is
// no database, cache or network.
func newRenderer(seed map[uint32]visibility.Status) *renderer {
	return &renderer{live: visibility.New(visibility.NewMemoryStore(seed))}
}

// navEntry returns the lulu theme nav decision for the raw live_enabled config
// value. Show is the nav-entry visibility; Route is the entry's target path.
func (r *renderer) navEntry(raw any) lulutheme.LiveNav {
	return lulutheme.LiveNavFor(raw)
}

// resolveDetail returns the reachability of the direct-access detail page
// /live/:id: (status, nil) when the channel is published and reachable, or
// visibility.ErrNotFound when it is missing or off-shelf — exactly the 404 the
// live detail/hit endpoints return regardless of the theme nav switch.
func (r *renderer) resolveDetail(ctx context.Context, id uint32) (visibility.Status, error) {
	return r.live.Resolve(ctx, id)
}

// detailURL composes the direct-access detail URL from the nav entry's Route
// (the /live list prefix) and a channel id, mirroring how a shared/indexed
// /live/:id link is formed. It is the string the separation invariant protects:
// even when the nav entry is hidden, this URL must keep resolving.
func detailURL(nav lulutheme.LiveNav, id uint32) string {
	return fmt.Sprintf("%s/%d", nav.Route, id)
}

// ——— 跨模块不变量：导航开关与直达路由正交 ————————————————————————————————

// TestLiveNavSwitchIndependentOfLiveVisibility drives the full switch×channel
// matrix and asserts the cross-module independence contract:
//
//   - the nav decision (Show, Route) is produced by lulutheme and Route is
//     always "/live";
//   - the detail reachability is produced by the 13-domain visibility rule and
//     is identical for every switch value: a published channel (status=1)
//     resolves, an off-shelf channel 404s, whether the nav entry is shown or
//     hidden.
func TestLiveNavSwitchIndependentOfLiveVisibility(t *testing.T) {
	ctx := context.Background()
	r := newRenderer(map[uint32]visibility.Status{
		1: visibility.StatusEnabled,  // 已发布
		2: visibility.StatusDisabled, // 停用
		3: visibility.StatusEnabled,  // 已发布（cate_id=0 无分类也应可见）
		4: visibility.StatusDisabled, // 停用（有分类但停用仍不可见）
	})

	// Switch raw values in both directions, covering v11 liveEnabled coercion
	// at the integration boundary (missing→show, true/1/"1"→show, false/0/"0"
	// →hide).
	navCases := []struct {
		raw  any
		show bool
	}{
		{nil, true},
		{true, true},
		{int(1), true},
		{"1", true},
		{false, false},
		{int(0), false},
		{"0", false},
	}

	// Detail reachability is fixed by the 13-domain rule (live.status=1 only).
	detailCases := []struct {
		id        uint32
		status    visibility.Status
		reachable bool
	}{
		{1, visibility.StatusEnabled, true},
		{2, visibility.StatusDisabled, false},
		{3, visibility.StatusEnabled, true},
		{4, visibility.StatusDisabled, false},
		{999, 0, false}, // 不存在与停用同 404，不可区分
	}

	for _, nc := range navCases {
		for _, dc := range detailCases {
			name := fmt.Sprintf("switch=%v/channel=%d", nc.raw, dc.id)
			t.Run(name, func(t *testing.T) {
				nav := r.navEntry(nc.raw)
				if nav.Show != nc.show {
					t.Fatalf("nav.Show = %v, want %v (raw %#v)", nav.Show, nc.show, nc.raw)
				}
				if nav.Route != "/live" {
					t.Fatalf("nav.Route = %q, want %q (raw %#v)", nav.Route, "/live", nc.raw)
				}

				status, err := r.resolveDetail(ctx, dc.id)
				if dc.reachable {
					if err != nil {
						t.Fatalf("resolveDetail(%d) err = %v, want nil (switch %#v)", dc.id, err, nc.raw)
					}
					if status != dc.status {
						t.Fatalf("resolveDetail(%d) status = %v, want %v (switch %#v)", dc.id, status, dc.status, nc.raw)
					}
					return
				}
				if !errors.Is(err, visibility.ErrNotFound) {
					t.Fatalf("resolveDetail(%d) err = %v, want ErrNotFound (switch %#v)", dc.id, err, nc.raw)
				}
				if code := visibility.Code(err); code != visibility.CodeNotFound {
					t.Fatalf("resolveDetail(%d) code = %q, want %q (switch %#v)", dc.id, code, visibility.CodeNotFound, nc.raw)
				}
			})
		}
	}
}

// ——— 验收：导航开关关闭仍可直达已发布频道 ————————————————————————————————

// TestDirectAccessSurvivesNavHidden pins the issues.md D13 acceptance item
// 导航开关关闭仍可直达已发布频道. With the switch off the nav entry is hidden
// (Show=false), yet:
//
//   - the nav Route remains "/live" and the composed detail URL is "/live/7";
//   - the published channel 7 still resolves (direct access works);
//   - the off-shelf channel 8 still 404s (the switch never leaks visibility).
//
// It also proves the hidden state is observationally equivalent to the shown
// state for the live routes: the reachability of 7 and 8 is identical under
// both switch values.
func TestDirectAccessSurvivesNavHidden(t *testing.T) {
	ctx := context.Background()
	r := newRenderer(map[uint32]visibility.Status{
		7: visibility.StatusEnabled,  // 已发布
		8: visibility.StatusDisabled, // 停用
	})

	// 开关关闭：导航入口隐藏，但直达路由仍在。
	hidden := r.navEntry(false)
	if hidden.Show {
		t.Fatalf("nav.Show = true, want false (switch off)")
	}
	if hidden.Route != "/live" {
		t.Fatalf("nav.Route = %q, want %q (switch off keeps the list route)", hidden.Route, "/live")
	}
	if got := detailURL(hidden, 7); got != "/live/7" {
		t.Fatalf("detailURL(hidden,7) = %q, want %q", got, "/live/7")
	}

	// 已发布频道 7：开关关闭仍可直达。
	status, err := r.resolveDetail(ctx, 7)
	if err != nil || status != visibility.StatusEnabled {
		t.Fatalf("resolveDetail(7) = (%v, %v), want (StatusEnabled, nil) — 开关关闭仍可直达已发布频道", status, err)
	}

	// 停用频道 8：开关关闭仍 404（开关不把隐藏频道变成可见）。
	if _, err := r.resolveDetail(ctx, 8); !errors.Is(err, visibility.ErrNotFound) {
		t.Fatalf("resolveDetail(8) err = %v, want ErrNotFound — 开关不改变可见性", err)
	}

	// 开关打开：直达路由的可达性完全一致（导航开关与路由正交）。
	shown := r.navEntry(true)
	if !shown.Show || shown.Route != "/live" {
		t.Fatalf("nav = %+v, want {Show:true Route:%q} (switch on)", shown, "/live")
	}
	if s7, err := r.resolveDetail(ctx, 7); err != nil || s7 != visibility.StatusEnabled {
		t.Fatalf("resolveDetail(7) switch-on = (%v, %v), want (StatusEnabled, nil)", s7, err)
	}
	if _, err := r.resolveDetail(ctx, 8); !errors.Is(err, visibility.ErrNotFound) {
		t.Fatalf("resolveDetail(8) switch-on err = %v, want ErrNotFound", err)
	}
}

// ——— 缺省语义：未配置时导航显示、路由照常直达 ————————————————————————————

// TestMissingConfigDefaultsToShown verifies the default wiring across the
// boundary: a missing live_enabled key (nil) must render the nav entry AND
// leave the live routes reachable, exactly like an explicit true — the v11
// `?? true` default.
func TestMissingConfigDefaultsToShown(t *testing.T) {
	ctx := context.Background()
	r := newRenderer(map[uint32]visibility.Status{11: visibility.StatusEnabled})

	def := r.navEntry(nil)
	if !def.Show || def.Route != "/live" {
		t.Fatalf("nav(nil) = %+v, want {Show:true Route:%q}", def, "/live")
	}
	if got := detailURL(def, 11); got != "/live/11" {
		t.Fatalf("detailURL(def,11) = %q, want %q", got, "/live/11")
	}
	if s, err := r.resolveDetail(ctx, 11); err != nil || s != visibility.StatusEnabled {
		t.Fatalf("resolveDetail(11) = (%v, %v), want (StatusEnabled, nil)", s, err)
	}
}
