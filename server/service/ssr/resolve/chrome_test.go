package resolve

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	channelstrip "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-channel_strip-template-twig"
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/pagebuilder"
)

// recordingCategories is a synthetic CategoryResolver for the chrome tests.
type recordingCategories struct {
	byID map[int]channelstrip.TypeRow
	top  []channelstrip.TypeRow
}

func (c *recordingCategories) TypesByIDs(_ context.Context, ids []int, mid int) ([]channelstrip.TypeRow, error) {
	out := make([]channelstrip.TypeRow, 0, len(ids))
	for _, id := range ids {
		if t, ok := c.byID[id]; ok {
			out = append(out, t)
		}
	}
	return out, nil
}

func (c *recordingCategories) TopTypes(_ context.Context, mid int, limit int) ([]channelstrip.TypeRow, error) {
	out := make([]channelstrip.TypeRow, 0, limit)
	for i, t := range c.top {
		if i >= limit {
			break
		}
		out = append(out, t)
	}
	return out, nil
}

// TestWithChannelNavAttachesNav proves the channel nav renders from the home
// page tree (embedded preset seed) through the runtime registry, and that the
// fixed icons/more links render with the resolved top-level chips.
func TestWithChannelNavAttachesNav(t *testing.T) {
	s := New(fakeSiteResolver{fn: func(_ context.Context, _ string) (*Site, error) {
		return nil, nil // empty database
	}}, nil).WithChannelNav(DefaultChannelNavRenderer{
		Pages:      HomePageTree{},
		Categories: &recordingCategories{top: []channelstrip.TypeRow{{TypeID: 1, TypeName: "电影", URL: "/type/dianying.html"}}},
	})

	resp, err := s.Resolve(context.Background(), Request{Method: http.MethodGet, Host: "main.example", Path: "/"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resp.Kind != KindMiss || resp.Page == nil {
		t.Fatalf("want miss + page, got kind=%q page=%v", resp.Kind, resp.Page)
	}
	nav := resp.Page.Data.ChannelNav
	if nav == "" {
		t.Fatal("channel nav must be attached when the renderer is wired")
	}
	if !strings.Contains(nav, `data-channel-nav`) {
		t.Fatal("channel nav HTML must carry the channel_strip nav wrapper")
	}
	// fixed icons/more links render.
	for _, want := range []string{`data-lang="string_rank"`, `data-lang="string_gbook"`, `data-lang="string_map"`} {
		if !strings.Contains(nav, want) {
			t.Fatalf("channel nav missing %q", want)
		}
	}
	// the resolved top-level chip is present.
	if !strings.Contains(nav, `href="/type/dianying.html"`) {
		t.Fatal("channel nav missing the resolved category chip")
	}
}

// fixedPages is a PageTreeResolver returning a fixed page tree for every route.
type fixedPages struct{ page map[string]any }

func (f fixedPages) PageTree(_ context.Context, _ string) map[string]any { return f.page }

// TestWithChannelNavNoNavForNonHomeRoute proves the nav follows the page tree:
// a non-home route with no published page tree carries no channel nav (the
// content still resolves to a page, but the nav is absent).
func TestWithChannelNavNoNavForNonHomeRoute(t *testing.T) {
	content := &fakeContentResolver{fn: func(_ context.Context, _ *Site, _ Route, _ Request) (Result, error) {
		return Result{Kind: KindMiss, Page: &Page{Template: "page.html", Title: "影片详情"}}, nil
	}}
	s := New(fakeSiteResolver{fn: func(_ context.Context, _ string) (*Site, error) {
		return publishedSite(), nil
	}}, content).WithChannelNav(DefaultChannelNavRenderer{Pages: HomePageTree{}})

	resp, err := s.Resolve(context.Background(), Request{Method: http.MethodGet, Host: "main.example", Path: "/vod/1.html"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resp.Page == nil {
		t.Fatal("want a page")
	}
	if resp.Page.Data.ChannelNav != "" {
		t.Fatalf("non-home route must have no channel nav, got %q", resp.Page.Data.ChannelNav)
	}
}

// TestChannelNavThemeDesignFlows proves the resolved theme design
// (navbar.type_ids / channel_chip_limit) and the route context (mid) reach the
// rendered nav: the navbar-selected second-level chip is used and the manga
// module highlight is set.
func TestChannelNavThemeDesignFlows(t *testing.T) {
	seed, _ := pagebuilder.HomepageSeed(pagebuilder.DefaultPresetID)
	r := DefaultChannelNavRenderer{
		Pages: fixedPages{page: seed},
		ThemeDesign: channelstrip.ThemeDesign{
			NavbarTypeIDs:    []int{11},
			ChannelChipLimit: 8,
		},
		Categories: &recordingCategories{
			byID: map[int]channelstrip.TypeRow{11: {TypeID: 11, TypeName: "动作片", TypePID: 1, URL: "/type/dongzuo.html"}},
			top:  []channelstrip.TypeRow{{TypeID: 1, TypeName: "电影", URL: "/type/dianying.html"}},
		},
	}
	nav, err := r.RenderChannelNav(context.Background(), nil, Route{Kind: "manga", ID: ""})
	if err != nil {
		t.Fatalf("RenderChannelNav: %v", err)
	}
	// the navbar-selected second-level chip is used (not the top-level fallback).
	if !strings.Contains(nav, `href="/type/dongzuo.html"`) {
		t.Fatal("channel nav must use the navbar-selected category chip")
	}
	if strings.Contains(nav, `href="/type/dianying.html"`) {
		t.Fatal("channel nav must not fall back to top-level chips when navbar.type_ids is set")
	}
	// manga route -> mid 12 -> the manga desktop icon is highlighted (class on).
	if !strings.Contains(nav, `bili-channel__ico on`) {
		t.Fatal("manga route must highlight the manga icon (mid=12)")
	}
}

// TestWithoutChannelNavHasNoNav proves the F00 no-wiring state: without a
// renderer the miss page carries no channel nav (empty field, omitted on wire).
func TestWithoutChannelNavHasNoNav(t *testing.T) {
	s := New(fakeSiteResolver{fn: func(_ context.Context, _ string) (*Site, error) {
		return nil, nil
	}}, nil)

	resp, err := s.Resolve(context.Background(), Request{Method: http.MethodGet, Host: "main.example", Path: "/"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resp.Page == nil {
		t.Fatal("want a page")
	}
	if resp.Page.Data.ChannelNav != "" {
		t.Fatal("channel nav must be empty without a renderer")
	}
}

// TestChannelNavRendererErrorSurfaced proves a failing renderer surfaces as a
// real error (fail-explicit), never a silent no-nav.
func TestChannelNavRendererErrorSurfaced(t *testing.T) {
	s := New(fakeSiteResolver{fn: func(_ context.Context, _ string) (*Site, error) {
		return nil, nil
	}}, nil).WithChannelNav(failingNavRenderer{})

	if _, err := s.Resolve(context.Background(), Request{Method: http.MethodGet, Host: "main.example", Path: "/"}); err == nil {
		t.Fatal("a failing channel nav renderer must surface an error")
	}
}

type failingNavRenderer struct{}

func (failingNavRenderer) RenderChannelNav(context.Context, *Site, Route) (string, error) {
	return "", errChannelNavBoom
}

var errChannelNavBoom = errors.New("channel nav boom")

// TestPageBuilderRouteMapping locks the route -> page-tree key mapping: home ->
// index/index, the /type/{id} category list -> vod/type, a registered list
// route -> {kind}/{id}, and a numeric content id -> {kind}/detail.
func TestPageBuilderRouteMapping(t *testing.T) {
	cases := []struct {
		route Route
		want  string
	}{
		{Route{Kind: RouteHome}, "index/index"},
		{Route{Kind: "type", ID: "5"}, "vod/type"},
		{Route{Kind: "vod", ID: "show"}, "vod/show"},
		{Route{Kind: "vod", ID: "42"}, "vod/detail"},
		{Route{Kind: "manga", ID: "show"}, "manga/show"},
		{Route{Kind: "manga", ID: "7"}, "manga/detail"},
	}
	for _, c := range cases {
		if got := pageBuilderRoute(c.route); got != c.want {
			t.Errorf("pageBuilderRoute(%+v) = %q, want %q", c.route, got, c.want)
		}
	}
}

// TestPublishedReadErrorSurfaced proves a real storage/JSON error from the
// published reader is surfaced (not silently swallowed into the preset fallback).
func TestPublishedReadErrorSurfaced(t *testing.T) {
	r := DefaultChannelNavRenderer{
		Published: &PublishedChromeReader{store: failingStore{}},
	}
	if _, err := r.RenderChannelNav(context.Background(), &Site{Template: "default"}, Route{Kind: RouteHome}); err == nil {
		t.Fatal("a published-read storage error must surface, not fall back silently")
	}
}

type failingStore struct{}

func (failingStore) Put(context.Context, string, []byte) error      { return errChannelNavBoom }
func (failingStore) Get(context.Context, string) ([]byte, error)    { return nil, errChannelNavBoom }
func (failingStore) Delete(context.Context, string) error           { return nil }
func (failingStore) Exists(context.Context, string) (bool, error)   { return false, nil }
func (failingStore) List(context.Context, string) ([]string, error) { return nil, nil }
