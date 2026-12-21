package themedesign

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	channelstrip "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-channel_strip-template-twig"
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/pagebuilder"
)

// TestPB01ChannelStripConfigRoundTrip proves the editor (SaveStep) and publish
// (Publish) paths preserve the channel_strip configuration end to end: a
// channel_strip block saved into a list page survives sanitization and publish
// (draft.json and published.json), and the published block still renders to the
// channel nav HTML through the pagebuilder runtime registry. This is the
// "编辑与发布路径不能丢配置" acceptance for the channel_strip component (PB01).
func TestPB01ChannelStripConfigRoundTrip(t *testing.T) {
	ctx := context.Background()
	const dir = "pbstrip"

	svc, store := newTestService(t)
	seedDir(t, store, dir)

	// 1. Save a list page (vod/show) carrying a compact channel_strip with a
	// designer chip_limit and toggles (icons off, live on).
	page := map[string]any{
		"regions": map[string]any{
			"channel": []any{
				map[string]any{
					"component": "channel_strip",
					"props": map[string]any{
						"compact":    true,
						"chip_limit": 8,
						"show_icons": false,
						"show_live":  true,
					},
				},
			},
		},
	}
	cfg, err := svc.SaveStep(ctx, dir, "page", map[string]any{"route": "vod/show", "page": page})
	if err != nil {
		t.Fatalf("SaveStep(page vod/show): %v", err)
	}

	draftPage := pbPageFromConfig(t, cfg, "vod/show")
	strip := pagebuilder.FindChannelStripBlock(draftPage)
	if strip == nil {
		t.Fatal("SaveStep: channel_strip block lost from vod/show channel region")
	}
	props, err := pagebuilder.ChannelStripProps(strip)
	if err != nil {
		t.Fatalf("ChannelStripProps(draft): %v", err)
	}
	if !props.Compact || props.ChipLimit != 8 {
		t.Fatalf("draft channel_strip props = compact:%v chip_limit:%d, want compact:true chip_limit:8", props.Compact, props.ChipLimit)
	}
	if props.ShowIcons == nil || *props.ShowIcons {
		t.Fatal("draft channel_strip must keep explicit show_icons=false")
	}
	if props.ShowLive == nil || !*props.ShowLive {
		t.Fatal("draft channel_strip must keep explicit show_live=true")
	}

	// 2. Publish, then read published.json back and confirm the same config
	// survived the publish artifact write (no config loss).
	if _, err := svc.Publish(ctx, dir, "normal", nil, nil, nil); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	b, err := store.Get(ctx, publishedKey(dir))
	if err != nil {
		t.Fatalf("read published.json: %v", err)
	}
	var published DesignConfig
	if err := json.Unmarshal(b, &published); err != nil {
		t.Fatalf("unmarshal published.json: %v", err)
	}
	pubPage := pbPageFromConfig(t, published, "vod/show")
	pubStrip := pagebuilder.FindChannelStripBlock(pubPage)
	if pubStrip == nil {
		t.Fatal("Publish: channel_strip block lost from published vod/show page")
	}
	pubProps, err := pagebuilder.ChannelStripProps(pubStrip)
	if err != nil {
		t.Fatalf("ChannelStripProps(published): %v", err)
	}
	if !pubProps.Compact || pubProps.ChipLimit != 8 {
		t.Fatalf("published channel_strip props = compact:%v chip_limit:%d, want compact:true chip_limit:8", pubProps.Compact, pubProps.ChipLimit)
	}
	if pubProps.ShowIcons == nil || *pubProps.ShowIcons {
		t.Fatal("published channel_strip must keep explicit show_icons=false")
	}
	if pubProps.ShowLive == nil || !*pubProps.ShowLive {
		t.Fatal("published channel_strip must keep explicit show_live=true")
	}

	// 3. The published block renders to final HTML through the runtime registry,
	// honoring the preserved props (compact modifier, icons hidden, live shown).
	rt := pagebuilder.ChannelStripRuntime{
		Context:  channelstrip.Context{Path: "/", PathTpl: "/theme/"},
		TopTypes: []channelstrip.TypeRow{{TypeID: 1, TypeName: "电影", URL: "/type/1"}},
	}
	var buf bytes.Buffer
	if err := pagebuilder.RenderBlock(&buf, pubStrip, rt); err != nil {
		t.Fatalf("RenderBlock(published): %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "bili-channel--compact") {
		t.Fatal("published render must honor compact=true (bili-channel--compact)")
	}
	if strings.Contains(out, `class="bili-channel__icons"`) {
		t.Fatal("published render must honor show_icons=false (icons row hidden)")
	}
	if !strings.Contains(out, `data-lang="string_live"`) {
		t.Fatal("published render must honor show_live=true (live link present)")
	}
	if !strings.Contains(out, `href="/type/1"`) {
		t.Fatal("published render missing the resolved chip link")
	}
}

// pbPageFromConfig extracts a sanitized page tree for route from a design
// config (pages[route]), failing the test when absent.
func pbPageFromConfig(t *testing.T, cfg DesignConfig, route string) map[string]any {
	t.Helper()
	pages, _ := cfg["pages"].(map[string]any)
	p, ok := pages[route].(map[string]any)
	if !ok {
		t.Fatalf("config has no pages[%q] page tree", route)
	}
	return p
}
