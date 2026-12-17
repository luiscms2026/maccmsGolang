package safety

import (
	"context"
	"errors"
	"testing"
	"time"
)

func checkupClock() time.Time {
	return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
}

func findItem(t *testing.T, items []CheckupItem, id string) CheckupItem {
	t.Helper()
	for _, it := range items {
		if it.ID == id {
			return it
		}
	}
	t.Fatalf("checkup item %q not found", id)
	return CheckupItem{}
}

// TestCheckupSecretLevels 锁定五个 secret 的空/占位/已配置三级判定（V45853）。
func TestCheckupSecretLevels(t *testing.T) {
	cfg := NewMemoryConfig()
	cfg.SecretValues = map[string]string{
		"db_password":      "",
		"cache_password":   "CHANGE_ME",
		"s3_key":           "real-key",
		"s3_secret":        "real-secret",
		"meili_master_key": "",
	}
	svc := NewCheckupService(cfg, WithCheckupClock(checkupClock))

	items := svc.Report("https")

	got := findItem(t, items, "secret_db_password")
	if got.Level != LevelRisk || got.Value != "empty" {
		t.Fatalf("secret_db_password = level %q value %v; want risk/empty", got.Level, got.Value)
	}

	got = findItem(t, items, "secret_cache_password")
	if got.Level != LevelWarn || got.Value != "placeholder" {
		t.Fatalf("secret_cache_password = level %q value %v; want warn/placeholder", got.Level, got.Value)
	}

	got = findItem(t, items, "secret_s3_key")
	if got.Level != LevelOK || got.Value != "set" {
		t.Fatalf("secret_s3_key = level %q value %v; want ok/set", got.Level, got.Value)
	}

	// 明文绝不回显：任何 suggestion/value 里都不该出现真实值。
	for _, it := range items {
		if it.Suggestion != "" && containsStr(it.Suggestion, "real-key") {
			t.Fatalf("secret leaked into suggestion: %q", it.Suggestion)
		}
	}

	// meili 为空是 warn（不是 risk）。
	got = findItem(t, items, "secret_meili_master_key")
	if got.Level != LevelWarn || got.Value != "empty" {
		t.Fatalf("secret_meili_master_key = level %q value %v; want warn/empty", got.Level, got.Value)
	}
}

// TestCheckupWiredBooleanItems 锁定接入运行时行为的布尔开关关闭时报 warn 且可修
// （V45853）。
func TestCheckupWiredBooleanItems(t *testing.T) {
	cfg := NewMemoryConfig()
	cfg.SecurityScope = map[string]any{
		"admin_audit_enabled":     false,
		"anti_scrape_api_enabled": true,
	}
	svc := NewCheckupService(cfg, WithCheckupClock(checkupClock))

	got := findItem(t, svc.Report(""), "security_admin_audit_enabled")
	if got.Level != LevelWarn || !got.Fixable || got.FixAction != "enable_audit" {
		t.Fatalf("security_admin_audit_enabled = %+v; want warn/fixable/enable_audit", got)
	}

	got = findItem(t, svc.Report(""), "security_anti_scrape_api_enabled")
	if got.Level != LevelOK {
		t.Fatalf("security_anti_scrape_api_enabled = level %q; want ok", got.Level)
	}
}

// TestCheckupCSPMode 锁定 csp_mode 三态（V45853）。
func TestCheckupCSPMode(t *testing.T) {
	cfg := NewMemoryConfig()
	cfg.SecurityScope = map[string]any{"csp_mode": "report_only"}
	svc := NewCheckupService(cfg, WithCheckupClock(checkupClock))

	got := findItem(t, svc.Report(""), "security_csp_mode")
	if got.Level != LevelWarn || !got.Fixable || got.FixAction != "enable_csp" {
		t.Fatalf("security_csp_mode = %+v; want warn/fixable/enable_csp", got)
	}

	cfg.SecurityScope["csp_mode"] = "enforce"
	got = findItem(t, svc.Report(""), "security_csp_mode")
	if got.Level != LevelOK {
		t.Fatalf("security_csp_mode(enforce) = level %q; want ok", got.Level)
	}
}

// TestCheckupCryptoSecret 锁定审计加密密钥为空的三态（V45853）。
func TestCheckupCryptoSecret(t *testing.T) {
	cfg := NewMemoryConfig()
	cfg.SecurityScope = map[string]any{
		"admin_audit_enabled":       true,
		"admin_audit_encrypt":       true,
		"admin_audit_crypto_secret": "",
	}
	svc := NewCheckupService(cfg, WithCheckupClock(checkupClock), WithCheckupRandomHex(func() string { return "deadbeef" }))

	got := findItem(t, svc.Report(""), "secret_admin_audit_crypto_secret")
	if got.Level != LevelRisk || got.Value != "empty" || got.FixAction != actionGenerateCryptoSecret {
		t.Fatalf("secret_admin_audit_crypto_secret = %+v; want risk/empty/generate", got)
	}

	cfg.SecurityScope["admin_audit_crypto_secret"] = "some-hex"
	got = findItem(t, svc.Report(""), "secret_admin_audit_crypto_secret")
	if got.Level != LevelOK || got.Value != "set" {
		t.Fatalf("secret_admin_audit_crypto_secret(set) = %+v; want ok/set", got)
	}
}

// TestCheckupFixUnknownAction 锁定 action 不在白名单一律 422（V45892 反例）。
func TestCheckupFixUnknownAction(t *testing.T) {
	cfg := NewMemoryConfig()
	svc := NewCheckupService(cfg, WithCheckupClock(checkupClock))

	if _, err := svc.Fix(context.Background(), "totally_unknown", 7); !errors.Is(err, ErrSafetyFixActionUnknown) {
		t.Fatalf("Fix(unknown) = %v; want ErrSafetyFixActionUnknown", err)
	}
	if Code(ErrSafetyFixActionUnknown) != CodeSafetyFixActionUnknown {
		t.Fatalf("Code = %q", Code(ErrSafetyFixActionUnknown))
	}
}

// TestCheckupFixOnlySubmittedField 锁定 fix 只改提交字段：只把 target 键（且仅
// 当原值与目标值不同）交给 UpdateSecurity，不写整个 scope（V45892）。
func TestCheckupFixOnlySubmittedField(t *testing.T) {
	cfg := NewMemoryConfig()
	cfg.SecurityScope = map[string]any{
		"admin_audit_enabled":     false,
		"anti_scrape_api_enabled": true, // 已在目标值
		"csp_mode":                "report_only",
	}
	svc := NewCheckupService(cfg, WithCheckupClock(checkupClock))

	res, err := svc.Fix(context.Background(), "enable_audit", 7)
	if err != nil {
		t.Fatalf("Fix = %v", err)
	}
	if res.ConfigKey == nil || *res.ConfigKey != "admin_audit_enabled" {
		t.Fatalf("ConfigKey = %v; want admin_audit_enabled", res.ConfigKey)
	}
	if len(res.Changed) != 1 || res.Changed[0] != "admin_audit_enabled" {
		t.Fatalf("Changed = %v; want [admin_audit_enabled]", res.Changed)
	}
	patch := cfg.LastPatch()
	if len(patch) != 1 {
		t.Fatalf("UpdateSecurity patch = %v; want exactly one key", patch)
	}
	if patch["admin_audit_enabled"] != true {
		t.Fatalf("patch[admin_audit_enabled] = %v; want true", patch["admin_audit_enabled"])
	}
	if res.Value != true {
		t.Fatalf("Value = %v; want true", res.Value)
	}
	if res.FixedBy != 7 {
		t.Fatalf("FixedBy = %d; want 7", res.FixedBy)
	}
}

// TestCheckupFixAliasAndNoop 锁定别名 enable_headers→enable_headers_baseline 与
// 「已是目标值时不写、changed 为空」（V45892）。
func TestCheckupFixAliasAndNoop(t *testing.T) {
	cfg := NewMemoryConfig()
	cfg.SecurityScope = map[string]any{
		"headers_baseline_enabled": true, // 已是目标值
	}
	svc := NewCheckupService(cfg, WithCheckupClock(checkupClock))

	res, err := svc.Fix(context.Background(), "enable_headers", 3)
	if err != nil {
		t.Fatalf("Fix = %v", err)
	}
	if res.ConfigKey == nil || *res.ConfigKey != "headers_baseline_enabled" {
		t.Fatalf("ConfigKey = %v; want headers_baseline_enabled", res.ConfigKey)
	}
	if len(res.Changed) != 0 {
		t.Fatalf("Changed = %v; want empty (already set)", res.Changed)
	}
	if got := cfg.LastPatch(); len(got) != 0 {
		t.Fatalf("UpdateSecurity should not be called when nothing changed; got %v", got)
	}
}

func containsStr(haystack, needle string) bool {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}
