// Scope definitions for the seven remaining D01 core config scopes
// (site/lang/template/mail/sms/ai/security). Each is a *settings.Scope built
// from settings.NewScope/Field, mirroring v11 ConfigService::SCOPES
// (app/common/service/ConfigService.php:158–2433). This package only declares
// the whitelist (field names, types, secrets, defaults); it never wires the
// scopes into a settings.Definition or settings.Service — that is the
// integrator's job.
package configschema

import "github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/settings"

// numPtr returns a pointer to v for Field Min/Max bounds (the settings.Field
// Min/Max are *float64). This package owns its own copy rather than importing
// the settings package's unexported helper.
func numPtr(v float64) *float64 { return &v }

// langCeiling is the 9-language whitelist (v11 config/lang.php
// `allow_lang_list`), also the v11 runtime default for `lang.enabled`
// (ConfigService::langCeilingDefault). It lives here so LangScope's default and
// validateLang share one source.
var langCeiling = []string{"zh-Hans", "zh-Hant", "en", "ja", "ko", "de", "es", "fr", "pt"}

// SiteScope returns the `site` config scope (27 fields), mirroring v11
// SCOPES['site']. The publish_* block (publish_status/permanent_text/
// permanent_url/links/groups) backs the 18W publish gate whose cross-field
// consistency is enforced by Validate. Field order follows the v11 definition
// order so admin output stays stable.
func SiteScope() *settings.Scope {
	return settings.NewScope("site",
		settings.Field{Name: "name", Type: settings.TypeString, MaxLen: 100, Default: "maccms"},
		settings.Field{Name: "url", Type: settings.TypeURL, MaxLen: 255, Default: ""},
		settings.Field{Name: "icp", Type: settings.TypeString, MaxLen: 100, Default: ""},
		settings.Field{Name: "copyright", Type: settings.TypeString, MaxLen: 200, Default: ""},
		settings.Field{Name: "maintenance", Type: settings.TypeBool, Default: false},
		settings.Field{Name: "close_reason", Type: settings.TypeString, MaxLen: 500, Default: ""},
		settings.Field{Name: "install_dir", Type: settings.TypeString, MaxLen: 100, Default: "/"},
		settings.Field{Name: "mainland_ip_limit", Type: settings.TypeInt, Min: numPtr(0), Max: numPtr(2), Default: int64(0)},
		settings.Field{Name: "mob_status", Type: settings.TypeInt, Min: numPtr(0), Max: numPtr(2), Default: int64(0)},
		settings.Field{Name: "copyright_status", Type: settings.TypeInt, Min: numPtr(0), Max: numPtr(4), Default: int64(1)},
		settings.Field{Name: "copyright_notice", Type: settings.TypeString, MaxLen: 500, Default: "该视频由于版权限制，暂不提供播放。"},
		settings.Field{Name: "polyfill", Type: settings.TypeBool, Default: false},
		settings.Field{Name: "plugin_domain_deploy", Type: settings.TypeBool, Default: false},
		settings.Field{Name: "keywords", Type: settings.TypeString, MaxLen: 200, Default: ""},
		settings.Field{Name: "description", Type: settings.TypeString, MaxLen: 300, Default: ""},
		settings.Field{Name: "qq", Type: settings.TypeString, MaxLen: 20, Default: ""},
		settings.Field{Name: "email", Type: settings.TypeString, MaxLen: 100, Default: ""},
		// multiline_string → TypeString (settings has no multiline type; same
		// mapping as settings.PayScope's PEM keys).
		settings.Field{Name: "analytics_code", Type: settings.TypeString, MaxLen: 10000, Default: ""},
		settings.Field{Name: "publish_status", Type: settings.TypeBool, Default: false},
		settings.Field{Name: "publish_permanent_text", Type: settings.TypeString, MaxLen: 200, Default: ""},
		settings.Field{Name: "publish_permanent_url", Type: settings.TypeURL, MaxLen: 255, Default: ""},
		// multiline_string → TypeString.
		settings.Field{Name: "publish_links", Type: settings.TypeString, MaxLen: 4000, Default: ""},
		// JSON string ([] of groups), v11 type string.
		settings.Field{Name: "publish_groups", Type: settings.TypeString, MaxLen: 120000, Default: "[]"},
		settings.Field{Name: "site_logo", Type: settings.TypeURL, MaxLen: 500, Default: ""},
		settings.Field{Name: "site_waplogo", Type: settings.TypeURL, MaxLen: 500, Default: ""},
		settings.Field{Name: "site_app_launch_image", Type: settings.TypeURL, MaxLen: 500, Default: ""},
		// string_list → TypeString (settings has no list type; the default is
		// the v11 empty array). Validate reads the list directly from the patch.
		settings.Field{Name: "site_banner", Type: settings.TypeString, Default: []string{}},
	)
}

// LangScope returns the `lang` config scope (2 fields), mirroring v11
// SCOPES['lang']. v11 declares both defaults null and resolves them at read
// time to the 9-language ceiling (enabled) and `zh-Hans` (default) via
// ConfigService::langCeilingDefault; here those resolved defaults are declared
// directly so `Get("lang")` on an empty store and `Validate("lang", {})` are
// both valid out of the box. The enabled/default cross-field check lives in
// Validate.
func LangScope() *settings.Scope {
	return settings.NewScope("lang",
		// string_list → TypeString (settings has no list type). The 9-language
		// ceiling and the enabled/default cross-field check live in Validate.
		settings.Field{Name: "enabled", Type: settings.TypeString, Default: langCeiling},
		settings.Field{Name: "default", Type: settings.TypeString, Default: "zh-Hans"},
	)
}

// TemplateScope returns the `template` config scope (10 fields), mirroring v11
// SCOPES['template'].
func TemplateScope() *settings.Scope {
	return settings.NewScope("template",
		settings.Field{Name: "active", Type: settings.TypeString, MaxLen: 60, Default: "default"},
		settings.Field{Name: "mobile_active", Type: settings.TypeString, MaxLen: 60, Default: ""},
		settings.Field{Name: "html_dir", Type: settings.TypeString, MaxLen: 60, Default: "html"},
		settings.Field{Name: "ads_dir", Type: settings.TypeString, MaxLen: 60, Default: "ads"},
		settings.Field{Name: "mobile_html_dir", Type: settings.TypeString, MaxLen: 60, Default: "html"},
		settings.Field{Name: "mobile_ads_dir", Type: settings.TypeString, MaxLen: 60, Default: "ads"},
		settings.Field{Name: "design_preview_secret", Type: settings.TypeString, MaxLen: 128, Secret: true, Default: ""},
		settings.Field{Name: "cache_keep_versions", Type: settings.TypeInt, Min: numPtr(2), Max: numPtr(20), Default: int64(2)},
		settings.Field{Name: "storage_keep_versions", Type: settings.TypeInt, Min: numPtr(3), Max: numPtr(100), Default: int64(10)},
		settings.Field{Name: "page_404", Type: settings.TypeString, MaxLen: 60, Default: "404"},
	)
}

// MailScope returns the `mail` config scope (28 fields), mirroring v11
// SCOPES['mail']. Two secret fields (password, unsubscribe_secret) are masked
// on admin read and never overwritten by a mask/empty write (settings
// semantics). driver/host are validated by Validate (driver registration +
// SSRF guard).
func MailScope() *settings.Scope {
	return settings.NewScope("mail",
		settings.Field{Name: "driver", Type: settings.TypeString, MaxLen: 20, Default: "smtp"},
		settings.Field{Name: "host", Type: settings.TypeString, MaxLen: 255, Default: ""},
		settings.Field{Name: "port", Type: settings.TypeInt, Min: numPtr(1), Max: numPtr(65535), Default: int64(587)},
		settings.Field{Name: "encryption", Type: settings.TypeEnum, Enum: []string{"", "ssl", "tls", "auto"}, Default: "auto"},
		settings.Field{Name: "username", Type: settings.TypeString, MaxLen: 150, Default: ""},
		settings.Field{Name: "password", Type: settings.TypeString, MaxLen: 255, Secret: true, Default: ""},
		settings.Field{Name: "from_address", Type: settings.TypeString, MaxLen: 150, Default: ""},
		settings.Field{Name: "from_name", Type: settings.TypeString, MaxLen: 100, Default: ""},
		settings.Field{Name: "verify_code_rate_max", Type: settings.TypeInt, Min: numPtr(1), Default: int64(1)},
		settings.Field{Name: "verify_code_rate_window", Type: settings.TypeInt, Min: numPtr(1), Default: int64(60)},
		settings.Field{Name: "verify_code_ttl_seconds", Type: settings.TypeInt, Min: numPtr(60), Max: numPtr(3600), Default: int64(300)},
		settings.Field{Name: "verify_code_max_attempts", Type: settings.TypeInt, Min: numPtr(1), Max: numPtr(20), Default: int64(5)},
		settings.Field{Name: "hourly_limit", Type: settings.TypeInt, Min: numPtr(1), Default: int64(500)},
		settings.Field{Name: "template_override_enabled", Type: settings.TypeBool, Default: false},
		settings.Field{Name: "template_verify_register_subject", Type: settings.TypeString, MaxLen: 200, Default: ""},
		settings.Field{Name: "template_verify_register_body", Type: settings.TypeString, MaxLen: 2000, Default: ""},
		settings.Field{Name: "template_verify_find_password_subject", Type: settings.TypeString, MaxLen: 200, Default: ""},
		settings.Field{Name: "template_verify_find_password_body", Type: settings.TypeString, MaxLen: 2000, Default: ""},
		settings.Field{Name: "template_verify_bind_subject", Type: settings.TypeString, MaxLen: 200, Default: ""},
		settings.Field{Name: "template_verify_bind_body", Type: settings.TypeString, MaxLen: 2000, Default: ""},
		settings.Field{Name: "template_notify_copy_subject", Type: settings.TypeString, MaxLen: 200, Default: ""},
		settings.Field{Name: "template_notify_copy_body", Type: settings.TypeString, MaxLen: 2000, Default: ""},
		settings.Field{Name: "unsubscribe_secret", Type: settings.TypeString, MaxLen: 128, Secret: true, Default: ""},
		settings.Field{Name: "test_rate_max", Type: settings.TypeInt, Min: numPtr(1), Default: int64(3)},
		settings.Field{Name: "test_rate_window", Type: settings.TypeInt, Min: numPtr(1), Default: int64(60)},
		settings.Field{Name: "test_to", Type: settings.TypeString, MaxLen: 150, Default: "test@qq.com"},
		settings.Field{Name: "template_test_subject", Type: settings.TypeString, MaxLen: 200, Default: "【{site_name}】测试邮件标题"},
		settings.Field{Name: "template_test_body", Type: settings.TypeString, MaxLen: 2000, Default: "【{site_name}】当您看到这封邮件说明邮件配置正确了！感谢支持开源程序！"},
	)
}

// SmsScope returns the `sms` config scope (16 fields), mirroring v11
// SCOPES['sms']. Two secret fields (access_key_secret, tencent_v5_appkey) are
// masked on admin read. driver is validated by Validate (registration).
func SmsScope() *settings.Scope {
	return settings.NewScope("sms",
		settings.Field{Name: "driver", Type: settings.TypeString, MaxLen: 20, Default: ""},
		settings.Field{Name: "access_key_id", Type: settings.TypeString, MaxLen: 64, Default: ""},
		settings.Field{Name: "access_key_secret", Type: settings.TypeString, MaxLen: 128, Secret: true, Default: ""},
		settings.Field{Name: "app_id", Type: settings.TypeString, MaxLen: 32, Default: ""},
		settings.Field{Name: "tencent_v5_appkey", Type: settings.TypeString, MaxLen: 128, Secret: true, Default: ""},
		settings.Field{Name: "sign_name", Type: settings.TypeString, MaxLen: 20, Default: ""},
		settings.Field{Name: "template_code_register", Type: settings.TypeString, MaxLen: 64, Default: ""},
		settings.Field{Name: "template_code_bind", Type: settings.TypeString, MaxLen: 64, Default: ""},
		settings.Field{Name: "template_code_find_password", Type: settings.TypeString, MaxLen: 64, Default: ""},
		settings.Field{Name: "verify_code_rate_max", Type: settings.TypeInt, Min: numPtr(1), Default: int64(1)},
		settings.Field{Name: "verify_code_rate_window", Type: settings.TypeInt, Min: numPtr(1), Default: int64(60)},
		settings.Field{Name: "verify_code_ttl_seconds", Type: settings.TypeInt, Min: numPtr(60), Max: numPtr(3600), Default: int64(300)},
		settings.Field{Name: "verify_code_max_attempts", Type: settings.TypeInt, Min: numPtr(1), Max: numPtr(20), Default: int64(5)},
		settings.Field{Name: "hourly_limit", Type: settings.TypeInt, Min: numPtr(1), Default: int64(500)},
		settings.Field{Name: "test_rate_max", Type: settings.TypeInt, Min: numPtr(1), Default: int64(3)},
		settings.Field{Name: "test_rate_window", Type: settings.TypeInt, Min: numPtr(1), Default: int64(60)},
	)
}

// AiScope returns the `ai` config scope (28 fields), mirroring v11
// SCOPES['ai']. Two secret fields (secret, asr_secret) are masked on admin
// read. driver is validated by Validate (registration) and endpoint/asr_endpoint
// by Validate's SSRF guard.
func AiScope() *settings.Scope {
	return settings.NewScope("ai",
		settings.Field{Name: "driver", Type: settings.TypeString, MaxLen: 20, Default: "openai_compatible"},
		settings.Field{Name: "endpoint", Type: settings.TypeURL, MaxLen: 255, Default: ""},
		settings.Field{Name: "secret", Type: settings.TypeString, MaxLen: 255, Secret: true, Default: ""},
		settings.Field{Name: "model", Type: settings.TypeString, MaxLen: 100, Default: ""},
		settings.Field{Name: "timeout_seconds", Type: settings.TypeInt, Min: numPtr(1), Max: numPtr(120), Default: int64(20)},
		settings.Field{Name: "max_output_tokens", Type: settings.TypeInt, Min: numPtr(1), Max: numPtr(32000), Default: int64(1024)},
		settings.Field{Name: "daily_call_limit", Type: settings.TypeInt, Min: numPtr(1), Max: numPtr(1000000), Default: int64(500)},
		settings.Field{Name: "daily_spend_limit_cents", Type: settings.TypeInt, Min: numPtr(1), Max: numPtr(100000000), Default: int64(5000)},
		settings.Field{Name: "cost_per_1k_output_tokens_cents", Type: settings.TypeInt, Min: numPtr(0), Max: numPtr(1000000), Default: int64(0)},
		// multiline_string → TypeString.
		settings.Field{Name: "prompt_template", Type: settings.TypeString, MaxLen: 4000, Default: ""},
		settings.Field{Name: "prompt_version", Type: settings.TypeString, MaxLen: 40, Default: "v1"},
		settings.Field{Name: "member_quota_enabled", Type: settings.TypeBool, Default: false},
		settings.Field{Name: "member_quota_daily", Type: settings.TypeInt, Min: numPtr(0), Max: numPtr(1000000), Default: int64(20)},
		// string_list → TypeString (settings has no list type).
		settings.Field{Name: "member_quota_groups", Type: settings.TypeString, Default: []string{}},
		settings.Field{Name: "member_image_enabled", Type: settings.TypeBool, Default: false},
		settings.Field{Name: "member_image_prompt_max", Type: settings.TypeInt, Min: numPtr(1), Max: numPtr(2000), Default: int64(1000)},
		settings.Field{Name: "member_image_concurrency", Type: settings.TypeInt, Min: numPtr(1), Max: numPtr(20), Default: int64(2)},
		settings.Field{Name: "asr_endpoint", Type: settings.TypeURL, MaxLen: 255, Default: ""},
		settings.Field{Name: "asr_secret", Type: settings.TypeString, MaxLen: 255, Secret: true, Default: ""},
		settings.Field{Name: "asr_model", Type: settings.TypeString, MaxLen: 100, Default: "whisper-1"},
		settings.Field{Name: "asr_max_bytes", Type: settings.TypeInt, Min: numPtr(1024), Max: numPtr(26214400), Default: int64(10485760)},
		settings.Field{Name: "asr_max_seconds", Type: settings.TypeInt, Min: numPtr(1), Max: numPtr(600), Default: int64(60)},
		settings.Field{Name: "asr_concurrency", Type: settings.TypeInt, Min: numPtr(1), Max: numPtr(20), Default: int64(2)},
		settings.Field{Name: "asr_cost_cents", Type: settings.TypeInt, Min: numPtr(0), Max: numPtr(1000000), Default: int64(0)},
		settings.Field{Name: "playlist_enabled", Type: settings.TypeBool, Default: false},
		settings.Field{Name: "playlist_max_items", Type: settings.TypeInt, Min: numPtr(1), Max: numPtr(50), Default: int64(20)},
		settings.Field{Name: "playlist_concurrency", Type: settings.TypeInt, Min: numPtr(1), Max: numPtr(10), Default: int64(1)},
		settings.Field{Name: "playlist_vision_model", Type: settings.TypeString, MaxLen: 100, Default: ""},
	)
}

// SecurityScope returns the `security` config scope (41 fields), mirroring v11
// SCOPES['security']. Two secret fields (admin_audit_crypto_secret,
// ad_click_token_secret) are masked on admin read. The two string_list fields
// (anomaly_ip_whitelist, anomaly_sensitive_path_patterns) map to TypeString
// with their v11 array defaults; Validate does not apply cross-field rules to
// this scope (its IP/CIDR + non-empty-pattern consistency is left to the
// integrator, out of scope for this slice).
func SecurityScope() *settings.Scope {
	return settings.NewScope("security",
		settings.Field{Name: "trusted_proxies", Type: settings.TypeString, MaxLen: 1000, Default: ""},
		settings.Field{Name: "headers_baseline_enabled", Type: settings.TypeBool, Default: true},
		settings.Field{Name: "csp_mode", Type: settings.TypeEnum, Enum: []string{"off", "enforce", "report_only"}, Default: "off"},
		settings.Field{Name: "csp_policy", Type: settings.TypeString, MaxLen: 2000, Default: ""},
		settings.Field{Name: "csp_report_uri", Type: settings.TypeURL, MaxLen: 255, Default: ""},
		settings.Field{Name: "xss_input_filter_enabled", Type: settings.TypeBool, Default: true},
		settings.Field{Name: "xss_filter_admin", Type: settings.TypeBool, Default: false},
		settings.Field{Name: "xss_skip_json", Type: settings.TypeBool, Default: true},
		settings.Field{Name: "anti_scrape_api_enabled", Type: settings.TypeBool, Default: false},
		settings.Field{Name: "anti_scrape_api_window_sec", Type: settings.TypeInt, Min: numPtr(5), Max: numPtr(86400), Default: int64(60)},
		settings.Field{Name: "anti_scrape_api_max", Type: settings.TypeInt, Min: numPtr(1), Max: numPtr(1000000), Default: int64(120)},
		settings.Field{Name: "anti_scrape_api_search_window_sec", Type: settings.TypeInt, Min: numPtr(5), Max: numPtr(86400), Default: int64(60)},
		settings.Field{Name: "anti_scrape_api_search_max", Type: settings.TypeInt, Min: numPtr(1), Max: numPtr(1000000), Default: int64(30)},
		settings.Field{Name: "anti_scrape_api_exempt", Type: settings.TypeString, MaxLen: 500, Default: "timming/index"},
		settings.Field{Name: "anti_scrape_index_enabled", Type: settings.TypeBool, Default: false},
		settings.Field{Name: "anti_scrape_index_window_sec", Type: settings.TypeInt, Min: numPtr(5), Max: numPtr(86400), Default: int64(60)},
		settings.Field{Name: "anti_scrape_index_max", Type: settings.TypeInt, Min: numPtr(1), Max: numPtr(1000000), Default: int64(90)},
		settings.Field{Name: "admin_login_verify", Type: settings.TypeBool, Default: true},
		settings.Field{Name: "admin_audit_enabled", Type: settings.TypeBool, Default: false},
		settings.Field{Name: "admin_audit_get", Type: settings.TypeBool, Default: false},
		settings.Field{Name: "admin_audit_encrypt", Type: settings.TypeBool, Default: false},
		settings.Field{Name: "admin_audit_crypto_secret", Type: settings.TypeString, MaxLen: 255, Secret: true, Default: ""},
		settings.Field{Name: "ad_click_token_secret", Type: settings.TypeString, MaxLen: 255, Secret: true, Default: ""},
		// multiline_string → TypeString.
		settings.Field{Name: "admin_audit_extra_redact", Type: settings.TypeString, MaxLen: 1000, Default: ""},
		settings.Field{Name: "password_attempt_limit", Type: settings.TypeBool, Default: false},
		settings.Field{Name: "anomaly_auto_block_enabled", Type: settings.TypeBool, Default: true},
		settings.Field{Name: "anomaly_block_duration_seconds", Type: settings.TypeInt, Min: numPtr(60), Max: numPtr(2592000), Default: int64(3600)},
		settings.Field{Name: "anomaly_throttle_duration_seconds", Type: settings.TypeInt, Min: numPtr(10), Max: numPtr(3600), Default: int64(60)},
		// string_list → TypeString with the v11 default CIDR whitelist.
		settings.Field{Name: "anomaly_ip_whitelist", Type: settings.TypeString, Default: []string{
			"127.0.0.0/8", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "::1/128", "fc00::/7",
		}},
		settings.Field{Name: "anomaly_high_freq_threshold_count", Type: settings.TypeInt, Min: numPtr(1), Max: numPtr(1000000), Default: int64(300)},
		settings.Field{Name: "anomaly_high_freq_window_minutes", Type: settings.TypeInt, Min: numPtr(1), Max: numPtr(60), Default: int64(5)},
		settings.Field{Name: "anomaly_sensitive_path_threshold_count", Type: settings.TypeInt, Min: numPtr(1), Max: numPtr(100000), Default: int64(10)},
		settings.Field{Name: "anomaly_sensitive_path_window_minutes", Type: settings.TypeInt, Min: numPtr(1), Max: numPtr(60), Default: int64(5)},
		// string_list → TypeString with the v11 default pattern whitelist.
		settings.Field{Name: "anomaly_sensitive_path_patterns", Type: settings.TypeString, Default: []string{
			".env", ".git", "wp-admin", "wp-login", "phpmyadmin", ".ssh", "xmlrpc.php", "id_rsa",
		}},
		settings.Field{Name: "anomaly_login_bruteforce_threshold_count", Type: settings.TypeInt, Min: numPtr(1), Max: numPtr(1000), Default: int64(5)},
		settings.Field{Name: "anomaly_ua_threshold_count", Type: settings.TypeInt, Min: numPtr(1), Max: numPtr(100000), Default: int64(20)},
		settings.Field{Name: "anomaly_ua_window_minutes", Type: settings.TypeInt, Min: numPtr(1), Max: numPtr(60), Default: int64(10)},
		settings.Field{Name: "anomaly_track_enabled", Type: settings.TypeBool, Default: false},
		settings.Field{Name: "anomaly_err4_threshold_count", Type: settings.TypeInt, Min: numPtr(5), Max: numPtr(100000), Default: int64(20)},
		settings.Field{Name: "anomaly_track_max_ip", Type: settings.TypeInt, Min: numPtr(50), Max: numPtr(2000), Default: int64(300)},
		settings.Field{Name: "anomaly_retain_days", Type: settings.TypeInt, Min: numPtr(1), Max: numPtr(365), Default: int64(30)},
	)
}
