package resourcehub

import (
	"context"
	"errors"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/collectcfg"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/sourcecheck"
)

// TestD10 is the D10 domain entry for this slice. It runs the G05 「资源中心
// URL 白名单」 acceptance: a URL in none of the three eligible sets must be
// rejected with the v11 machine code and zero outbound probe.
func TestD10(t *testing.T) {
	t.Run("G05", func(t *testing.T) {
		t.Run("unknown_url_rejected_with_machine_code", testUnknownURLRejected)
		t.Run("collect_tier_resolves_first", testCollectTierResolvesFirst)
		t.Run("custom_tier_resolves_second", testCustomTierResolvesSecond)
		t.Run("cloud_tier_resolves_last", testCloudTierResolvesLast)
	})
}

func testUnknownURLRejected(t *testing.T) {
	h := newHarness()
	_, err := h.svc.Check(context.Background(), "http://nowhere.example/api", 1)
	if err == nil {
		t.Fatal("Check(unknown) err = nil, want ErrUnknownURL")
	}
	if !errors.Is(err, sourcecheck.ErrUnknownURL) {
		t.Fatalf("errors.Is(err, ErrUnknownURL) = false, err = %v", err)
	}
	if got := Code(err); got != CodeUnknownURL {
		t.Fatalf("Code(err) = %q, want %q", got, CodeUnknownURL)
	}
	if CodeUnknownURL != "resource_hub_unknown_url" {
		t.Fatalf("CodeUnknownURL = %q, want the v11 machine code", CodeUnknownURL)
	}
	if n := h.getter.callCount(); n != 0 {
		t.Fatalf("getter calls = %d, want 0", n)
	}
}

func testCollectTierResolvesFirst(t *testing.T) {
	h := newHarness()
	h.store.SeedCollect(collectcfg.Row{ID: 1, Name: "S", URL: "http://s.example/api", Type: 1, Mid: 1, AppID: "cid", AppKey: "ckey"})
	h.store.SeedCustom(Site{Name: "X", URL: "http://s.example/api", Type: 2, Mid: 1, Category: "custom"})
	h.catalog.sites = []Site{{Name: "C", URL: "http://s.example/api", Type: 1, Category: "vod"}}
	h.getter.byURL["http://s.example/api?ac=list&appid=cid&appkey=ckey&pg=1"] = `{"total":1,"list":[]}`

	res, err := h.svc.Check(context.Background(), "http://s.example/api", 1)
	if err != nil {
		t.Fatalf("Check err = %v, want nil", err)
	}
	if res.Total != 1 {
		t.Fatalf("Total = %d, want 1", res.Total)
	}
}

func testCustomTierResolvesSecond(t *testing.T) {
	h := newHarness()
	h.store.SeedCustom(Site{Name: "X", URL: "http://x.example/api", Type: 1, Mid: 1, Category: "custom"})
	h.getter.byURL["http://x.example/api?ac=detail&pg=1"] = `{"list":[{"vod_play_from":"m3u8"}]}`

	res, err := h.svc.AutoPlayer(context.Background(), "http://x.example/api", 1)
	if err != nil {
		t.Fatalf("AutoPlayer err = %v, want nil", err)
	}
	if res.Added != 1 {
		t.Fatalf("Added = %d, want 1", res.Added)
	}
}

func testCloudTierResolvesLast(t *testing.T) {
	h := newHarness()
	h.catalog.sites = []Site{{Name: "C", URL: "http://cloud.example/api", Type: 1, Category: "vod"}}
	h.getter.byURL["http://cloud.example/api?ac=detail&pg=1"] = `{"list":[{"vod_play_from":"m3u8"}]}`

	res, err := h.svc.AutoPlayer(context.Background(), "http://cloud.example/api", 1)
	if err != nil {
		t.Fatalf("AutoPlayer err = %v, want nil", err)
	}
	if res.Added != 1 {
		t.Fatalf("Added = %d, want 1", res.Added)
	}
}
