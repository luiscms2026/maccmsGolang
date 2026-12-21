package resolve

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

// TestWithChannelNavAttachesNav proves the channel nav (channel_strip) HTML is
// attached to a miss page when the ChannelNavRenderer is wired, and that the
// HTML is the pre-rendered channel_strip nav.
func TestWithChannelNavAttachesNav(t *testing.T) {
	s := New(fakeSiteResolver{fn: func(_ context.Context, _ string) (*Site, error) {
		return nil, nil // empty database
	}}, nil).WithChannelNav(DefaultChannelNavRenderer{})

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
	// fixed icons/more links render without category data (empty chips).
	for _, want := range []string{`data-lang="string_rank"`, `data-lang="string_gbook"`, `data-lang="string_map"`} {
		if !strings.Contains(nav, want) {
			t.Fatalf("channel nav missing %q", want)
		}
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

func (failingNavRenderer) RenderChannelNav(context.Context, Route) (string, error) {
	return "", errChannelNavBoom
}

var errChannelNavBoom = errors.New("channel nav boom")
