package ssrwire

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/router/internalpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagewire"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sites"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestPublicThemes(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "public.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&sites.Domain{}, &sites.Site{}); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`CREATE TABLE url_rule_history(id INTEGER PRIMARY KEY, type TEXT,old_template TEXT,replaced_at DATETIME)`,
		`CREATE TABLE plugin(slug TEXT,status INTEGER)`,
		`INSERT INTO plugin VALUES ('kanjutheme',2),('lulutheme',2)`,
		`CREATE TABLE config(scope TEXT,name TEXT,value JSON,updated_at DATETIME)`,
		`INSERT INTO config(scope,name,value) VALUES ('site','name','"合成站点"'),('user','status','false'),('url_rule','vod','"/movie/{id}.html"')`,
		`CREATE TABLE theme_display_config(id INTEGER,seos_json JSON,site_card_json JSON)`,
		`INSERT INTO theme_display_config VALUES(1,NULL,'{"apk_android_url":"/upload/sample.apk"}')`,
		`INSERT INTO config(scope,name,value) VALUES('plugin.lulutheme','ai_cases','[{"text":"合成案例","note":"合成提示","image":"/upload/image.jpg"}]')`,
		`CREATE TABLE plugin_kanjutheme_playlist(id INTEGER PRIMARY KEY,title TEXT,user_id INTEGER,visibility INTEGER,kind TEXT,is_system INTEGER,summary TEXT,cover TEXT,fav_count INTEGER,created_at DATETIME)`,
		`INSERT INTO plugin_kanjutheme_playlist VALUES (1,'公开片单',7,1,'movies',0,'概要','',3,NULL),(2,'private-source',7,0,'movies',0,'','',0,NULL)`,
		`CREATE TABLE plugin_kanjutheme_playlist_item(id INTEGER,playlist_id INTEGER,vod_id INTEGER,sort INTEGER)`,
		`INSERT INTO plugin_kanjutheme_playlist_item VALUES (1,1,42,1),(2,1,43,2)`,
		`CREATE TABLE plugin_kanjutheme_watch_calendar_item(id INTEGER,bucket_date TEXT,vod_id INTEGER,heat_score REAL,year INTEGER)`,
		`INSERT INTO plugin_kanjutheme_watch_calendar_item VALUES(1,'2026-01-05',42,1,2026)`,
		`CREATE TABLE type(id INTEGER PRIMARY KEY,pid INTEGER,mid INTEGER,status INTEGER,name TEXT,en TEXT,sort INTEGER,seo_des TEXT,seo_key TEXT)`,
		`INSERT INTO type VALUES(1,0,1,1,'频道甲','film',0,'',''),(2,0,1,0,'隐藏频道','hidden',0,'','')`,
		`CREATE TABLE vod(id INTEGER PRIMARY KEY,type_id INTEGER,type_id_1 INTEGER,name TEXT,sub TEXT,en TEXT,pic TEXT,pic_thumb TEXT,remarks TEXT,year INTEGER,area TEXT,lang TEXT,state TEXT,version TEXT,score REAL,hits INTEGER,hits_day INTEGER,hits_week INTEGER,hits_month INTEGER,is_end INTEGER,updated_at DATETIME,status INTEGER,recycled_at DATETIME,blurb TEXT,content TEXT,seo_title TEXT,seo_des TEXT,points INTEGER,points_play INTEGER,points_down INTEGER,try_see INTEGER,pwd TEXT,pwd_play TEXT,pwd_down TEXT,group_id INTEGER,copyright INTEGER)`,
		`ALTER TABLE vod ADD COLUMN jump_url TEXT DEFAULT ''`,
		`INSERT INTO config(scope,name,value) VALUES ('site','copyright_notice','"合成版权说明"')`,
		`INSERT INTO vod(id,type_id,name,status,blurb,content) VALUES (42,1,'合成影片',1,'影片概要','<p>合成正文</p>'),(43,2,'隐藏影片',1,'','')`,
		`CREATE TABLE gbook(id INTEGER,rid INTEGER,user_id INTEGER,name TEXT,content TEXT,reply TEXT,status INTEGER,created_at DATETIME)`,
		`INSERT INTO gbook VALUES (1,0,0,'作者','留言内容','回复',1,NULL),(2,0,0,'作者','private-source','',0,NULL)`,
		`CREATE TABLE comment(id INTEGER,mid INTEGER,rid INTEGER,pid INTEGER,user_id INTEGER,name TEXT,content TEXT,up INTEGER,down INTEGER,reply_count INTEGER,status INTEGER,created_at DATETIME)`,
		`INSERT INTO comment VALUES (1,1,42,0,0,'作者','评论内容',1,0,0,1,NULL)`,
		`CREATE TABLE content_tag(mid INTEGER,rid INTEGER,tag_id INTEGER,sort INTEGER)`,
		`CREATE TABLE tag(id INTEGER,name TEXT)`,
		`CREATE TABLE player(code TEXT,status INTEGER,is_parse INTEGER,parse_url TEXT)`,
		`INSERT INTO player VALUES ('direct',1,0,'')`,
		`CREATE TABLE play_server(code TEXT,status INTEGER)`,
		`CREATE TABLE vod_play_source(id INTEGER,vod_id INTEGER,sid INTEGER,flag TEXT,server TEXT)`,
		`INSERT INTO vod_play_source VALUES (3,42,1,'direct','')`,
		`CREATE TABLE vod_play_url(vod_id INTEGER,sid INTEGER,nid INTEGER,name TEXT,url TEXT,source_id INTEGER)`,
		`CREATE TABLE vod_down_source(id INTEGER,vod_id INTEGER,sid INTEGER,flag TEXT)`,
		`CREATE TABLE downloader(code TEXT,status INTEGER)`,
		`CREATE TABLE vod_down_url(vod_id INTEGER,sid INTEGER,nid INTEGER,name TEXT,url TEXT,source_id INTEGER)`,
		`INSERT INTO downloader VALUES ('file',1)`,
		`INSERT INTO vod_down_source VALUES (4,42,1,'file')`,
		`INSERT INTO vod_down_url VALUES(42,1,1,'合成下载','/upload/file.zip',4)`,
		`INSERT INTO vod_play_url VALUES (42,1,1,'合成首集','private-source',3),(42,1,3,'合成直连','/upload/clip.mp4',3)`,
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, module := range []string{"art", "manga", "actor", "role", "topic", "website"} {
		if err := db.Exec("CREATE TABLE " + module + " AS SELECT * FROM vod WHERE 0").Error; err != nil {
			t.Fatal(err)
		}
	}
	binary := buildSSRBinary(t, ssrModuleDir(t))
	if os.Getenv("SSR_TEST_CATALOG") == "loopback" {
		t.Run("PublishedCatalog", func(t *testing.T) { checkPublishedCatalog(t, binary) })
	}
	token := serviceToken("bc")
	for _, theme := range []string{"default", "kanju", "lulu"} {
		t.Run(theme, func(t *testing.T) {
			if err := db.Exec(`DELETE FROM config WHERE scope='template'`).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Exec(`INSERT INTO config(scope,name,value) VALUES ('template','active',?)`, `"`+theme+`"`).Error; err != nil {
				t.Fatal(err)
			}
			wiring, err := pagewire.New(db, nil, "", nil)
			if err != nil {
				t.Fatal(err)
			}
			engine, err := internalpage.New(token, wiring.Resolve, wiring.Cache)
			if err != nil {
				t.Fatal(err)
			}
			server := httptest.NewServer(engine)
			t.Cleanup(server.Close)
			process := startSSRProcess(t, binary, server.URL, token)
			if err := db.Exec(`UPDATE vod SET pwd_play='' WHERE id=42`).Error; err != nil {
				t.Fatal(err)
			}
			for _, test := range []struct {
				path   string
				status int
				want   string
			}{
				{"/", 200, `href="/movie/42.html"`}, {"/zh-Hans/vod", 200, "合成影片"}, {"/type/film", 200, "合成影片"}, {"/search?wd=合成", 200, "合成影片"},
				{"/vod/copyright/42", 200, "【合成影片】合成版权说明"}, {"/vod/copyright/43", 404, ""},
				{"/vod/42", 200, `rel="canonical" href="/movie/42.html"`}, {"/movie/42.html", 200, `href="/play/42/1/1.html"`}, {"/play/42/1/1.html", 200, "合成首集"},
				{"/gbook", 200, "留言内容"}, {"/comment?mid=1&rid=42", 200, "评论内容"}, {"/comment?mid=1&rid=43", 404, ""}, {"/ai-chat", 200, "AI"}, {"/user", 404, ""}, {"/en/vod", 404, ""}, {"/type/hidden", 404, ""}, {"/movie/43.html", 404, ""}, {"/play/42/1/2", 404, ""},
			} {
				response, body := get(t, "http://"+process.addr+test.path, false)
				if response.StatusCode != test.status || !strings.Contains(body, test.want) || strings.Contains(body, "隐藏影片") || strings.Contains(body, "private-source") {
					t.Errorf("%s: status %d, expected %d with %q and no private data", test.path, response.StatusCode, test.status, test.want)
				}
			}
			feed, xml := get(t, "http://"+process.addr+"/vod/rss/42", false)
			if feed.StatusCode != 200 || !strings.HasPrefix(feed.Header.Get("Content-Type"), "text/xml") || !strings.Contains(xml, "<title>合成影片</title>") || !strings.Contains(xml, "/movie/42.html") || strings.Contains(xml, "private-source") {
				t.Errorf("single content RSS status=%d", feed.StatusCode)
			}
			for path, fragment := range map[string]string{"/vod/player/42/1/3": `src="/upload/clip.mp4"`, "/vod/downer/42/1/1": `href="/upload/file.zip"`} {
				response, html := get(t, "http://"+process.addr+path, false)
				if response.StatusCode != 200 || !strings.Contains(html, fragment) || !strings.Contains(response.Header.Get("Cache-Control"), "no-store") {
					t.Errorf("direct %s: %d", path, response.StatusCode)
				}
			}
			if err := db.Exec(`UPDATE player SET status=0`).Error; err != nil {
				t.Fatal(err)
			}
			unavailable, html := get(t, "http://"+process.addr+"/vod/player/42/1/3", false)
			if unavailable.StatusCode != 404 || strings.Contains(html, "clip.mp4") {
				t.Fatal("disabled player exposed source")
			}
			if err := db.Exec(`UPDATE player SET status=1`).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Exec(`UPDATE player SET is_parse=1,parse_url='https://parser.example.invalid/?url='`).Error; err != nil {
				t.Fatal(err)
			}
			parsed, html := get(t, "http://"+process.addr+"/vod/player/42/1/3", false)
			if parsed.StatusCode != 200 || !strings.Contains(html, "<iframe") || !strings.Contains(html, "parser.example.invalid") {
				t.Fatal("missing authorized parser")
			}
			if err := db.Exec(`UPDATE player SET is_parse=0`).Error; err != nil {
				t.Fatal(err)
			}
			browserFirstScreen(t, process.addr)
			if theme == "kanju" || theme == "lulu" {
				paths := map[string]string{"/ai": "AI", "/ai/cases/43": "合成案例", "/ai/create/43": "AI", "/recommended": "合成影片"}
				if theme == "kanju" {
					paths = map[string]string{"/playlists/explore": "公开片单", "/playlists/1": "合成影片", "/updates?date=2026-01-05": "合成影片", "/download": "/upload/sample.apk", "/midnight-theater": "午夜剧场"}
					for route, status := range map[string]int{"/playlists/2": 404, "/midnight-theater/catalog": 403} {
						response, body := get(t, "http://"+process.addr+route, false)
						if response.StatusCode != status || strings.Contains(body, "private-source") {
							t.Fatalf("%s: %d", route, response.StatusCode)
						}
					}
				}
				for route, want := range paths {
					response, body := get(t, "http://"+process.addr+route, false)
					if response.StatusCode != 200 || !strings.Contains(body, want) || strings.Contains(body, "private-source") || strings.Contains(body, "隐藏影片") {
						t.Errorf("%s: %d missing %s or exposed hidden record", route, response.StatusCode, want)
					}
				}
			}
			if theme != "default" {
				links := []string{"/short-drama", "/short-drama/42"}
				if theme == "lulu" {
					links = append(links, "/series", "/series/42")
				}
				for _, path := range links {
					response, html := get(t, "http://"+process.addr+path, false)
					if response.StatusCode != 200 || !strings.Contains(html, "合成影片") || strings.Contains(html, "隐藏影片") {
						t.Errorf("%s: missing plugin content, status %d", path, response.StatusCode)
					}
				}
			}
			if err := db.Exec(`UPDATE vod SET pwd_play='private-source' WHERE id=42`).Error; err != nil {
				t.Fatal(err)
			}
			denied, html := get(t, "http://"+process.addr+"/play/42/1/1", false)
			if denied.StatusCode != 403 || strings.Contains(html, "private-source") {
				t.Fatal("locked episode not denied")
			}
		})
	}
}
