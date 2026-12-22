package sitemap

import (
	"bytes"
	"io"
	"strconv"
	"strings"
	"testing"
)

func render(t *testing.T, cfg Config) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, cfg); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return buf.String()
}

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "site_map" {
		t.Fatalf("id = %q, want site_map", m.ID)
	}
	if m.Kind != "list" {
		t.Fatalf("kind = %q, want list", m.Kind)
	}
	if len(m.Props) != 1 {
		t.Fatalf("props len = %d, want 1", len(m.Props))
	}
}

func TestDefaultsAndValidate(t *testing.T) {
	if p := DefaultProps(); p.RecentNum != 24 {
		t.Fatalf("recent_num = %d, want 24", p.RecentNum)
	}
	if err := DefaultProps().Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
}

func TestRender(t *testing.T) {
	cfg := Config{
		Props: DefaultProps(),
		Resolvers: &Resolvers{
			ThemeAds: func(w io.Writer) error { _, err := w.Write([]byte("<ads/>")); return err },
			VodTypes: func() []TypeItem {
				return []TypeItem{{TypeID: 1, TypeName: "电影"}, {TypeID: 2, TypeName: "电视剧"}}
			},
			MangaTypes:  func() []TypeItem { return []TypeItem{{TypeID: 3, TypeName: "热血"}} },
			ArtTypes:    func() []TypeItem { return nil },
			TypeURL:     func(t TypeItem) string { return "/type/" + strconv.Itoa(t.TypeID) },
			NavURL:      func(route string) string { return "/" + route },
			RecentItems: func() []RecentItem { return []RecentItem{{VodID: 1, VodName: "最近1", VodPic: "/p/1.jpg"}} },
			RecentURL:   func(it RecentItem) string { return "/vod/" + strconv.Itoa(it.VodID) },
			LazyImg: func(w io.Writer, pic, name string) error {
				_, err := w.Write([]byte("<img src=\"" + pic + "\">"))
				return err
			},
			CustomNav: func() []NavLink { return []NavLink{{Text: "关于我们", URL: "https://example.com/about"}} },
		},
	}
	out := render(t, cfg)

	if !strings.Contains(out, `data-component="site_map"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, "<ads/>") {
		t.Fatalf("theme ads missing: %s", out)
	}
	if !strings.Contains(out, "影视栏目") || !strings.Contains(out, "电影") || !strings.Contains(out, "电视剧") {
		t.Fatalf("vod panel missing: %s", out)
	}
	if !strings.Contains(out, "漫画栏目") || !strings.Contains(out, "热血") || !strings.Contains(out, "全部") {
		t.Fatalf("manga panel missing: %s", out)
	}
	if !strings.Contains(out, "站点导航") || !strings.Contains(out, "留言") || !strings.Contains(out, "排行") {
		t.Fatalf("nav panel missing: %s", out)
	}
	if !strings.Contains(out, "关于我们") || !strings.Contains(out, `href="https://example.com/about"`) || !strings.Contains(out, `target="_blank"`) {
		t.Fatalf("custom nav panel missing: %s", out)
	}
	if !strings.Contains(out, "最近更新") || !strings.Contains(out, "最近1") || !strings.Contains(out, `<img src="/p/1.jpg"`) {
		t.Fatalf("recent media missing: %s", out)
	}
}

func TestRenderEmptyVod(t *testing.T) {
	out := render(t, Config{
		Props: DefaultProps(),
		Resolvers: &Resolvers{
			VodTypes: func() []TypeItem { return nil },
		},
	})
	if !strings.Contains(out, "暂无栏目") {
		t.Fatalf("empty vod meta missing: %s", out)
	}
	if !strings.Contains(out, "暂无内容") {
		t.Fatalf("empty recent meta missing: %s", out)
	}
}

func TestEscaping(t *testing.T) {
	out := render(t, Config{
		Props: DefaultProps(),
		Resolvers: &Resolvers{
			VodTypes: func() []TypeItem { return []TypeItem{{TypeID: 1, TypeName: `<script>alert(1)</script>`}} },
			TypeURL:  func(t TypeItem) string { return `javascript:alert(1)` },
		},
	})
	if strings.Contains(out, `<script>`) {
		t.Fatal("type name must be HTML-escaped")
	}
	if strings.Contains(out, `href="javascript:`) {
		t.Fatal("href must be URL-safe")
	}
}
