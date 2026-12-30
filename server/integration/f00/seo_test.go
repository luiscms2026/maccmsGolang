package f00

import (
	"context"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/tokens"
	"github.com/redis/go-redis/v9"
	"os"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/initialize"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagewire"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sites"
)

func TestMemberPlayback(t *testing.T) {
	if os.Getenv("F00_TEST_VALKEY_ADDR") == "" {
		t.Skip("requires disposable F00 Valkey")
	}
	db := openDedicatedDB(t, mustServerDSN(t), "f00_member_media")
	setupRegisterGlobals(t, db, false)
	initialize.RegisterTables()
	for _, statement := range []string{
		`INSERT INTO config(scope,name,value) VALUES ('user','vod_points_type','false'),('page_cache','enabled','true'),('site','url','"https://member.example"')`,
		`INSERT INTO user(id,name,status) VALUES (17,'consumer',1),(18,'other',1)`,
		`INSERT INTO user_group_map(user_id,group_id,sort) VALUES(17,2,0),(18,2,0)`,
		`INSERT INTO type(id,pid,mid,name,status) VALUES(1,0,1,'电影',1)`,
		`INSERT INTO vod(id,name,type_id,status,points_play) VALUES(42,'影片',1,1,5)`,
		`INSERT INTO player(code,status,is_parse) VALUES ('native',1,0)`,
		`INSERT INTO vod_play_source(id,vod_id,sid,flag) VALUES(1,42,1,'native')`,
		`INSERT INTO vod_play_url(vod_id,source_id,sid,nid,name,url) VALUES(42,1,1,1,'第一集','/upload/one.mp4'),(42,1,1,2,'第二集','/upload/two.mp4')`,
		`INSERT INTO content_unlock(user_id,mid,dimension,target_id,sid,nid) VALUES(17,'vod','play',42,1,1)`,
		`INSERT INTO payment_order(user_id,code,status,created_at) VALUES(17,'synthetic',1,NOW())`,
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	store := redis.NewClient(&redis.Options{Addr: os.Getenv("F00_TEST_VALKEY_ADDR"), DB: 11})
	defer store.Close()
	prefix := "f00:member:"
	service, err := pagewire.New(db, store, prefix, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, owner := range []bool{true, false} {
		uid := uint32(18)
		key := strings.Repeat("ef", 32)
		if owner {
			uid = 17
			key = strings.Repeat("ab", 32)
		}
		if err := tokens.NewValkeyStoreFromRedis(store, prefix).Set(t.Context(), key, uid); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{"/vod/player/42/1/1", "/vod/player/42/1/2", "/user/order-info"} {
			result, err := service.Resolve.Resolve(t.Context(), resolve.Request{Method: "GET", Host: "member.example", MemberToken: key, Path: path, Query: map[string][]string{"code": {"synthetic"}}})
			if err != nil {
				t.Fatal(err)
			}
			expected := owner && !strings.HasSuffix(path, "/2")
			if result.License != nil || (result.Page != nil) != expected || expected && !result.Page.NoStore {
				t.Errorf("%s owner=%t kind=%s status=%d", path, owner, result.Kind, result.Status)
			}
		}
	}
}

func TestSEOStartup(t *testing.T) {
	db := openDedicatedDB(t, mustServerDSN(t), "f00_seo")
	setupRegisterGlobals(t, db, false)
	initialize.RegisterTables()
	exec := func(sql string, args ...any) {
		t.Helper()
		if err := db.Exec(sql, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, table := range []string{"vod", "art", "manga"} {
		exec("INSERT INTO " + table + " (name,status,blurb,seo_title,seo_des,pic) VALUES ('Film',1,'Synopsis','saved','Manual','/cover.jpg')")
	}
	// Simulate MySQL stopping between individually committed ALTERs and
	// recording the migration. Retrying must preserve existing columns/data.
	exec("ALTER TABLE manga DROP COLUMN seo_des")
	exec("DELETE FROM schema_migrations WHERE version>=20261223000004")
	initialize.RegisterTables()
	assertLedger(t, db)
	for _, table := range []string{"vod", "art", "manga"} {
		var n int64
		want := "Manual"
		if table == "manga" {
			want = ""
		}
		if err := db.Table(table).Where("seo_title='saved' AND seo_des=?", want).Count(&n).Error; err != nil || n != 1 {
			t.Fatalf("%s: %d %v", table, n, err)
		}
	}
	if err := db.AutoMigrate(&sites.Site{}, &sites.Domain{}); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO config(scope,name,value) VALUES ('site','url','"https://seo.example:8443"'),('site','name','"Studio"'),('user','status','false'),('template','active','"default"'),('lang','enabled','["zh-Hans","en"]'),('ai_seo','template_inject','false')`)
	exec(`INSERT INTO theme_display_config(id,seos_json) VALUES(1,'{"detail_name":"Watch","detail_des":"New: ","detail_key":"Series"}')`)
	exec(`INSERT INTO config(scope,name,value) VALUES ('upload','protocol','"https"'),('upload','mode','"remote"'),('upload','remoteurl','"https://cdn.example/"'),('upload','img_key','"media[.]example"'),('upload','img_api','"/proxy?url="')`)
	exec(`INSERT INTO actor(name,status,content,blurb,pic) VALUES('Alex',1,'<p>Profile</p>','Short','/person.png'),('Image',1,'<p>Bio<img src="mac://media.example/a" onerror="bad"><img src="b.png"></p>','Short','mac://media.example/avatar')`)
	exec(`UPDATE vod SET content='<img src="vod.png">' WHERE id=1`)
	exec(`INSERT INTO actor_i18n(actor_id,lang,name) VALUES(1,'en','Alex')`)
	exec(`INSERT INTO vod_i18n(vod_id,lang,name,tag) VALUES(1,'en','Film','Translated')`)
	exec(`INSERT INTO vod(name,status,pwd,content) VALUES('Locked',1,'secret','hidden')`)
	exec(`INSERT INTO seo_ai_result(mid,rid,lang,title,description,status) VALUES(1,1,'en','Generated','English',2),(2,1,'en','Wrong','Wrong',1)`)
	for _, theme := range []string{"default", "kanju", "lulu"} {
		exec(`UPDATE config SET value=JSON_QUOTE(?) WHERE scope='template'`, theme)
		w, err := pagewire.New(db, nil, "", nil)
		if err == nil {
			read := func(path, etag string) resolve.Response {
				result, err := w.Resolve.Resolve(t.Context(), resolve.Request{Host: "seo.example", Method: "GET", Path: path, IfNoneMatch: etag})
				if err != nil {
					t.Fatal(err)
				}
				return result
			}
			for _, resource := range []string{"/pwa/manifest.json", "/pwa/sw.js", "/pwa/offline"} {
				first := read(resource, "")
				if first.Status != 200 || first.ETag == "" || len(first.Body) == 0 || first.License != nil {
					t.Fatalf("missing resource %s", resource)
				}
				if second := read(resource, "W/"+first.ETag); second.Status != 304 || len(second.Body) != 0 {
					t.Fatalf("weak etag: %s", resource)
				}
			}
			if robots := read("/api/robots", ""); !strings.Contains(string(robots.Body), "Sitemap:") {
				t.Fatal("robots lost sitemap")
			}
			if feed := read("/rss", ""); feed.Status != 200 || !strings.Contains(string(feed.Body), "Film") || strings.Contains(string(feed.Body), "Locked") {
				t.Fatalf("rss visibility %d", feed.Status)
			}
			if read("/rss/nope", "").Status != 404 || read("/zh-Hans/pwa/offline", "").Status != 404 {
				t.Fatal("resource routing")
			}
		}
		if err != nil {
			t.Fatal(err)
		}
		read := func(path string) *resolve.Page {
			t.Helper()
			r, err := w.Resolve.Resolve(context.Background(), resolve.Request{Method: "GET", Host: "seo.example", Path: path})
			if err != nil || r.Page == nil {
				t.Fatalf("%s %s: %s %d %v", theme, path, r.Kind, r.Status, err)
			}
			return r.Page
		}
		exec(`UPDATE config SET value='false' WHERE scope='ai_seo'`)
		v := read("/en/vod/1.html")
		locked, err := w.Resolve.Resolve(context.Background(), resolve.Request{Method: "GET", Host: "seo.example", Path: "/vod/2.html"})
		if err != nil || locked.Status != 403 || locked.Page != nil || locked.License != nil {
			t.Fatalf("locked detail: %+v %v", locked, err)
		}
		profile := read("/actor/2.html")
		if profile.Data.Actors.Actor.Pic != "https://media.example/avatar" || profile.Data.BodyHTML != `<p>Bio<img src="/proxy?url=https://media.example/a"><img src="https://cdn.example/b.png"></p>` {
			t.Fatalf("%s profile images: %+v", theme, profile.Data)
		}
		if v.Data.Cover != "/cover.jpg" || v.Data.BodyHTML != `<img src="https://cdn.example/vod.png">` {
			t.Fatalf("%s VOD images: %+v", theme, v.Data)
		}
		if !strings.HasSuffix(v.Keywords, "Translated") {
			t.Fatal(v.Keywords)
		}
		if v.Description != map[string]string{"default": "New: Synopsis", "kanju": "Manual", "lulu": "New: Manual"}[theme] {
			t.Fatalf("disabled %s: %+v", theme, v)
		}
		exec(`UPDATE config SET value='true' WHERE scope='ai_seo'`)
		v = read("/en/vod/1.html")
		if !strings.HasSuffix(v.Description, "English") || (v.DocumentTitle == "Generated") != (theme != "kanju") || strings.Contains(read("/vod/1.html").Description, "English") {
			t.Fatalf("enabled %s: %+v", theme, v)
		}
		for _, origin := range []string{"", "https://seo.example:8443"} {
			exec(`UPDATE config SET value=JSON_QUOTE(?) WHERE scope='site' AND name='url'`, origin)
			p := read("/en/actor/1.html")
			alts := p.Data.Actors.Alternates
			if p.Canonical != "/en/actor/1.html" || len(alts) != 2 ||
				alts[0] != (resolve.ActorAlternate{Lang: "zh-Hans", Href: "/actor/1.html"}) ||
				alts[1] != (resolve.ActorAlternate{Lang: "en", Href: p.Canonical}) {
				t.Fatalf("%s origin %q: canonical=%q alternates=%+v", theme, origin, p.Canonical, alts)
			}
			if origin == "" && (strings.Contains(p.Social, "/actor/") || strings.Contains(p.Social, "person.png")) {
				t.Fatalf("social addresses without site.url: %s", p.Social)
			}
			if origin != "" && theme != "kanju" && !strings.Contains(p.Social, origin+p.Canonical) {
				t.Fatalf("missing absolute social URL: %s", p.Social)
			}
		}
		a := read("/actor/1.html")
		if theme == "kanju" {
			if a.Social != "" || v.Social != "" {
				t.Fatal("kanju has no social_meta call")
			}
			continue
		}
		if !strings.Contains(a.Social, "Person") || !strings.Contains(v.Social, "https://seo.example:8443/en/vod/1.html") || !strings.Contains(v.Social, "https://seo.example:8443/cover.jpg") {
			t.Fatalf("social: %s %s", a.Social, v.Social)
		}
	}
}
