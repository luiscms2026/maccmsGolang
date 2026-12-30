package initialize

import (
	"bytes"
	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/bufferflush"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/router/cmsadmin"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"gorm.io/gorm"
)

func checkContentAdminRoutes(t *testing.T, db *gorm.DB) {
	setupBizGlobals(t, db)
	setupAdminPublishing(t)
	router := newBizAssembly(t, db)
	const editorRole = uint(7812)
	id := bizSeedUser(t, db, "catalog-editor", 1, editorRole)
	token := bizIssueToken(t, id, editorRole, "catalog-editor")
	catalog := cmsadmin.AdminCatalog()
	mounted := make(map[permissions.Action]bool)
	for _, route := range router.Routes() {
		path := strings.ReplaceAll(route.Path, "/*relpath", "/*")
		mounted[permissions.Action{Path: path, Method: route.Method}] = true
	}
	for _, name := range catalog.Names() {
		point, _ := catalog.Point(name)
		if point.Menu != "cmsadmin" {
			continue
		}
		for _, action := range point.Actions {
			if !mounted[action] {
				t.Errorf("%s: not mounted: %v", name, action)
				continue
			}
			path := strings.NewReplacer(":id", "1", ":lang", "en", ":dir", "synthetic", ":name", "banner", "/*", "/file.twig").Replace(action.Path)
			if status := bizDo(router, action.Method, path, token).Code; status != http.StatusForbidden {
				t.Errorf("%s: %v without grant: got %d", name, action, status)
			}
		}
	}
	grant, err := catalog.Resolve([]string{"art.create", "admin.read"})
	if err != nil {
		t.Fatal(err)
	}
	bizSeedRules(t, db, grant.ToCasbinRules(strconv.Itoa(int(editorRole))))
	if bizDo(router, "POST", "/admin/arts", token).Code != 422 || bizDo(router, "POST", "/admin/roles", token).Code != 403 {
		t.Fatal("art.create did not isolate the write grant")
	}
	response := bizDo(router, "GET", "/admin/permissions", token)
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"art.create"`) {
		t.Fatal("permission endpoint does not expose the grant catalog")
	}
	if os.Getenv("ADMIN01_TEST_STACK") == "loopback" {
		bizSeedSuperRole(t, db)
		admin := bizSeedUser(t, db, "content-admin", 1, bizSuperAuthorityID)
		super := bizIssueToken(t, admin, bizSuperAuthorityID, "content-admin")
		if err := db.Exec("INSERT INTO type (id,mid,pid) VALUES (10,2,0)").Error; err != nil {
			t.Fatal(err)
		}
		post := func(path, body string, want int) {
			request := httptest.NewRequest("POST", "/admin/"+path, strings.NewReader(body))
			request.Header.Set("x-token", super)
			request.Header.Set("Content-Type", "application/json")
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, request)
			if recorder.Code != want {
				t.Fatalf("POST %s: got %d, want %d", path, recorder.Code, want)
			}
		}
		post("arts", `{"type_id":10,"name":" 合成文章 ","pages":[{"title":"T","note":"","content":"正文"}],"i18n":{"en":{"name":"Sample"}}}`, 200)
		post("arts/batch", `{"ids":[1],"set":{"status":1}}`, 200)
		post("topics/batch", `{"ids":[1],"set":{"type_id":10}}`, 422)
		var count int64
		err = db.Table("art").Joins("JOIN art_i18n tr ON tr.art_id=art.id").Where("art.status=1 AND art.name=? AND tr.name=?", "合成文章", "Sample").Count(&count).Error
		if err != nil || count != 1 {
			t.Fatalf("article translation and batch write: count=%d err=%v", count, err)
		}
		post("classes", `{"name":"合成类","mid":2}`, 200)
		if err := db.Exec("INSERT INTO comment (id,status,content) VALUES (1,0,'sample')").Error; err != nil {
			t.Fatal(err)
		}
		post("comments/audit", `{"ids":[1]}`, 200)
		post("comments/audit", `{"ids":[]}`, 422)
		if err := db.Table("comment").Where("id=1 AND status=1").Count(&count).Error; err != nil || count != 1 {
			t.Fatal("comment approval was not persisted")
		}
		if err := db.Exec("INSERT INTO comment (id,pid,user_id,status,content) VALUES (2,0,10,1,'parent'),(3,2,11,0,'reply')").Error; err != nil {
			t.Fatal(err)
		}
		post("comments/audit", `{"ids":[3]}`, 200)
		post("comments/audit", `{"ids":[3]}`, 200)
		if err := db.Table("notify").Where("(user_id=10 AND type='comment.reply') OR (user_id=11 AND type='comment.approved')").Count(&count).Error; err != nil || count != 2 {
			t.Fatalf("approval notifications %d: %v", count, err)
		}
		flush := bufferflush.New(bufferflush.DefaultRegistry(), db, global.GVA_REDIS, "")
		if _, err := flush.Flush(t.Context(), "comment_reply_count"); err != nil {
			t.Fatal(err)
		}
		if err := db.Table("comment").Where("id=2 AND reply_count=1").Count(&count).Error; err != nil || count != 1 {
			t.Fatal("approval reply counter did not drain once")
		}

		if err := db.Exec("INSERT INTO config (scope,name,value) VALUES ('site','url',JSON_QUOTE('https://synthetic.invalid'))").Error; err != nil {
			t.Fatal(err)
		}
		store := RustFSObjectStore()
		builder := newAdminSitemap(db, store)
		if items, err := builder.Build(t.Context()); err != nil || len(items) == 0 {
			t.Fatalf("sitemap: %v count %d", err, len(items))
		}
		post("arts/batch", `{"filter":{"type_id":10},"set":{"level":3},"dry_run":true}`, 200)
		post("arts/batch", `{"filter":{"type_id":10},"set":{"level":3}}`, 200)
		post("arts/batch", `{"filter":{"unknown":1},"set":{"level":3}}`, 422)
		checkBatchCursor(t, db)
		checkAdminSearch(t, db)
		var upload bytes.Buffer
		writer := multipart.NewWriter(&upload)
		part, err := writer.CreateFormFile("file", "synthetic.csv")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write([]byte("art_id,art_name,type_id\n1,校验导入,10\n")); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest("POST", "/admin/arts/import", &upload)
		request.Header.Set("x-token", super)
		request.Header.Set("Content-Type", writer.FormDataContentType())
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		if recorder.Code != 200 || !strings.Contains(recorder.Body.String(), `"updated":1`) {
			t.Fatal("article import did not update")
		}
		if err := db.Table("art_i18n").Where("art_id=1 AND lang='en' AND name='Sample'").Count(&count).Error; err != nil || count != 1 {
			t.Fatal("import changed translation")
		}
		export := bizDo(router, "GET", "/admin/arts/export", super)
		if export.Code != 200 || !strings.Contains(export.Body.String(), "校验导入") {
			t.Fatal("export mismatch")
		}
		if err := db.Table("admin_audit").Where("action='art/export' AND admin_id=?", admin).Count(&count).Error; err != nil || count != 1 {
			t.Fatal("export audit missing")
		}
		if err := db.Exec("INSERT INTO danmaku (id,status,text) VALUES (1,1,'synthetic')").Error; err != nil {
			t.Fatal(err)
		}
		post("danmaku/block", `{"ids":[1]}`, 200)
		if err := db.Table("danmaku").Where("id=1 AND status=0").Count(&count).Error; err != nil || count != 1 {
			t.Fatal("danmaku block not persisted")
		}

		checkPublishingAndSettings(t, db, router, super, token)
		for action := range mounted {
			if action.Method == "GET" && strings.HasPrefix(action.Path, "/admin/") && !strings.Contains(action.Path, ":") {
				if status := bizDo(router, action.Method, action.Path, super).Code; status != 200 {
					t.Errorf("empty MySQL list %s: %d", action.Path, status)
				}
			}
		}
	}
}
