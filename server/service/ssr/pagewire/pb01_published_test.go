package pagewire

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
)

// TestPublishedConfigReachesResolve proves the production pagewire wiring reads
// the published theme-design config (published.json) from the injected object
// store and carries the published channel_strip config into the resolve
// response: the homepage compact / chip_limit and the navbar.type_ids selection
// reach the rendered channel nav through pagewire.New -> resolve -> nav.
func TestPublishedConfigReachesResolve(t *testing.T) {
	db := newTestDB(t)
	seedSite(t, db, "main.example", 1)
	insertConfig(t, db, "site", "url", "https://main.example")
	// seed the published channel_strip config under the active theme (default).
	store := storage.NewMemoryObjectStore()
	published := `{
		"navbar": {"type_ids": [11]},
		"homepage": {"page": {"regions": {"channel": [
			{"component": "channel_strip", "props": {"compact": true, "chip_limit": 8}}
		]}}}
	}`
	if err := store.Put(context.Background(), storage.DirPrefix("default")+"/published.json", []byte(published)); err != nil {
		t.Fatalf("put published.json: %v", err)
	}
	// the type table resolves the navbar-selected second-level category.
	if err := db.Exec(`INSERT INTO type (id, name, en, mid, pid, status, sort) VALUES (11, '动作片', 'dongzuo', 1, 1, 1, 0)`).Error; err != nil {
		t.Fatalf("seed type: %v", err)
	}

	w, err := New(db, nil, "", store)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	resp, err := w.Resolve.Resolve(context.Background(), resolve.Request{Method: http.MethodGet, Host: "main.example", Path: "/"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resp.Kind != resolve.KindMiss || resp.Page == nil {
		t.Fatalf("want miss + page, got kind=%q page=%v", resp.Kind, resp.Page)
	}
	nav := resp.Page.Data.ChannelNav
	if nav == "" {
		t.Fatal("published channel nav must be attached")
	}
	// the published compact + navbar selection reach the nav.
	if !strings.Contains(nav, "bili-channel--compact") {
		t.Fatal("published compact=true must render the compact modifier")
	}
	if !strings.Contains(nav, `href="/type/dongzuo.html"`) {
		t.Fatal("published navbar.type_ids=[11] must render the selected chip")
	}
}
