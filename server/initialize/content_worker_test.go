package initialize

import (
	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/content"
	"gorm.io/gorm"
)

func checkBatchCursor(t *testing.T, db *gorm.DB) {
	t.Helper()
	var tasks []content.Task
	if err := db.Find(&tasks).Error; err != nil || len(tasks) != 1 || tasks[0].Matched != 1 || tasks[0].Status != 0 {
		t.Fatalf("queued task: count=%d error=%v", len(tasks), err)
	}
	if err := content.ConsumeTask(t.Context(), db, global.GVA_REDIS, newContentInvalidator(db)); err != nil {
		t.Fatalf("content worker: %v", err)
	}
	if worked, err := content.RunTaskChunk(t.Context(), db, newContentInvalidator(db)); err != nil || worked {
		t.Fatalf("duplicate delivery: %v", err)
	}
	var task content.Task
	if err := db.First(&task, tasks[0].ID).Error; err != nil || task.Updated != 1 || task.Processed != 1 || task.CursorID != 1 || task.Status != 2 {
		t.Fatalf("task cursor: %d updated=%d err=%v", task.CursorID, task.Updated, err)
	}
}
func TestMeiliDisabledNoTraffic(t *testing.T) {
	db := openBizTestDB(t)
	var requests atomic.Int32
	endpoint := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) { requests.Add(1); writer.WriteHeader(500) }))
	defer endpoint.Close()
	address, err := url.Parse(endpoint.URL)
	if err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{"CREATE TABLE config (scope TEXT,name TEXT,value TEXT)", "CREATE TABLE art (id INTEGER PRIMARY KEY,status INTEGER)", "INSERT INTO art VALUES (1,0)", `INSERT INTO config VALUES ('meili','enabled','false'),('meili','host','"127.0.0.1"'),('meili','port','` + address.Port() + `')`} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	adapter := newMeiliSyncer(db)
	adapter.SyncMeili(t.Context(), 2, []int32{1})
	if requests.Load() != 0 {
		t.Fatal("disabled search sent a request")
	}
	if err := db.Exec("UPDATE config SET value='true' WHERE name='enabled'").Error; err != nil {
		t.Fatal(err)
	}
	adapter.SyncMeili(t.Context(), 2, []int32{1})
	if requests.Load() == 0 {
		t.Fatal("enabled search did not send deletion")
	}
}
