package initialize

import (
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
	router := newBizAssembly(t, db)
	const editorRole = uint(7812)
	id := bizSeedUser(t, db, "catalog-editor", 1, editorRole)
	token := bizIssueToken(t, id, editorRole, "catalog-editor")
	catalog := cmsadmin.AdminCatalog()
	mounted := make(map[permissions.Action]bool)
	for _, route := range router.Routes() {
		mounted[permissions.Action{Path: route.Path, Method: route.Method}] = true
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
			path := strings.ReplaceAll(action.Path, ":id", "1")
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
		for action := range mounted {
			if action.Method == "GET" && strings.HasPrefix(action.Path, "/admin/") && !strings.Contains(action.Path, ":") {
				if status := bizDo(router, action.Method, action.Path, super).Code; status != 200 {
					t.Errorf("empty MySQL list %s: %d", action.Path, status)
				}
			}
		}
	}
}
