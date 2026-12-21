package pagebuilder

import (
	"context"
	"testing"

	channelstrip "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-channel_strip-template-twig"
)

// recordingCategories is a synthetic CategoryResolver: it resolves type rows
// from a fixed map and top-level rows from a fixed list, recording the
// arguments so the test can assert the resolver passed the right ids/mid/limit.
type recordingCategories struct {
	byID     map[int]channelstrip.TypeRow
	top      []channelstrip.TypeRow
	idsReq   []int
	midReq   int
	topLimit int
}

func (c *recordingCategories) TypesByIDs(_ context.Context, ids []int, mid int) ([]channelstrip.TypeRow, error) {
	c.idsReq = append([]int(nil), ids...)
	c.midReq = mid
	out := make([]channelstrip.TypeRow, 0, len(ids))
	for _, id := range ids {
		if t, ok := c.byID[id]; ok {
			out = append(out, t)
		}
	}
	return out, nil
}

func (c *recordingCategories) TopTypes(_ context.Context, mid int, limit int) ([]channelstrip.TypeRow, error) {
	c.topLimit = limit
	out := make([]channelstrip.TypeRow, 0, limit)
	for i, t := range c.top {
		if i >= limit {
			break
		}
		out = append(out, t)
	}
	return out, nil
}

func TestResolveChannelStripRuntime(t *testing.T) {
	cats := &recordingCategories{
		byID: map[int]channelstrip.TypeRow{
			11: {TypeID: 11, TypeName: "动作片", TypePID: 1, URL: "/type/11"},
			12: {TypeID: 12, TypeName: "科幻片", TypePID: 1, URL: "/type/12"},
		},
		top: []channelstrip.TypeRow{
			{TypeID: 1, TypeName: "电影", TypePID: 0, URL: "/type/1"},
			{TypeID: 2, TypeName: "电视剧", TypePID: 0, URL: "/type/2"},
			{TypeID: 3, TypeName: "动漫", TypePID: 0, URL: "/type/3"},
		},
	}

	t.Run("props_type_ids_wins", func(t *testing.T) {
		block := map[string]any{"component": "channel_strip", "props": map[string]any{"type_ids": []any{11, 12}}}
		td := channelstrip.ThemeDesign{NavbarTypeIDs: []int{99}, ChannelChipLimit: 8}
		ctx := channelstrip.Context{Path: "/", PathTpl: "/theme/", Mid: 1}
		rt, err := ResolveChannelStripRuntime(context.Background(), block, td, ctx, cats)
		if err != nil {
			t.Fatalf("ResolveChannelStripRuntime: %v", err)
		}
		// props.type_ids (not navbar) drives the mac_type read.
		if len(cats.idsReq) != 2 || cats.idsReq[0] != 11 || cats.idsReq[1] != 12 {
			t.Fatalf("TypesByIDs ids = %v, want [11 12]", cats.idsReq)
		}
		if cats.midReq != 1 {
			t.Fatalf("TypesByIDs mid = %d, want 1", cats.midReq)
		}
		if len(rt.Types) != 2 || rt.Types[0].TypeName != "动作片" {
			t.Fatalf("rt.Types = %v, want 2 resolved rows", rt.Types)
		}
		if rt.Context.PathTpl != "/theme/" || rt.ThemeDesign.ChannelChipLimit != 8 {
			t.Fatalf("runtime context/theme-design not carried through: %+v", rt)
		}
		if rt.Routes.VodLast != "/vod/last" || rt.ModuleLabels.Art.Name != "小说" {
			t.Fatalf("default routes/labels not filled: %+v %+v", rt.Routes, rt.ModuleLabels)
		}
	})

	t.Run("navbar_fallback_and_chip_limit", func(t *testing.T) {
		block := map[string]any{"component": "channel_strip"} // no type_ids
		td := channelstrip.ThemeDesign{NavbarTypeIDs: []int{11}, ChannelChipLimit: 4}
		rt, err := ResolveChannelStripRuntime(context.Background(), block, td, channelstrip.Context{Path: "/"}, cats)
		if err != nil {
			t.Fatalf("ResolveChannelStripRuntime: %v", err)
		}
		if len(cats.idsReq) != 1 || cats.idsReq[0] != 11 {
			t.Fatalf("TypesByIDs ids = %v, want navbar [11]", cats.idsReq)
		}
		// chip_limit chain: props unset -> theme-design channel_chip_limit=4.
		if cats.topLimit != 4 {
			t.Fatalf("TopTypes limit = %d, want theme-design 4", cats.topLimit)
		}
		if len(rt.TopTypes) != 3 { // only 3 synthetic top rows available
			t.Fatalf("rt.TopTypes = %v, want 3 rows", rt.TopTypes)
		}
	})

	t.Run("prop_chip_limit_overrides", func(t *testing.T) {
		block := map[string]any{"component": "channel_strip", "props": map[string]any{"chip_limit": 20}}
		_, err := ResolveChannelStripRuntime(context.Background(), block, channelstrip.ThemeDesign{ChannelChipLimit: 4}, channelstrip.Context{Path: "/"}, cats)
		if err != nil {
			t.Fatalf("ResolveChannelStripRuntime: %v", err)
		}
		if cats.topLimit != 20 {
			t.Fatalf("TopTypes limit = %d, want prop chip_limit 20", cats.topLimit)
		}
	})

	t.Run("nil_categories_is_empty_not_error", func(t *testing.T) {
		rt, err := ResolveChannelStripRuntime(context.Background(), map[string]any{"component": "channel_strip"}, channelstrip.ThemeDesign{}, channelstrip.Context{Path: "/"}, nil)
		if err != nil {
			t.Fatalf("ResolveChannelStripRuntime(nil categories): %v", err)
		}
		if rt.Types != nil || rt.TopTypes != nil {
			t.Fatalf("nil categories must yield nil Types/TopTypes, got %v %v", rt.Types, rt.TopTypes)
		}
	})

	t.Run("illegal_props_rejected", func(t *testing.T) {
		block := map[string]any{"component": "channel_strip", "props": map[string]any{"chip_limit": 2}}
		if _, err := ResolveChannelStripRuntime(context.Background(), block, channelstrip.ThemeDesign{}, channelstrip.Context{Path: "/"}, cats); err == nil {
			t.Fatal("illegal chip_limit must be rejected before resolving categories")
		}
	})
}
