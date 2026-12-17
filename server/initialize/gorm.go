package initialize

import (
	"os"

	adapter "github.com/casbin/gorm-adapter/v3"
	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/model/example"
	"github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/plugin/announcement/model"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

func Gorm() *gorm.DB {
	switch global.GVA_CONFIG.System.DbType {
	case "mysql":
		global.GVA_ACTIVE_DBNAME = &global.GVA_CONFIG.Mysql.Dbname
		return GormMysql()
	case "pgsql":
		global.GVA_ACTIVE_DBNAME = &global.GVA_CONFIG.Pgsql.Dbname
		return GormPgSql()
	case "oracle":
		global.GVA_ACTIVE_DBNAME = &global.GVA_CONFIG.Oracle.Dbname
		return GormOracle()
	case "mssql":
		global.GVA_ACTIVE_DBNAME = &global.GVA_CONFIG.Mssql.Dbname
		return GormMssql()
	case "sqlite":
		global.GVA_ACTIVE_DBNAME = &global.GVA_CONFIG.Sqlite.Dbname
		return GormSqlite()
	default:
		global.GVA_ACTIVE_DBNAME = &global.GVA_CONFIG.Mysql.Dbname
		return GormMysql()
	}
}

func RegisterTables() {
	db := global.GVA_DB

	if !global.GVA_CONFIG.System.DisableAutoMigrate {
		err := db.AutoMigrate(

			system.SysApi{},
			system.SysIgnoreApi{},
			system.SysUser{},
			system.SysBaseMenu{},
			system.JwtBlacklist{},
			system.SysAuthority{},
			system.SysDictionary{},
			system.SysOperationRecord{},
			system.SysAutoCodeHistory{},
			system.SysAIWorkflowSession{},
			system.SysDictionaryDetail{},
			system.SysBaseMenuParameter{},
			system.SysBaseMenuBtn{},
			system.SysAuthorityBtn{},
			system.SysAutoCodePackage{},
			system.SysExportTemplate{},
			system.Condition{},
			system.JoinTemplate{},
			system.SysParams{},
			system.SysVersion{},
			system.SysError{},
			system.SysApiToken{},
			system.SysLoginLog{},
			adapter.CasbinRule{},

			example.ExaFile{},
			example.ExaCustomer{},
			example.ExaFileChunk{},
			example.ExaFileUploadAndDownload{},
			example.ExaAttachmentCategory{},
			model.Info{},
		)
		if err != nil {
			global.GVA_LOG.Error("register table failed", zap.Error(err))
			os.Exit(1)
		}

		err = bizModel()
		if err != nil {
			global.GVA_LOG.Error("register biz_table failed", zap.Error(err))
			os.Exit(1)
		}
	} else {
		global.GVA_LOG.Info("auto-migrate is disabled, skipping GVA/biz AutoMigrate (versioned migrations still apply)")
	}

	// 版本化迁移（F00 版本账本）：业务表（open_app/admin_audit/sys_users.username
	// UK）由 versionledger 显式 DDL 管理，与 AutoMigrate 开关无关——DisableAutoMigrate
	// 只关 GVA/biz AutoMigrate，不关项目自己的版本化迁移。幂等：重启/重载重放 0
	// 增量。
	if _, err := runSchemaMigrations(db, businessMigrations()); err != nil {
		global.GVA_LOG.Error("versioned schema migrations failed", zap.Error(err))
		os.Exit(1)
	}

	global.GVA_LOG.Info("register table success")
}
