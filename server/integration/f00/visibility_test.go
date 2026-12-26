package f00

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/initialize"
	"github.com/flipped-aurora/gin-vue-admin/server/router/internalpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/store"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagewire"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sites"
)

func TestVisibilityHTTP(t *testing.T) {
	db := openDedicatedDB(t, mustServerDSN(t), "f00_visibility")
	setupRegisterGlobals(t, db, false)
	initialize.RegisterTables()
	if err := db.AutoMigrate(&sites.Site{}, &sites.Domain{}); err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureCoreSchema(db); err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if err := db.Exec(sql, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO config(scope,name,value) VALUES ('site','url','"https://vis.example"'),('template','active','"default"'),('content_list','popedom_filter','true'),('plugin.kanjutheme','midnight_type_id','"3,xyz"'),('plugin.kanjutheme','midnight_eth_type_ids','[6]')`)
	exec(`INSERT INTO plugin(slug,status,hooks_snapshot) VALUES('kanjutheme',2,'[]')`)
	exec(`INSERT INTO type(id,pid,status,name) VALUES(1,0,1,'Public'),(2,0,1,'Members'),(3,0,1,'Night'),(4,3,1,'Child'),(5,4,1,'Deep'),(6,0,1,'Ethics'),(7,0,0,'Disabled'),(8,7,1,'Orphan')`)
	exec(`UPDATE user_group SET type_rules='[1,3,4,5,6,7,8]' WHERE id=1`)
	exec(`INSERT INTO actor(type_id,name,status) VALUES(1,'Alex',1)`)
	exec(`INSERT INTO vod(id,type_id,name,status) SELECT id,id,name,1 FROM type`)
	exec(`INSERT INTO vod_person(vod_id,name) SELECT id,'Alex' FROM vod`)
	exec(`INSERT INTO role(actor_id,vod_id,name,status) VALUES(1,1,'Hero',1),(1,5,'Lead',1)`)
	token := strings.Repeat("af", 32)
	for _, theme := range []string{"default", "kanju", "lulu"} {
		exec(`UPDATE config SET value=JSON_QUOTE(?) WHERE scope='template'`, theme)
		w, err := pagewire.New(db, nil, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		api, err := internalpage.New(token, w.Resolve, w.Cache)
		if err != nil {
			t.Fatal(err)
		}
		get := func(path string, status int) *resolve.Page {
			t.Helper()
			b, _ := json.Marshal(resolve.Request{Method: "GET", Host: "vis.example", Path: path})
			req := httptest.NewRequest("POST", resolve.InternalResolvePath, bytes.NewReader(b))
			req.Header.Set("Authorization", "Bearer "+token)
			r := httptest.NewRecorder()
			api.ServeHTTP(r, req)
			var res resolve.Response
			if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &res) != nil || (status == 200 && res.Kind != resolve.KindMiss) || (status != 200 && (res.Kind != resolve.KindReject || res.Status != status)) || (res.Page != nil) != (status == 200) || res.License != nil {
				t.Fatalf("%s %s: HTTP %d %s", theme, path, r.Code, r.Body.String())
			}
			return res.Page
		}
		home := get("/", 200).Data
		if len(home.Items) != 1 || home.Items[0].Title != "Public" || strings.Contains(home.ChannelNav, "Members") || strings.Contains(home.ChannelNav, "Night") {
			t.Fatalf("%s: public list/nav %+v", theme, home)
		}
		a := get("/actor/1.html", 200).Data.Actors
		if len(a.RelatedVods) != 1 || a.RelatedVods[0].Name != "Public" || len(a.Roles) != 2 || a.Roles[0].VodName != "" || a.Roles[1].VodName != "Public" {
			t.Fatalf("%s: related %+v", theme, a)
		}
		get("/vod/2.html", 403)
		get("/vod/5.html", 200) // midnight is a public list rule, not a detail ban
		get("/vod/8.html", 404)
		exec(`UPDATE plugin SET status=1`)
		if got := get("/", 200).Data.Items; len(got) != 5 {
			t.Fatalf("disabled plugin: %+v", got)
		}
		exec(`UPDATE plugin SET status=2`)
	}
}
