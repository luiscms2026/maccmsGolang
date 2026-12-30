package initialize

import (
	"encoding/json"
	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"gorm.io/gorm"
	"net/http"
	"os"
	"testing"
	"time"
)

func setupAdminPublishing(t *testing.T) {
	cfg := &global.GVA_CONFIG.RustFS
	cfg.Endpoint = "127.0.0.1:9000"
	cfg.UseSSL = false
	cfg.Bucket = "admin-synthetic"
	cfg.AccessKeyID = "syntheticAdmin"
	cfg.AccessKeySecret = "syntheticOnlyForLoopback"
	if os.Getenv("ADMIN01_TEST_STACK") == "loopback" {
		client, err := minio.New(cfg.Endpoint, &minio.Options{Creds: credentials.NewStaticV4(cfg.AccessKeyID, cfg.AccessKeySecret, "")})
		if err != nil {
			t.Fatal(err)
		}
		if err := client.MakeBucket(t.Context(), cfg.Bucket, minio.MakeBucketOptions{}); err != nil {
			t.Fatal("synthetic RustFS setup failed")
		}
	}
}
func checkAdminSearch(t *testing.T, db *gorm.DB) {
	if err := db.Exec(`INSERT INTO config(scope,name,value) VALUES ('meili','index_uid',JSON_QUOTE('admin_synthetic')),('meili','enabled','true')`).Error; err != nil {
		t.Fatal(err)
	}
	syncer := newMeiliSyncer(db)
	wait := func(status int) {
		t.Helper()
		client := http.Client{Timeout: time.Second}
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			resp, err := client.Get("http://127.0.0.1:7700/indexes/admin_synthetic/documents/2_1")
			if err == nil {
				var doc struct {
					Name string `json:"name"`
				}
				decode := json.NewDecoder(resp.Body).Decode(&doc)
				resp.Body.Close()
				if resp.StatusCode == status && (status == 404 || decode == nil && doc.Name == "合成文章") {
					return
				}
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("Meili did not reach status %d", status)
	}
	syncer.SyncMeili(t.Context(), 2, []int32{1})
	wait(200)
	if err := db.Exec("UPDATE art SET status=0 WHERE id=1").Error; err != nil {
		t.Fatal(err)
	}
	syncer.SyncMeili(t.Context(), 2, []int32{1})
	wait(404)
}
