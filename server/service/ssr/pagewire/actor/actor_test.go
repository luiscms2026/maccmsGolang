package actor

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/actorpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
)

func TestLangFromPath(t *testing.T) {
	cases := map[string]string{
		"/actor/1.html":    "",
		"/en/actor/1.html": "en",
		"/zh-Hans/actor":   "zh-Hans",
		"/zh-Hans":         "zh-Hans",
		"/vod/1.html":      "",
		"/":                "",
	}
	for path, want := range cases {
		if got := langFromPath(path); got != want {
			t.Errorf("langFromPath(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestMapDetailError(t *testing.T) {
	if res, err := mapDetailError(actorpage.ErrNotFound); err != nil || res.Kind != resolve.KindReject || res.Status != http.StatusNotFound {
		t.Fatalf("not_found -> (%+v, %v), want reject 404", res, err)
	}
	if res, err := mapDetailError(actorpage.ErrForbidden); err != nil || res.Kind != resolve.KindReject || res.Status != http.StatusForbidden {
		t.Fatalf("forbidden -> (%+v, %v), want reject 403", res, err)
	}
	if _, err := mapDetailError(actorpage.ErrDependencyUnavailable); err == nil {
		t.Fatalf("dependency_unavailable -> nil error, want a real error (502/503)")
	}
}

func TestResolverNonActorRouteIsMiss(t *testing.T) {
	r := New(nil, nil)
	res, err := r.Resolve(context.Background(), nil, resolve.Route{Kind: "vod", ID: "1"}, resolve.Request{Path: "/vod/1.html"})
	if err != nil || res.Kind != resolve.KindMiss {
		t.Fatalf("non-actor -> (%+v, %v), want miss", res, err)
	}
}

func TestResolverMissingIdentityFailsClosed(t *testing.T) {
	r := New(nil, nil) // no identity resolver
	_, err := r.Resolve(context.Background(), nil, resolve.Route{Kind: "actor", ID: "1"}, resolve.Request{Path: "/actor/1.html"})
	if err == nil {
		t.Fatalf("actor route without identity resolver -> nil error, want fail closed")
	}
}

func TestResolverIdentityErrorPropagates(t *testing.T) {
	want := errors.New("identity lookup failed")
	r := New(nil, func(context.Context, resolve.Request) (actorpage.Identity, error) {
		return actorpage.Identity{}, want
	})
	_, err := r.Resolve(context.Background(), nil, resolve.Route{Kind: "actor", ID: "1"}, resolve.Request{Path: "/actor/1.html"})
	if !errors.Is(err, want) {
		t.Fatalf("err = %v, want the identity error", err)
	}
}

func TestBuildPageTitle(t *testing.T) {
	p := buildPage(resolve.ActorData{
		SiteName: "测试站",
		Actor:    &resolve.ActorCard{Name: "张三"},
	})
	if p.Template != "actor/detail" || p.Title != "张三 - 测试站" || p.Data.Actors == nil {
		t.Fatalf("page = %+v, want template actor/detail title 张三 - 测试站", p)
	}
}
