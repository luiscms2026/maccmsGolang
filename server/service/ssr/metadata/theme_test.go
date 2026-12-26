package metadata

import (
	"strings"
	"testing"
)

func TestThemeChain(t *testing.T) {
	site := Fields{"Station", "site description", "site key"}
	item := Item{Kind: "vod", ID: 42, Name: "Film", Blurb: "summary", Content: "<b>full</b>", Pic: "/poster.jpg", Tags: []string{"Drama", "Comedy"}, SEO: Fields{Description: "manual"}}
	for _, tc := range []struct {
		pack, title, des, key string
		social                bool
	}{
		{"default", "Film_feature - Station", "prefix summary", "new,Drama,Comedy", true},
		{"kanju", "Film - Station", "manual", "Drama,Comedy", false},
		{"lulu", "Film_feature - Station", "prefix manual", "new,Drama,Comedy", true},
	} {
		v := Theme{Pack: tc.pack, Site: site, Item: item, Seos: map[string]string{"detail_name": "feature", "detail_key": "new", "detail_des": "prefix "}, SiteURL: "https://example.test:8443/cms", Canonical: "/vod/42.html"}
		got := v.Build()
		if got.Fields != (Fields{tc.title, tc.des, tc.key}) || (got.Social != "") != tc.social {
			t.Fatalf("%s: %+v", tc.pack, got)
		}
		if tc.social {
			for _, want := range []string{"VideoObject", "https://example.test:8443/vod/42.html", "https://example.test:8443/poster.jpg"} {
				if !strings.Contains(got.Social, want) {
					t.Errorf("missing %s", want)
				}
			}
		}
		v.SiteURL = ""
		v.Item.Pic = "https://cdn.example/image"
		v.Canonical = "https://example.test/path"
		got = v.Build()
		if strings.Contains(got.Social, "example") || strings.Contains(got.Social, "og:url") || strings.Contains(got.Social, "og:image") {
			t.Fatal(got.Social)
		}
	}
	v := Theme{Pack: "default", Item: Item{Kind: "actor", ID: 1, Name: "Name", Blurb: "bio", Content: "<b>article</b>"}}
	if v.Build().Description != "article" {
		t.Fatal("content first")
	}
	v.Item.Content = ""
	if v.Build().Description != "bio" {
		t.Fatal("blurb fallback")
	}
	v.Pack = "kanju"
	v.Item.Blurb = ""
	v.Module = "actor"
	v.Site = site
	v.Type.Description = "category"
	v.ModuleSEO.Keywords = "module"
	if h := v.Build(); h.Description != "category" || h.Keywords != "module" {
		t.Fatal(h)
	}
	v.Type = Fields{}
	v.Module = ""
	if h := v.Build(); h.Description != site.Description || h.Keywords != site.Keywords {
		t.Fatal(h)
	}
	v.Item = Item{Kind: "website", ID: 4, Remarks: strings.Repeat("字", 170), Tags: []string{strings.Repeat("言", 220)}}
	if h := v.Build(); len([]rune(h.Description)) != 150 || len([]rune(h.Keywords)) != 200 {
		t.Fatal(h)
	}
}
