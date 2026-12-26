package pagewire

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/metadata"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
)

func TestImageProjection(t *testing.T) {
	db := newTestDB(t)
	insertConfig(t, db, "site", "install_dir", "/cinema/")
	insertConfig(t, db, "site", "url", "https://site.example:8443")
	insertConfig(t, db, "upload", "img_key", `outside[.]example`)
	insertConfig(t, db, "upload", "img_api", "/proxy?src=")
	project := themeSEO(db)
	for _, theme := range []string{"default", "kanju", "lulu"} {
		const path = "/en/actor/1.html"
		actor := &resolve.ActorCard{Pic: "/portrait.png", Content: `<img src="mac://outside.example/1" onload="bad"><img src="photo.png">`}
		a := &resolve.ActorData{Actor: actor, RelatedVods: []resolve.ActorCard{{PicThumb: "/cinema/thumbnail"}}, Roles: []resolve.ActorCard{{Pic: "//outside.example/r"}}}
		p := &resolve.Page{Language: &resolve.Language{Theme: theme, Lang: "en", Default: "zh-Hans"}, Canonical: path, Data: resolve.PageData{Actors: a}}
		_, err := project(context.Background(), nil, p, metadata.Theme{Item: metadata.Item{Kind: "actor", ID: 1, Name: "Alex", Pic: actor.Pic, Content: actor.Content}})
		if err != nil {
			t.Fatal(err)
		}
		if actor.Pic != "/cinema/portrait.png" || a.RelatedVods[0].PicThumb != "/cinema/thumbnail" || a.Roles[0].Pic != "/cinema/proxy?src=//outside.example/r" || p.Canonical != path {
			t.Fatalf("%s: %+v", theme, a)
		}
		if p.Data.BodyHTML != `<img src="/cinema/proxy?src=http://outside.example/1"><img src="https://site.example:8443/photo.png">` {
			t.Fatal(p.Data.BodyHTML)
		}
		if theme != "kanju" && (!strings.Contains(p.Social, "https://site.example:8443/cinema"+path) || !strings.Contains(p.Social, "https://site.example:8443/cinema/portrait.png")) {
			t.Fatal(p.Social)
		}
		raw, err := json.Marshal(p)
		if err != nil || strings.Contains(string(raw), "outside[.]example") || strings.Contains(string(raw), "onload") {
			t.Fatalf("private config or unsafe markup in %s page", theme)
		}
	}
}
