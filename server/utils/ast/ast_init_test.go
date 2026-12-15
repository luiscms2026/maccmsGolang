package ast

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
)

func TestMain(m *testing.M) {
	// Injection and rollback rewrite their inputs, so never target the checkout.
	root, err := os.MkdirTemp("", "gva-ast-*")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(root)
	global.GVA_CONFIG.AutoCode.Root = root
	global.GVA_CONFIG.AutoCode.Server = "server"
	dst := filepath.Join(root, "server")
	if err := os.CopyFS(dst, os.DirFS("testdata")); err != nil {
		panic(err)
	}
	for _, name := range []string{
		"api/v1/enter.go", "api/v1/example/enter.go", "router/enter.go", "router/example/enter.go",
		"service/enter.go", "service/example/enter.go", "plugin/register.go",
		"initialize/gorm_biz.go", "initialize/router_biz.go",
	} {
		data, err := os.ReadFile(filepath.Join("../..", name))
		if err != nil {
			panic(err)
		}
		path := filepath.Join(dst, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			panic(err)
		}
		if err := os.WriteFile(path, data, 0644); err != nil {
			panic(err)
		}
	}
	m.Run()
}
