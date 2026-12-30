package initialize

import (
	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/objectstore"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"go.uber.org/zap"
)

func RustFSObjectStore() storage.ObjectStore {
	cfg := global.GVA_CONFIG.RustFS
	if !cfg.Enabled() {
		return nil
	}
	client, err := minio.New(cfg.Endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.AccessKeyID, cfg.AccessKeySecret, ""),
		Secure: cfg.UseSSL,
	})
	if err != nil {
		zap.L().Warn("rustfs object store init failed; channel nav falls back to preset seed", zap.Error(err))
		return nil
	}
	return objectstore.NewStore(client, cfg.Bucket)
}
