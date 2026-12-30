package initialize

import (
	"fmt"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/meilisync"
)

func TestFrontendMeiliLifecycle(t *testing.T) {
	if os.Getenv("SSR_TEST_MEILI") != "1" {
		t.Skip("requires disposable loopback Meilisearch")
	}
	db := openBizTestDB(t)
	uid := fmt.Sprintf("synthetic_%d", time.Now().UnixNano())
	for _, statement := range []string{
		`CREATE TABLE config(scope TEXT,name TEXT,value TEXT)`,
		`INSERT INTO config VALUES('meili','enabled','true'),('meili','host','"127.0.0.1"'),('meili','port','7700')`,
		`CREATE TABLE art(id INTEGER PRIMARY KEY,status INTEGER,name TEXT,recycled_at DATETIME)`,
		`INSERT INTO art VALUES(1,1,'合成索引',NULL)`,
		`CREATE TABLE content_tag(mid INTEGER,rid INTEGER,tag_id INTEGER,sort INTEGER)`,
		`CREATE TABLE content_class(mid INTEGER,rid INTEGER,class_id INTEGER,sort INTEGER)`,
		`CREATE TABLE tag(id INTEGER,name TEXT)`, `CREATE TABLE class(id INTEGER,name TEXT)`,
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Exec(`INSERT INTO config VALUES ('meili','index_uid',?)`, fmt.Sprintf("%q", uid)).Error; err != nil {
		t.Fatal(err)
	}
	endpoint := "http://127.0.0.1:7700/indexes/" + uid + "/documents/" + meilisync.DocumentID(2, 1)
	client := http.Client{Timeout: time.Second}
	adapter := newMeiliSyncer(db)
	for _, expected := range []int{200, 404} {
		if expected == 404 {
			if err := db.Exec(`UPDATE art SET status=0`).Error; err != nil {
				t.Fatal(err)
			}
		}
		adapter.SyncMeili(t.Context(), 2, []int32{1})
		deadline := time.Now().Add(6 * time.Second)
		for {
			response, err := client.Get(endpoint)
			if err != nil {
				t.Fatal(err)
			}
			response.Body.Close()
			if response.StatusCode == expected {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("index status %d, want %d", response.StatusCode, expected)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
}
