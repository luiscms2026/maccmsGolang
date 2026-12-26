package pagewire

import (
	"context"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/metadata"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
)

func TestSEOInjectByContentLanguage(t *testing.T) {
	db := newTestDB(t)
	project := themeSEO(db)
	lang := &resolve.Language{Theme: "default", Lang: "en", Default: "zh-Hans"}
	read := func(kind string) *resolve.Page {
		t.Helper()
		p := &resolve.Page{Language: lang}
		_, err := project(context.Background(), nil, p, metadata.Theme{Item: metadata.Item{ID: 7, Kind: kind, Name: "Story", Blurb: "Synopsis", Pic: "https://cdn.example/path"}, Canonical: "/story"})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	// Disabled must not even attempt a query: the table does not exist yet.
	if p := read("art"); p.Description != "Synopsis" || p.Canonical != "" || !strings.Contains(p.Social, "Article") || strings.Contains(p.Social, "cdn.example") {
		t.Fatal(p)
	}
	if err := db.Exec(`CREATE TABLE seo_ai_result(mid INTEGER,rid INTEGER,lang TEXT,title TEXT,description TEXT,keywords TEXT);
 INSERT INTO seo_ai_result VALUES(2,7,'en','Article','','Key'),(8,7,'en','Comic','Summary',''),(12,7,'en','Wrong','',''),(8,7,'fr','Wrong','','')`).Error; err != nil {
		t.Fatal(err)
	}
	insertConfig(t, db, "ai_seo", "template_inject", true)
	if p := read("art"); p.DocumentTitle != "Article" || p.Description != "Synopsis" || p.Keywords != "Key" {
		t.Fatal(p)
	}
	if p := read("manga"); p.DocumentTitle != "Comic" || p.Description != "Summary" || p.Social != "" {
		t.Fatal(p)
	}
}
