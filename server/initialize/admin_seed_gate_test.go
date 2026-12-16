package initialize

import (
	"context"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
)

// TestValidateAdminPassword 锁定「禁默认凭据」门控：空口令、GVA stock 缺省
// "123456" 与弱口令必须被拒，合法强口令放行。
func TestValidateAdminPassword(t *testing.T) {
	reject := []string{
		"",                            // 空口令
		"123456",                      // GVA stock 缺省（6 字节、无字母）
		"12345678",                    // 8 字节但无字母
		"password",                    // 无数字
		"a1",                          // 过短
		strings.Repeat("a", 73) + "1", // 超 72 字节
	}
	for _, p := range reject {
		if err := validateAdminPassword(p); err == nil {
			t.Fatalf("validateAdminPassword(%q) = nil, want error", p)
		}
	}
	accept := []string{
		"StrongPass1",
		"abcdef1g",
		"1a2b3c4d",
	}
	for _, p := range accept {
		if err := validateAdminPassword(p); err != nil {
			t.Fatalf("validateAdminPassword(%q) = %v, want nil", p, err)
		}
	}
}

// TestAdminSeedGateInitializeData 通过门控初始化器的实际 InitializeData 方法
// 验证装配路径：InitDB 上下文携带弱/空口令时返回错误（fail-closed），强口令放行。
func TestAdminSeedGateInitializeData(t *testing.T) {
	g := &adminSeedGate{}

	t.Run("reject_default_credentials", func(t *testing.T) {
		for _, p := range []string{"", "123456"} {
			ctx := context.WithValue(context.Background(), "adminPassword", p)
			if _, err := g.InitializeData(ctx); err == nil {
				t.Fatalf("InitializeData(adminPassword=%q) = nil, want error", p)
			}
		}
	})

	t.Run("missing_password_fails_closed", func(t *testing.T) {
		if _, err := g.InitializeData(context.Background()); err == nil {
			t.Fatal("InitializeData(no adminPassword in ctx) = nil, want error")
		}
	})

	t.Run("strong_password_passes_through", func(t *testing.T) {
		ctx := context.WithValue(context.Background(), "adminPassword", "StrongPass1")
		next, err := g.InitializeData(ctx)
		if err != nil {
			t.Fatalf("InitializeData(strong) = %v, want nil", err)
		}
		if next == nil {
			t.Fatal("InitializeData returned nil context")
		}
	})
}

// TestAdminSeedGateOrderBeforeStockUserSeed 锁定门控顺序：initOrderAdminSeedGate
// 必须早于 source/system 首个 seed（api=11）与 stock 用户 seed（user=15），这样
// InitDB 的 InitializeData 阶段门控最先执行、fail-closed 时 stock initUser 不运行。
func TestAdminSeedGateOrderBeforeStockUserSeed(t *testing.T) {
	if initOrderAdminSeedGate >= system.InitOrderSystem+1 {
		t.Fatalf("initOrderAdminSeedGate = %d, want < %d (before source/system api seed)", initOrderAdminSeedGate, system.InitOrderSystem+1)
	}
}
