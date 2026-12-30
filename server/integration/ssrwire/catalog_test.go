package ssrwire

import (
	"fmt"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/initialize"
	"github.com/flipped-aurora/gin-vue-admin/server/router/internalpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/lifecycle"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/store"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/tokens"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachewrite"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagewire"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/redis/go-redis/v9"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func checkPublishedCatalog(t *testing.T, binary string) {
	db, err := gorm.Open(mysql.Open("root@tcp(127.0.0.1:3306)/public_wire?parseTime=true"))
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := db.Exec("CREATE TABLE IF NOT EXISTS sys_users(id BIGINT PRIMARY KEY, username VARCHAR(191))").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Connection(func(tx *gorm.DB) error {
		_, err := versionledger.New(versionledger.NewGormStore(tx)).Up(t.Context(), initialize.BusinessMigrations())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.NewMigrator(db).MigrateUp(t.Context(), &lifecycle.Plugin{Slug: "mpt"}); err != nil {
		t.Fatal(err)
	}
	tx := db.Begin()
	defer tx.Rollback()
	exec := func(sql string) {
		t.Helper()
		if err := tx.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO config(scope,name,value) VALUES ('user','status','false'),('site','url','"https://pages.example"'),('page_cache','enabled','true')`)
	exec(`INSERT INTO type(id,mid,name,en,status) VALUES (1,1,'频道','film',1),(2,2,'文章','news',1),(8,8,'演员','stars',1),(11,11,'网站','sites',1),(12,12,'漫画','books',1)`)
	for module, mid := range map[string]int{"vod": 1, "art": 2, "manga": 12, "actor": 8, "website": 11} {
		exec(fmt.Sprintf("INSERT INTO %s(id,type_id,name,status) VALUES(1,%d,'Sample%s',1)", module, mid, module))
	}
	exec(`UPDATE vod SET has_plot=1`)
	exec(`UPDATE art SET title='chapter',content='sample text'`)
	exec(`INSERT INTO manga_chapter(manga_id,sid,nid,name,pages) VALUES(1,1,1,'Chapter','["/upload/page.jpg"]')`)
	exec(`INSERT INTO role(id,vod_id,actor_id,name,status) VALUES(1,1,1,'Samplerole',1)`)
	exec(`INSERT INTO topic(id,name,status) VALUES(1,'Sampletopic',1)`)
	exec(`INSERT INTO live(id,name,status) VALUES(1,'Samplelive',1)`)
	exec(`INSERT INTO vod_plot(vod_id,nid,name,detail) VALUES(1,1,'Sampleplot','summary')`)
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379"})
	defer client.Close()
	prefix := fmt.Sprintf("catalog:%d:", time.Now().UnixNano())
	wiring, err := pagewire.New(tx, client, prefix, nil)
	if err != nil {
		t.Fatal(err)
	}
	fetch := func(path string) resolve.Response {
		t.Helper()
		target, err := url.Parse(path)
		if err != nil {
			t.Fatal(err)
		}
		response, err := wiring.Resolve.Resolve(t.Context(), resolve.Request{Host: "pages.example", Method: "GET", Path: target.Path, Query: target.Query()})
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		return response
	}
	for _, path := range strings.Fields("/vod/show /art/show /manga/show /role /actor /topic /website /plot/search /type/film /type/news /type/stars /type/sites /type/books") {
		response := fetch(path + "?wd=Sample")
		if path == "/plot/search" {
			if response.Page == nil || !response.Page.NoStore || response.License != nil || response.Page.Data.Query != "Sample" {
				t.Fatal("plot search must only return an uncached keyword result")
			}
		} else if response.Page == nil || response.License == nil || response.License.Query["wd"] != "Sample" {
			t.Fatalf("%s: missing licensed filter (%d)", path, response.Status)
		}
		data := response.Page.Data
		if len(data.Items) != 1 && (data.Actors == nil || len(data.Actors.Items) != 1) {
			t.Errorf("%s: missing item", path)
		}
	}
	if blocked := fetch("/zh-Hans/plot/search?wd=Other"); blocked.Status != 429 || blocked.Page != nil || blocked.License != nil {
		t.Fatal("plot search cooldown not shared across keywords and language prefixes")
	}
	if next := fetch("/plot/search?wd=Sample&page=2"); next.Page == nil || !next.Page.NoStore || next.License != nil {
		t.Fatal("pagination must bypass cooldown but not become cacheable")
	}
	if index := fetch("/plot?wd=Other"); index.License == nil || len(index.Page.Data.Items) != 1 || index.License.Query["wd"] != nil {
		t.Fatal("plot index must not perform a keyword search")
	}
	for _, path := range strings.Fields("/vod/1 /vod/role/1 /art/1 /art/1/1 /manga/1 /manga/1/1/1 /role/1 /actor/1 /topic/1 /website/1 /plot/1 /live/1") {
		if response := fetch(path); response.Page == nil || !strings.Contains(response.Page.Title, "Sample") {
			t.Errorf("%s: missing public detail (%d)", path, response.Status)
		}
	}
	if search := fetch("/search?wd=Sample"); search.Page == nil || len(search.Page.Data.Items) != 7 || search.License != nil {
		t.Fatal("seven-module search")
	}
	item := fetch("/search?wd=Sample&module=art").Page
	if item == nil || len(item.Data.Items) != 1 || item.Data.Items[0].URL != fetch("/art/1").Page.Canonical {
		t.Fatal("wrong article destination")
	}
	for _, module := range strings.Fields("vod art actor role topic website plot") {
		result := fetch("/zh-Hans/" + module + "/rss/1")
		if result.Page == nil || result.Page.Data.RSSModule != module || !result.Page.NoStore || !strings.HasPrefix(result.Page.Canonical, "https://pages.example/") || result.License != nil {
			t.Errorf("%s: missing private RSS projection", module)
		}
	}
	for _, theme := range []string{"default", "kanju", "lulu"} {
		t.Run(theme, func(t *testing.T) {
			exec(fmt.Sprintf(`INSERT INTO config(scope,name,value) VALUES ('template','active','"%s"') ON DUPLICATE KEY UPDATE value=VALUES(value)`, theme))
			pages, err := pagewire.New(tx, client, fmt.Sprintf("pages:%d:", time.Now().UnixNano()), nil)
			if err != nil {
				t.Fatal(err)
			}
			token := serviceToken("cd")
			api, err := internalpage.New(token, pages.Resolve, pages.Cache)
			if err != nil {
				t.Fatal(err)
			}
			listener := httptest.NewServer(api)
			t.Cleanup(listener.Close)
			process := startSSRProcess(t, binary, listener.URL, token)
			plotSearch := "http://" + process.addr + "/plot/search?wd=Sample"
			response, html := get(t, plotSearch, false)
			if response.StatusCode != 200 || !strings.Contains(response.Header.Get("Cache-Control"), "no-store") || !strings.Contains(html, "Samplevod") {
				t.Errorf("plot search: missing private results (%d)", response.StatusCode)
			}
			response, html = get(t, plotSearch, false)
			if response.StatusCode != 429 || response.Header.Get("Retry-After") != "3" || strings.Contains(html, "Samplevod") {
				t.Errorf("plot search: missing cooldown (%d)", response.StatusCode)
			}
			for _, module := range strings.Fields("vod actor role art manga topic website live plot") {
				for _, suffix := range []string{"", "/1"} {
					path := "/" + module + suffix
					response, html := get(t, "http://"+process.addr+path, false)
					if response.StatusCode != 200 || !strings.Contains(html, "Sample") {
						t.Errorf("%s: status %d, missing published item", path, response.StatusCode)
					}
				}
			}
		})
	}
	article := fetch("/art/1")
	if article.License == nil || !wiring.Cache.Write(t.Context(), cachewrite.Request{License: *article.License, Body: []byte("published"), Status: 200, ContentType: "text/html", Cacheable: true}).Written || fetch("/art/1").Kind != resolve.KindHit {
		t.Fatal("article replay")
	}
	exec(`UPDATE config SET value='true' WHERE scope='user' AND name='status'`)
	exec(`UPDATE user_group SET popedom='{"*":{"1":true,"2":false,"3":true}}' WHERE id=1`)
	if chapter := fetch("/manga/1/1/1"); chapter.Status != 403 || chapter.Page != nil || chapter.License != nil {
		t.Error("play permission substituted for chapter detail permission")
	}
	exec(`UPDATE user_group SET popedom='{"*":{"1":true,"2":true,"3":false}}' WHERE id=1`)
	if chapter := fetch("/manga/1/1/1"); chapter.Page == nil || len(chapter.Page.Data.Items) != 1 {
		t.Error("chapter incorrectly requires play permission")
	}
	exec(`INSERT INTO config(scope,name,value) VALUES ('user','manga_points_type','false')`)
	exec(`UPDATE manga SET points_detail=3 WHERE id=1`)
	if chapter := fetch("/manga/1/1/1"); chapter.Status != 403 || chapter.Page != nil || chapter.License != nil {
		t.Error("charged chapter opened without purchase")
	}
	exec(`UPDATE manga SET points_detail=0 WHERE id=1`)
	exec(`UPDATE user_group SET popedom='{}' WHERE id=1`)
	for _, path := range strings.Fields("/art/1 /art/1/1 /vod/1 /vod/copyright/1 /plot/1 /actor/1 /website/1 /manga/1/1/1 /type/news") {
		if result := fetch(path); result.Status != 403 || result.License != nil || result.Page != nil || len(result.Body) != 0 {
			t.Errorf("%s: expected permission denial before cache, got %s %d", path, result.Kind, result.Status)
		}
	}
	exec(`UPDATE config SET value='false' WHERE scope='user' AND name='status'`)
	exec(`UPDATE art SET status=0`)
	if result := fetch("/art/1"); result.Status != 404 || result.License != nil || len(result.Body) != 0 {
		t.Fatal("replayed withdrawn article")
	}
	exec(`INSERT INTO user(id,name,status) VALUES(17,'reader',1)`)
	member := strings.Repeat("ac", 32)
	if err := tokens.NewValkeyStoreFromRedis(client, prefix).Set(t.Context(), member, 17); err != nil {
		t.Fatal(err)
	}
	asMember := func(path string) resolve.Response {
		t.Helper()
		response, err := wiring.Resolve.Resolve(t.Context(), resolve.Request{Host: "pages.example", Method: "GET", Path: path, MemberToken: member})
		if err != nil {
			t.Fatal(err)
		}
		return response
	}
	t.Run("PaidArticle", func(test *testing.T) {
		exec(`INSERT INTO config(scope,name,value) VALUES ('user','art_points_type','false')`)
		exec(`UPDATE art SET status=1,title='One$$$Two',content='PaidOne$$$PaidTwo',points=0,points_detail=0 WHERE id=1`)
		free := fetch("/art/1/1")
		if free.License == nil || !wiring.Cache.Write(test.Context(), cachewrite.Request{License: *free.License, Body: []byte("PaidOne"), Status: 200, ContentType: "text/html", Cacheable: true}).Written || fetch("/art/1/1").Kind != resolve.KindHit {
			test.Fatal("expected a hot free page before pricing change")
		}
		exec(`UPDATE art SET points_detail=5 WHERE id=1`)
		exec(`INSERT INTO content_unlock(user_id,mid,dimension,target_id,sid,nid,points) VALUES(17,'art','view',1,1,0,5)`)
		for _, denied := range []resolve.Response{fetch("/art/1/1"), asMember("/art/1/2")} {
			if denied.Status != 403 || denied.Page != nil || denied.License != nil || len(denied.Body) != 0 {
				test.Error("unpaid page exposed content or cache permission")
			}
		}
		paid := asMember("/art/1/1")
		if paid.Page == nil || paid.Page.Data.BodyHTML != "PaidOne" || !paid.Page.NoStore || paid.License != nil {
			test.Error("buyer must get only the purchased page without a cache licence")
		}
		exec(`UPDATE config SET value='true' WHERE scope='user' AND name='art_points_type'`)
		if free := fetch("/art/1/2"); free.Page == nil || free.Page.Data.BodyHTML != "PaidTwo" {
			test.Error("whole-article pricing must ignore points_detail")
		}
	})
	t.Run("MPTMedia", func(test *testing.T) {
		exec(`INSERT INTO player(code,status) VALUES('direct',1)`)
		exec(`INSERT INTO downloader(code,status) VALUES('direct',1)`)
		for _, kind := range []string{"play", "down"} {
			exec(fmt.Sprintf(`INSERT INTO vod_%s_source(id,vod_id,sid,flag) VALUES(1,1,1,'direct')`, kind))
			exec(fmt.Sprintf(`INSERT INTO vod_%s_url(vod_id,source_id,sid,nid,name,url) VALUES(1,1,1,1,'Sample','/upload/test.mp4')`, kind))
		}
		exec(`INSERT INTO plugin(slug,status,hooks_snapshot) VALUES('mpt',2,'[]')`)
		exec(`INSERT INTO plugin_mpt_rule(id,scope_type,scope_id,points,status,created_at,updated_at) VALUES(1,'type',1,8,1,NOW(),NOW()),(2,'topic',1,5,1,NOW(),NOW())`)
		exec(`INSERT INTO content_relation(src_mid,src_id,dst_mid,dst_id) VALUES(3,1,1,1)`)
		exec(`INSERT INTO plugin_mpt_unlock(user_id,scope_type,scope_id,rule_id,points,created_at) VALUES(17,'type',1,1,8,NOW())`)
		if detail := fetch("/vod/1"); detail.Page == nil || detail.Page.Data.GateReason != "mpt" || !detail.Page.NoStore || detail.License != nil {
			test.Error("locked detail must not issue a shared licence")
		}
		paths := strings.Fields("/play/1/1/1 /down/1/1/1 /vod/player/1/1/1 /vod/downer/1/1/1")
		for _, path := range paths {
			for _, result := range []resolve.Response{fetch(path), asMember(path)} {
				if result.License != nil || len(result.Body) != 0 || (result.Page == nil && result.Status != 403) || (result.Page != nil && (result.Page.Data.GateReason != "mpt" || result.Page.Data.MediaURL != "" || result.Page.Data.MediaHref != "")) {
					test.Errorf("%s must require the winning topic unlock", path)
				}
			}
		}
		exec(`INSERT INTO plugin_mpt_unlock(user_id,scope_type,scope_id,rule_id,points,created_at) VALUES(17,'topic',1,2,5,NOW())`)
		exec(`UPDATE plugin_mpt_rule SET id=3 WHERE id=2`)
		for _, path := range paths[2:] {
			if guest := fetch(path); guest.Status != 403 || guest.Page != nil || guest.License != nil {
				test.Errorf("%s: guest inherited buyer unlock", path)
			}
			if paid := asMember(path); paid.Page == nil || !paid.Page.NoStore || paid.Page.Data.MediaURL != "/upload/test.mp4" || paid.License != nil {
				test.Errorf("%s: missing scope unlock", path)
			}
		}
		exec(`UPDATE plugin_mpt_rule SET status=0 WHERE scope_type='topic'`)
		if denied := fetch(paths[2]); denied.Status != 403 || denied.Page != nil {
			test.Error("category rule not enforced")
		}
		exec(`UPDATE plugin SET status=1 WHERE slug='mpt'`)
		if free := fetch(paths[2]); free.Page == nil || free.Page.Data.MediaURL != "/upload/test.mp4" {
			test.Error("disabled plugin restricted a free video")
		}
	})
}
