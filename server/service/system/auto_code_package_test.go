package system

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	model "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
)

func setupAutoCode(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	oldDB, oldConfig := global.GVA_DB, global.GVA_CONFIG.AutoCode
	t.Cleanup(func() { global.GVA_DB, global.GVA_CONFIG.AutoCode = oldDB, oldConfig })
	cfg := &global.GVA_CONFIG.AutoCode
	cfg.Root, cfg.Server, cfg.Web = root, "server", "web"
	cfg.Module = "github.com/flipped-aurora/gin-vue-admin/server"
	for _, kind := range []string{"plugin", "package"} {
		if err := os.CopyFS(filepath.Join(root, "server/resource", kind), os.DirFS("../../resource/"+kind)); err != nil {
			t.Fatal(err)
		}
	}
	db, err := gorm.Open(sqlite.Open(filepath.Join(root, "test.db")))
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	if err := db.AutoMigrate(&model.SysAutoCodePackage{}, &model.SysAutoCodeHistory{}); err != nil {
		t.Fatal(err)
	}
	global.GVA_DB = db
}

func Test_autoCodePackage_Create(t *testing.T) {
	setupAutoCode(t)
	type args struct {
		ctx  context.Context
		info *request.SysAutoCodePackageCreate
	}
	tests := []struct {
		name    string
		args    args
		wantErr bool
	}{
		{
			name: "测试 package",
			args: args{
				ctx: context.Background(),
				info: &request.SysAutoCodePackageCreate{
					Template:    "package",
					PackageName: "gva",
				},
			},
			wantErr: false,
		},
		{
			name: "测试 plugin",
			args: args{
				ctx: context.Background(),
				info: &request.SysAutoCodePackageCreate{
					Template:    "plugin",
					PackageName: "gva",
				},
			},
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := &autoCodePackage{}
			if err := a.Create(tt.args.ctx, tt.args.info); (err != nil) != tt.wantErr {
				t.Errorf("Create() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func Test_autoCodePackage_templates(t *testing.T) {
	setupAutoCode(t)
	type args struct {
		ctx       context.Context
		entity    model.SysAutoCodePackage
		info      request.AutoCode
		isPackage bool
	}
	tests := []struct {
		name    string
		args    args
		wantErr bool
	}{
		{
			name: "测试1",
			args: args{
				ctx: context.Background(),
				entity: model.SysAutoCodePackage{
					Desc:        "描述",
					Label:       "展示名",
					Template:    "plugin",
					PackageName: "preview",
				},
				info: request.AutoCode{
					GenerateServer:  true,
					Abbreviation:    "user",
					HumpPackageName: "user",
				},
				isPackage: false,
			},
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &autoCodePackage{}
			gotCode, gotEnter, gotCreates, err := s.templates(tt.args.ctx, tt.args.entity, tt.args.info, tt.args.isPackage)
			if (err != nil) != tt.wantErr {
				t.Errorf("templates() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if len(gotCode) == 0 || len(gotEnter) == 0 {
				t.Errorf("expected templates and AST entries, got %d and %d (creates %d)", len(gotCode), len(gotEnter), len(gotCreates))
			}
		})
	}
}
