package resolve

import (
	"context"
	"encoding/json"
	"errors"

	channelstrip "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-channel_strip-template-twig"
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/pagebuilder"
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
)

// PublishedChrome is the published channel-nav inputs for one route: the page
// tree (from pages[route] or homepage.page) and the theme-design slice
// (navbar.type_ids + channel_chip_limit).
type PublishedChrome struct {
	PageTree    map[string]any
	ThemeDesign channelstrip.ThemeDesign
}

// PublishedChromeReader reads the published theme-design config
// (templates/{dir}/published.json) from the object store and extracts the
// channel-nav inputs. It is the boundary to the D16a object-storage service:
// it reads the same key the themedesign.Service.Publish writes, so in
// production both share one storage.ObjectStore implementation. A nil store or
// a missing published.json degrades to a zero PublishedChrome (no published
// nav), never an error.
type PublishedChromeReader struct {
	store storage.ObjectStore
}

// NewPublishedChromeReader returns a PublishedChromeReader over store.
func NewPublishedChromeReader(store storage.ObjectStore) *PublishedChromeReader {
	return &PublishedChromeReader{store: store}
}

// Resolve reads published.json for dir and returns the channel-nav inputs for
// route. A nil store, an empty dir or a missing published.json yields a zero
// PublishedChrome (the caller then falls back to its no-storage page tree).
func (r *PublishedChromeReader) Resolve(ctx context.Context, dir, route string) (PublishedChrome, error) {
	var out PublishedChrome
	if r.store == nil || dir == "" {
		return out, nil
	}
	b, err := r.store.Get(ctx, storage.DirPrefix(dir)+"/published.json")
	if errors.Is(err, storage.ErrNotFound) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	var cfg map[string]any
	if err := json.Unmarshal(b, &cfg); err != nil {
		return out, err
	}
	out.PageTree = publishedPageTree(cfg, route)
	out.ThemeDesign = publishedThemeDesign(cfg)
	return out, nil
}

// publishedPageTree extracts the page tree for route from a published config:
// pages[route], falling back to homepage.page for index/index (v11 mirrors the
// homepage page under pages["index/index"] on publish).
func publishedPageTree(cfg map[string]any, route string) map[string]any {
	if pages, ok := cfg["pages"].(map[string]any); ok {
		if p, ok := pages[route].(map[string]any); ok {
			return p
		}
	}
	if route == "index/index" {
		if home, ok := cfg["homepage"].(map[string]any); ok {
			if p, ok := home["page"].(map[string]any); ok {
				return p
			}
		}
	}
	return nil
}

// publishedThemeDesign extracts navbar.type_ids and the channel_chip_limit from
// a published config, mirroring v11 ThemeExtension::themeDesignShapeFromConfig
// + channelChipLimit (issue #1684: the chip limit is the homepage channel_strip
// block's props.chip_limit, valid 3..20).
func publishedThemeDesign(cfg map[string]any) channelstrip.ThemeDesign {
	var td channelstrip.ThemeDesign
	if nav, ok := cfg["navbar"].(map[string]any); ok {
		td.NavbarTypeIDs = intSliceOfAny(nav["type_ids"])
	}
	td.ChannelChipLimit = publishedChannelChipLimit(cfg)
	return td
}

// publishedChannelChipLimit mirrors v11 ThemeExtension::channelChipLimit.
func publishedChannelChipLimit(cfg map[string]any) int {
	var candidates []map[string]any
	if home, ok := cfg["homepage"].(map[string]any); ok {
		if page, ok := home["page"].(map[string]any); ok {
			candidates = append(candidates, page)
		}
	}
	if pages, ok := cfg["pages"].(map[string]any); ok {
		if p, ok := pages["index/index"].(map[string]any); ok {
			candidates = append(candidates, p)
		}
	}
	for _, page := range candidates {
		block := pagebuilder.FindChannelStripBlock(page)
		if block == nil {
			continue
		}
		props, _ := block["props"].(map[string]any)
		if n, ok := intOf(props["chip_limit"]); ok && n >= channelstrip.ChipLimitMin && n <= channelstrip.ChipLimitMax {
			return n
		}
	}
	return 0
}

// intSliceOfAny coerces a JSON []any into []int, dropping non-integers.
func intSliceOfAny(v any) []int {
	list, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]int, 0, len(list))
	for _, e := range list {
		if n, ok := intOf(e); ok {
			out = append(out, n)
		}
	}
	return out
}

// intOf coerces a JSON number into an int.
func intOf(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		return int(n), true
	case json.Number:
		i, err := n.Int64()
		return int(i), err == nil
	}
	return 0, false
}
