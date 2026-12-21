package core

import (
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/router/internalpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/objectstore"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagewire"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/initialize"
	mcpTool "github.com/flipped-aurora/gin-vue-admin/server/mcp"
	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"go.uber.org/zap"
)

func RunServer() {
	if global.GVA_CONFIG.System.UseRedis {
		initialize.Redis()
		if global.GVA_CONFIG.System.UseMultipoint {
			initialize.RedisList()
		}
	}

	if global.GVA_CONFIG.System.UseMongo {
		if err := initialize.Mongo.Initialization(); err != nil {
			zap.L().Error(fmt.Sprintf("%+v", err))
		}
	}

	if global.GVA_DB != nil {
		system.LoadAll()
	}

	// The internal listener is opt-in and never shares the admin/public engine.
	// It is wired to the real site/content/cache adapters (pagewire), never to
	// the F00 synthetic home: a missing database fails the listener explicitly.
	if token, enabled := os.LookupEnv("SSR_INTERNAL_SERVICE_TOKEN"); enabled {
		wiring, err := pagewire.New(global.GVA_DB, global.GVA_REDIS, "", rustfsObjectStore())
		if err != nil {
			zap.L().Fatal("internal page wiring failed", zap.Error(err))
			return
		}
		pages, err := internalpage.New(token, wiring.Resolve, wiring.Cache)
		if err != nil {
			zap.L().Fatal("invalid internal page configuration")
			return
		}
		internal := &http.Server{Addr: "127.0.0.1:8081", Handler: pages, ReadTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second}
		go func() {
			if err := internal.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				zap.L().Fatal("internal page listener failed", zap.Error(err))
			}
		}()
		defer internal.Close()
	}

	// schedule.run 消费者（v11 RunJob 等价）：真实生产装配，消费手动触发队列，把
	// run 推进终态并复位 schedule_lock。缺 DB/Valkey 时 fail-closed（记日志不启动），
	// 与 enqueuer 的 fail-closed 对称，绝不出现"触发 201 却永无消费者"的假成功。
	initialize.StartScheduleWorker()

	Router := initialize.Routers()
	address := fmt.Sprintf(":%d", global.GVA_CONFIG.System.Addr)
	mcpBaseURL := mcpTool.ResolveMCPServiceURL()

	fmt.Printf(`
	欢迎使用 gin-vue-admin
	当前版本:%s
	项目地址:https://github.com/flipped-aurora/gin-vue-admin
	插件市场:https://plugin.gin-vue-admin.com
	默认自动化文档地址:http://127.0.0.1%s/swagger/index.html
	MCP 独立服务请手动启动: go run ./cmd/mcp -config ./cmd/mcp/config.yaml
	默认MCP StreamHTTP地址:%s
	默认前端文件运行地址:http://127.0.0.1:8080
`, global.Version, address, mcpBaseURL)

	initServer(address, Router, 10*time.Minute, 10*time.Minute)
}

// rustfsObjectStore returns the D16a RustFS object-storage adapter when the
// rustfs config is present, or nil (the channel nav then falls back to the
// embedded preset seed). A failed client init is logged and degrades to nil,
// never a panic: the internal page listener must still serve pages without the
// published theme-design chrome.
func rustfsObjectStore() storage.ObjectStore {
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
