package resolve

import (
	"context"
	"strings"
	"testing"

	channelstrip "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-channel_strip-template-twig"
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
)

// TestPublishedConfigReachesNav proves the published channel nav inputs flow
// from published.json through PublishedChromeReader into the rendered nav: the
// navbar.type_ids selection and the compact prop reach the final HTML.
// (SaveStep -> Publish -> published.json is locked by themedesign's
// TestPB01ChannelStripConfigRoundTrip; this test covers the published.json ->
// render half of the chain; chip_limit extraction is locked by
// TestPublishedChannelChipLimit.)
func TestPublishedConfigReachesNav(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	published := `{
		"navbar": {"type_ids": [11]},
		"homepage": {"page": {"regions": {"channel": [
			{"component": "channel_strip", "props": {"compact": true, "chip_limit": 8}}
		]}}}
	}`
	if err := store.Put(context.Background(), storage.DirPrefix("default")+"/published.json", []byte(published)); err != nil {
		t.Fatalf("put published.json: %v", err)
	}

	reader := NewPublishedChromeReader(store)
	r := DefaultChannelNavRenderer{
		Published: reader,
		Categories: &recordingCategories{
			byID: map[int]channelstrip.TypeRow{11: {TypeID: 11, TypeName: "动作片", TypePID: 1, URL: "/type/dongzuo.html"}},
			top:  []channelstrip.TypeRow{{TypeID: 1, TypeName: "电影", URL: "/type/dianying.html"}},
		},
	}
	nav, err := r.RenderChannelNav(context.Background(), &Site{Template: "default"}, Route{Kind: RouteHome})
	if err != nil {
		t.Fatalf("RenderChannelNav: %v", err)
	}

	// compact=true and the navbar-selected chip reach the nav.
	if !strings.Contains(nav, "bili-channel--compact") {
		t.Fatal("published compact=true must render the compact modifier")
	}
	if !strings.Contains(nav, `href="/type/dongzuo.html"`) {
		t.Fatal("published navbar.type_ids=[11] must render the selected chip")
	}
	if strings.Contains(nav, `href="/type/dianying.html"`) {
		t.Fatal("published navbar.type_ids must suppress the top-level fallback")
	}
}

// TestPublishedConfigMissingDegrades proves a missing published.json degrades
// to the no-storage fallback (HomePageTree) without an error.
func TestPublishedConfigMissingDegrades(t *testing.T) {
	r := DefaultChannelNavRenderer{
		Published: NewPublishedChromeReader(storage.NewMemoryObjectStore()),
		Pages:     HomePageTree{},
	}
	nav, err := r.RenderChannelNav(context.Background(), &Site{Template: "default"}, Route{Kind: RouteHome})
	if err != nil {
		t.Fatalf("RenderChannelNav: %v", err)
	}
	// the embedded preset seed still renders the nav (fixed icons + empty chips).
	if !strings.Contains(nav, `data-channel-nav`) {
		t.Fatal("no-storage fallback must still render the channel nav")
	}
}

// TestPublishedChannelChipLimit locks the v11 issue #1684 extraction: the
// published channel_chip_limit is the homepage channel_strip block's
// props.chip_limit (valid 3..20).
func TestPublishedChannelChipLimit(t *testing.T) {
	cfg := map[string]any{
		"homepage": map[string]any{
			"page": map[string]any{
				"regions": map[string]any{
					"channel": []any{
						map[string]any{"component": "channel_strip", "props": map[string]any{"chip_limit": 8}},
					},
				},
			},
		},
	}
	if got := publishedChannelChipLimit(cfg); got != 8 {
		t.Fatalf("publishedChannelChipLimit = %d, want 8", got)
	}
	bad := map[string]any{
		"homepage": map[string]any{
			"page": map[string]any{
				"regions": map[string]any{
					"channel": []any{
						map[string]any{"component": "channel_strip", "props": map[string]any{"chip_limit": 99}},
					},
				},
			},
		},
	}
	if got := publishedChannelChipLimit(bad); got != 0 {
		t.Fatalf("publishedChannelChipLimit(99) = %d, want 0", got)
	}
}
