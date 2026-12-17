package safety

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

// 一键修复白名单：action => security scope 键（v11 FIXABLE_ACTIONS）。除
// csp_mode 外都是「设为 true」；csp_mode 是「设为 enforce」。
var fixableActions = map[string]string{
	"enable_headers_baseline":   "headers_baseline_enabled",
	"enable_xss_input_filter":   "xss_input_filter_enabled",
	"enable_anomaly_auto_block": "anomaly_auto_block_enabled",
	"enable_csp":                "csp_mode",
	"enable_audit":              "admin_audit_enabled",
	"enable_anti_scrape_api":    "anti_scrape_api_enabled",
	"enable_anti_scrape_index":  "anti_scrape_index_enabled",
}

// action 别名（v11 ACTION_ALIASES）：v10 的 enable_headers 指向
// enable_headers_baseline。
var actionAliases = map[string]string{
	"enable_headers": "enable_headers_baseline",
}

// wiredBooleanKeys 是真实接入运行时行为的布尔开关（v11 WIRED_BOOLEAN_KEYS）：
// 关闭时报 warn 且可一键修复。
var wiredBooleanKeys = []string{
	"headers_baseline_enabled", "xss_input_filter_enabled", "anomaly_auto_block_enabled",
	"admin_audit_enabled", "anti_scrape_api_enabled", "anti_scrape_index_enabled",
}

// enableAllKeys 是 enable_all_security 全开的键集合（v11 ENABLE_ALL_KEYS）。
var enableAllKeys = []string{
	"admin_audit_enabled", "anti_scrape_api_enabled", "anti_scrape_index_enabled", "headers_baseline_enabled",
}

const (
	// actionGenerateCryptoSecret 是生成审计加密密钥的动作（v11
	// ACTION_GENERATE_CRYPTO_SECRET）。
	actionGenerateCryptoSecret = "generate_crypto_secret"
	// actionEnableAll 是 v10 enable_all_security。
	actionEnableAll = "enable_all_security"
	// actionFixAll 是 v10 fix_all_recommended。
	actionFixAll = "fix_all_recommended"
	// cryptoSecretKey 是 security scope 里的审计加密密钥键名。
	cryptoSecretKey = "admin_audit_crypto_secret"
	// placeholderSecret 是 .example.env 公开的示例占位值（v11 只比它的 sha256）。
	placeholderSecret = "CHANGE_ME"
)

// keyLabels 是 security scope 键 => 人类可读标签（v11 KEY_LABELS），拼
// suggestion 文案时用，不把配置键名直接拼进文案。
var keyLabels = map[string]string{
	"anomaly_auto_block_enabled": "异常访问自动封禁",
	"headers_baseline_enabled":   "基线安全响应头",
	"csp_mode":                   "内容安全策略（CSP）",
	"xss_input_filter_enabled":   "入参 XSS 过滤",
	"admin_audit_enabled":        "后台操作审计",
	"anti_scrape_api_enabled":    "接口防爬虫限频",
	"anti_scrape_index_enabled":  "页面防爬虫限频",
}

// opsParamMeta 是未进一键修复白名单的 security 键 => 名称与含义（v11
// OPS_PARAM_META，issue #1426）。
var opsParamMeta = map[string]struct{ label, meaning string }{
	"trusted_proxies":                          {"可信代理", "反代场景下用于识别真实客户端 IP 的代理地址（IP/CIDR，逗号分隔）"},
	"csp_policy":                               {"CSP 策略内容", "内容安全策略的策略字符串；留空则使用系统内置默认策略"},
	"csp_report_uri":                           {"CSP 报告地址", "浏览器上报 CSP 违规时的接收 URL，可空"},
	"xss_filter_admin":                         {"后台 XSS 过滤", "是否对后台请求入参也做 XSS 清洗"},
	"xss_skip_json":                            {"跳过 JSON 体 XSS 过滤", "JSON 请求体是否跳过 XSS 清洗"},
	"anti_scrape_api_window_sec":               {"接口防爬窗口（秒）", "API 全局限频的统计时间窗"},
	"anti_scrape_api_max":                      {"接口防爬阈值", "API 全局限频窗口内允许的最大请求次数"},
	"anti_scrape_api_search_window_sec":        {"接口搜索防爬窗口（秒）", "带搜索参数的 API 请求限频时间窗"},
	"anti_scrape_api_search_max":               {"接口搜索防爬阈值", "搜索类 API 在窗口内允许的最大请求次数"},
	"anti_scrape_api_exempt":                   {"接口防爬豁免路由", "逗号分隔的 controller/action，命中则不计入 API 限频"},
	"anti_scrape_index_window_sec":             {"页面防爬窗口（秒）", "前台搜索类 XHR 限频的统计时间窗"},
	"anti_scrape_index_max":                    {"页面防爬阈值", "前台搜索类 XHR 在窗口内允许的最大请求次数"},
	"admin_login_verify":                       {"后台登录验证码", "后台登录是否强制校验图形验证码"},
	"admin_audit_get":                          {"审计记录 GET", "是否把后台 GET 请求也写入操作审计"},
	"admin_audit_encrypt":                      {"审计载荷加密", "操作审计载荷是否 AES 加密存储"},
	"admin_audit_extra_redact":                 {"审计追加脱敏", "额外脱敏的参数名片段（空白/逗号/竖线分隔）"},
	"ad_click_token_secret":                    {"广告点击链接密钥", "广告点击跳转链接的加密签名密钥，为空时首次使用自动生成"},
	"password_attempt_limit":                   {"访问密码尝试上限", "内容访问密码校验是否叠加短时次数上限"},
	"anomaly_block_duration_seconds":           {"异常封禁时长", "自动封禁后 IP 保持封禁的秒数"},
	"anomaly_throttle_duration_seconds":        {"异常降速时长", "超阈值后对该 IP 降速的秒数"},
	"anomaly_ip_whitelist":                     {"异常检测 IP 白名单", "不参与异常检测与自动封禁的 IP/CIDR 列表"},
	"anomaly_high_freq_threshold_count":        {"高频访问阈值", "判定高频异常的请求次数阈值"},
	"anomaly_high_freq_window_minutes":         {"高频访问窗口（分钟）", "高频异常统计的时间窗"},
	"anomaly_sensitive_path_threshold_count":   {"敏感路径探测阈值", "敏感路径探测异常的次数阈值"},
	"anomaly_sensitive_path_window_minutes":    {"敏感路径窗口（分钟）", "敏感路径探测统计的时间窗"},
	"anomaly_sensitive_path_patterns":          {"敏感路径模式", "视为敏感路径探测的 URL 片段列表"},
	"anomaly_login_bruteforce_threshold_count": {"登录爆破阈值", "判定登录爆破的失败次数阈值"},
	"anomaly_ua_threshold_count":               {"异常 UA 阈值", "判定异常 User-Agent 行为的次数阈值"},
	"anomaly_ua_window_minutes":                {"异常 UA 窗口（分钟）", "异常 UA 统计的时间窗"},
	"anomaly_track_enabled":                    {"异常访问跟踪", "是否启用访问异常跟踪任务"},
	"anomaly_err4_threshold_count":             {"4xx 异常阈值", "单 IP 一分钟内 4xx 次数阈值"},
	"anomaly_track_max_ip":                     {"跟踪每轮最大 IP 数", "异常跟踪每类每轮最多处理的 IP 数"},
	"anomaly_retain_days":                      {"异常记录保留天数", "access_anomaly 清理时的默认保留天数"},
}

// secretSpecs 是五个 secret 的检查项规格（id/来源键/文案/为空时的级别）。
var secretSpecs = []struct{ key, id, label, emptyLevel string }{
	{"db_password", "secret_db_password", "数据库密码", LevelRisk},
	{"cache_password", "secret_cache_password", "Valkey 密码", LevelRisk},
	{"s3_key", "secret_s3_key", "对象存储 Access Key", LevelRisk},
	{"s3_secret", "secret_s3_secret", "对象存储 Secret Key", LevelRisk},
	{"meili_master_key", "secret_meili_master_key", "Meilisearch 鉴权密钥", LevelWarn},
}

var (
	localSiteSuffixRe = regexp.MustCompile(`\.(local|localhost|test|lan|internal|home|corp)$`)
	privateIPRe       = regexp.MustCompile(`^(10\.\d{1,3}\.\d{1,3}\.\d{1,3}|192\.168\.\d{1,3}\.\d{1,3}|172\.(1[6-9]|2\d|3[01])\.\d{1,3}\.\d{1,3})$`)
)

// placeholderSecretHash 是示例占位值 CHANGE_ME 的 sha256（小写十六进制）。
var placeholderSecretHash = sha256Hex(placeholderSecret)

// CheckupService 实现安全体检报告 + 一键修复（v11 SecurityCheckupService）。
// 它只读注入的 ConfigSource，绝不把 secret 原文写进返回值或日志；fix 只把
// changed（原值与目标值不同的键）交给 ConfigSource.UpdateSecurity，即「只改
// 提交字段」。
type CheckupService struct {
	cfg       ConfigSource
	now       func() time.Time
	randomHex func() string
}

// CheckupOption 配置 CheckupService。
type CheckupOption func(*CheckupService)

// WithCheckupClock 注入时钟（默认 time.Now）。
func WithCheckupClock(now func() time.Time) CheckupOption {
	return func(s *CheckupService) { s.now = now }
}

// WithCheckupRandomHex 注入随机十六进制源（默认 crypto/rand 的 32 字节 hex，
// 用于生成审计加密密钥）。
func WithCheckupRandomHex(fn func() string) CheckupOption {
	return func(s *CheckupService) { s.randomHex = fn }
}

// NewCheckupService 返回以 cfg 为配置源的体检服务。
func NewCheckupService(cfg ConfigSource, opts ...CheckupOption) *CheckupService {
	s := &CheckupService{
		cfg:       cfg,
		now:       time.Now,
		randomHex: randomSecretHex,
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Report 返回结构化体检报告（v11 checkup）。requestScheme 是本次请求协议
// （用于 site_url_scheme 比对）。security scope 项按键名排序输出，保证稳定
// （Go map 迭代无序，v11 依赖数组插入序，此为有意偏差）。
func (s *CheckupService) Report(requestScheme string) []CheckupItem {
	items := make([]CheckupItem, 0, 64)

	items = append(items, s.appDebugItem())

	secrets := s.cfg.Secrets()
	for _, spec := range secretSpecs {
		items = append(items, s.secretItem(spec.id, secrets[spec.key], spec.emptyLevel, spec.label))
	}

	items = append(items, s.securityScopeItems()...)

	hosts := s.cfg.Hosts()
	items = append(items, s.hostLocalItem("mysql_host_local", hosts["mysql"], "MySQL"))
	items = append(items, s.hostLocalItem("valkey_host_local", hosts["valkey"], "Valkey"))
	items = append(items, s.hostLocalItem("meili_host_local", hosts["meili"], "Meilisearch"))
	items = append(items, s.s3HostLocalItem(hosts["s3_endpoint"]))

	items = append(items, s.runtimeWritableItem())
	items = append(items, s.publicUploadResidueItem())
	items = append(items, s.siteUrlLocalItem())
	items = append(items, s.siteUrlSchemeItem(requestScheme))

	return items
}

// Fix 执行白名单内的一键修复（v11 fix）。action 不在白名单一律返回
// ErrSafetyFixActionUnknown（422）；命中的键只有原值与目标值不同（changed）的
// 才被写入 ConfigSource，即「只改提交字段」。
func (s *CheckupService) Fix(ctx context.Context, action string, adminID int64) (FixResult, error) {
	current := s.cfg.Security()

	single := action
	if alias, ok := actionAliases[action]; ok {
		single = alias
	}

	var patch map[string]any
	isBatch := false
	switch {
	case action == actionEnableAll:
		patch = map[string]any{}
		for _, k := range enableAllKeys {
			patch[k] = true
		}
		for k, v := range s.cryptoSecretPatch(current) {
			patch[k] = v
		}
		isBatch = true
	case action == actionFixAll:
		patch = map[string]any{}
		for _, item := range s.Report("") {
			if item.Level != LevelOK && item.FixAction != "" {
				for k, v := range s.singlePatch(item.FixAction, current) {
					patch[k] = v
				}
			}
		}
		isBatch = true
	default:
		if _, ok := fixableActions[single]; !ok && single != actionGenerateCryptoSecret {
			return FixResult{}, ErrSafetyFixActionUnknown
		}
		patch = s.singlePatch(single, current)
	}

	changed := make([]string, 0, len(patch))
	for k, v := range patch {
		if current[k] != v {
			changed = append(changed, k)
		}
	}
	sort.Strings(changed)

	if len(changed) > 0 {
		write := make(map[string]any, len(changed))
		for _, k := range changed {
			write[k] = patch[k]
		}
		if err := s.cfg.UpdateSecurity(ctx, write); err != nil {
			return FixResult{}, err
		}
	}

	var key *string
	if !isBatch {
		for k := range patch {
			kk := k
			key = &kk
			break
		}
	}

	var value any
	switch {
	case key == nil:
		value = nil
	case *key == cryptoSecretKey:
		// 不回显生成的密钥原文，只说明「已设置」。
		value = "set"
	default:
		value = patch[*key]
	}

	return FixResult{
		Action:    action,
		ConfigKey: key,
		Value:     value,
		Changed:   changed,
		FixedBy:   adminID,
		FixedAt:   s.now().Format(time.RFC3339),
	}, nil
}

// singlePatch 返回单动作的 security scope 补丁（v11 singlePatch）。
func (s *CheckupService) singlePatch(action string, current map[string]any) map[string]any {
	if action == actionGenerateCryptoSecret {
		if patch := s.cryptoSecretPatch(current); len(patch) > 0 {
			return patch
		}
		// 已有密钥时不换（换了会让已加密的审计载荷再也解不开）。
		return map[string]any{cryptoSecretKey: current[cryptoSecretKey]}
	}
	key := fixableActions[action]
	if key == "csp_mode" {
		return map[string]any{key: "enforce"}
	}
	return map[string]any{key: true}
}

// cryptoSecretPatch 生成审计加密密钥补丁（v11 cryptoSecretPatch）：仅当现有
// 密钥为空时生成新的 64 位十六进制随机串；已存在返回空 map。
func (s *CheckupService) cryptoSecretPatch(current map[string]any) map[string]any {
	if strings.TrimSpace(asString(current[cryptoSecretKey])) != "" {
		return map[string]any{}
	}
	return map[string]any{cryptoSecretKey: s.randomHex()}
}

// securityScopeItems 遍历 security scope 逐项产出检查项（v11 securityScopeItems）。
func (s *CheckupService) securityScopeItems() []CheckupItem {
	security := s.cfg.Security()
	actionByKey := make(map[string]string, len(fixableActions))
	for action, key := range fixableActions {
		actionByKey[key] = action
	}

	keys := make([]string, 0, len(security))
	for k := range security {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	items := make([]CheckupItem, 0, len(keys))
	for _, key := range keys {
		value := security[key]
		id := "security_" + key
		label := keyLabels[key]
		if label == "" {
			label = key
		}

		switch {
		case key == "csp_mode":
			items = append(items, s.cspModeItem(id, label, asString(value), actionByKey[key]))
		case key == cryptoSecretKey:
			items = append(items, s.cryptoSecretItem(security))
		case containsString(wiredBooleanKeys, key):
			on := asBool(value)
			suggestion := label + "已开启"
			if !on {
				suggestion = label + "当前关闭，建议开启"
			}
			items = append(items, s.item(id, boolLevel(on), on, suggestion, actionByKey[key]))
		default:
			l, meaning := label, "安全相关运维参数"
			if meta, ok := opsParamMeta[key]; ok {
				l, meaning = meta.label, meta.meaning
			}
			items = append(items, s.item(id, LevelOK, value, "「"+l+"」"+meaning+"。运维裁量参数，无统一推荐值，可在安全配置中调整"))
		}
	}
	return items
}

func (s *CheckupService) appDebugItem() CheckupItem {
	if s.cfg.Debug() {
		return s.item("app_debug", LevelRisk, true, "生产环境应关闭 APP_DEBUG（.env 内配置，需人工修改后重启服务，无法自动修复）")
	}
	return s.item("app_debug", LevelOK, false, "APP_DEBUG 已关闭")
}

// secretItem 产出 secret 检查项（v11 secretItem）：只输出 empty/placeholder/set
// 三态，绝不回显原文、长度或任何可缩小取值范围的派生信息。
func (s *CheckupService) secretItem(id, raw, emptyLevel, label string) CheckupItem {
	if raw == "" {
		return s.item(id, emptyLevel, "empty", label+"为空，存在未授权访问风险，请在 .env 设置后重启服务（无法自动修复）")
	}
	if sha256Hex(raw) == placeholderSecretHash {
		return s.item(id, LevelWarn, "placeholder", label+"疑似仍为示例占位值，请人工修改为真实凭据（无法自动修复）")
	}
	return s.item(id, LevelOK, "set", label+"已配置")
}

func (s *CheckupService) cspModeItem(id, label, mode, fixAction string) CheckupItem {
	switch mode {
	case "enforce":
		return s.item(id, LevelOK, mode, label+"已开启（强制模式）", fixAction)
	case "report_only":
		return s.item(id, LevelWarn, mode, label+"当前为仅报告模式，尚未真正阻止违规内容，建议改为强制模式", fixAction)
	default:
		return s.item(id, LevelWarn, mode, label+"当前关闭，建议开启；若未额外填写策略内容，开启后将自动套用系统内置的默认安全策略", fixAction)
	}
}

func (s *CheckupService) cryptoSecretItem(security map[string]any) CheckupItem {
	if asString(security[cryptoSecretKey]) != "" {
		return s.item("secret_admin_audit_crypto_secret", LevelOK, "set", "后台操作审计加密密钥已配置")
	}
	level := LevelWarn
	if asBool(security["admin_audit_enabled"]) && asBool(security["admin_audit_encrypt"]) {
		level = LevelRisk
	}
	return s.item("secret_admin_audit_crypto_secret", level, "empty", "后台操作审计加密密钥为空，建议生成随机密钥（生成后不可更换，否则已加密的审计记录无法解密）", actionGenerateCryptoSecret)
}

func (s *CheckupService) hostLocalItem(id, host, label string) CheckupItem {
	hosts := splitHosts(host)
	display := strings.Join(hosts, ",")
	if allLocalHosts(hosts) {
		return s.item(id, LevelOK, display, label+" host 配置为本机地址")
	}
	return s.item(id, LevelWarn, display, label+" host 配置为 "+display+"，包含非本机地址，请确认该服务的网络暴露面符合预期（.env 内配置，无法自动修复）")
}

func (s *CheckupService) s3HostLocalItem(endpoint string) CheckupItem {
	if endpoint == "" {
		return s.item("s3_host_local", LevelOK, "", "对象存储未配置自定义 endpoint，无法判断是否为本机地址")
	}
	host := parseURLHost(endpoint)
	return s.hostLocalItem("s3_host_local", host, "对象存储")
}

func (s *CheckupService) runtimeWritableItem() CheckupItem {
	if s.cfg.RuntimeWritable() {
		return s.item("runtime_writable", LevelOK, true, "runtime/ 可写")
	}
	return s.item("runtime_writable", LevelRisk, false, "runtime/ 不可写，应用可能无法正常运行（文件系统权限问题，无法自动修复）")
}

func (s *CheckupService) publicUploadResidueItem() CheckupItem {
	offenders := s.cfg.PublicUploadExecutables()
	if len(offenders) == 0 {
		return s.item("public_upload_residue", LevelOK, []string{}, "public/storage 下未发现可执行的上传残留")
	}
	preview := offenders
	if len(preview) > 20 {
		preview = preview[:20]
	}
	return s.item("public_upload_residue", LevelRisk, preview,
		fmt.Sprintf("public/storage 下发现 %d 个可执行扩展名文件，需人工核查并删除（不属于落库 config 项，无法自动修复）", len(offenders)))
}

func (s *CheckupService) siteUrlLocalItem() CheckupItem {
	siteURL := strings.TrimSpace(s.cfg.SiteURL())
	if siteURL == "" {
		return s.item("site_url_local", LevelWarn, "", "站点 URL 未配置，生成的链接与回调地址可能不正确，请在网站参数里填写对外访问地址")
	}
	if isLocalSiteURL(siteURL) {
		return s.item("site_url_local", LevelRisk, siteURL, "站点 URL 指向本机或内网地址，外部访问者与第三方回调将无法到达，请改为对外访问地址")
	}
	return s.item("site_url_local", LevelOK, siteURL, "站点 URL 为对外访问地址")
}

func (s *CheckupService) siteUrlSchemeItem(requestScheme string) CheckupItem {
	siteURL := s.cfg.SiteURL()
	siteScheme := ""
	if siteURL != "" {
		siteScheme = strings.ToLower(parseURLScheme(siteURL))
	}
	if siteScheme != "http" && siteScheme != "https" {
		return s.item("site_url_scheme", LevelOK, nil, "站点 URL 未配置或协议无法解析，无法比对")
	}
	reqScheme := strings.ToLower(requestScheme)
	if siteScheme == reqScheme {
		return s.item("site_url_scheme", LevelOK, siteScheme, "配置协议与本次访问协议一致（"+siteScheme+"）")
	}
	return s.item("site_url_scheme", LevelWarn, siteScheme, "已配置的站点 URL 协议为 "+siteScheme+"，本次访问协议为 "+reqScheme+"，请确认反向代理/证书配置是否符合预期")
}

func (s *CheckupService) item(id, level string, value any, suggestion string, fixAction ...string) CheckupItem {
	fa := ""
	if len(fixAction) > 0 {
		fa = fixAction[0]
	}
	return CheckupItem{ID: id, Level: level, Value: value, Suggestion: suggestion, Fixable: fa != "", FixAction: fa}
}

// --- 纯函数工具 ---

// splitHosts 逗号列表 → 去空白、去空项（v11 DatabaseTopology::split）。
func splitHosts(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// allLocalHosts 是否全部为本机地址（v11 DatabaseTopology::allLocal，仅
// 127.0.0.1/localhost/::1 三者）。
func allLocalHosts(hosts []string) bool {
	if len(hosts) == 0 {
		return false
	}
	for _, h := range hosts {
		switch strings.ToLower(h) {
		case "127.0.0.1", "localhost", "::1":
		default:
			return false
		}
	}
	return true
}

// isLocalSiteURL 判定站点 URL 是否指向本机/内网（v11 isLocalSiteUrl）。
func isLocalSiteURL(raw string) bool {
	host := strings.ToLower(strings.TrimSpace(raw))
	if host == "" {
		return false
	}

	if strings.Contains(host, "://") {
		host = parseURLHost(host)
	} else {
		host = stripPathAndPort(host)
	}
	host = strings.Trim(host, "[]")
	if host == "" {
		return false
	}

	switch host {
	case "localhost", "127.0.0.1", "0.0.0.0", "::1":
		return true
	}
	if localSiteSuffixRe.MatchString(host) {
		return true
	}
	return privateIPRe.MatchString(host)
}

// stripPathAndPort 去掉无协议头字符串的路径与端口（v11 preg_replace
// ['#/.*$#', '#:\d+$#']）。
func stripPathAndPort(s string) string {
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	if i := strings.LastIndex(s, ":"); i >= 0 && !strings.Contains(s[i:], "]") {
		if port := s[i+1:]; port != "" && isDigits(port) {
			s = s[:i]
		}
	}
	return s
}

// parseURLHost 取 URL 的主机名（不含端口/方括号，v11 parse_url HOST）。
func parseURLHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.Trim(u.Hostname(), "[]")
}

// parseURLScheme 取 URL 的协议（v11 parse_url SCHEME）。
func parseURLScheme(raw string) string {
	if i := strings.Index(raw, "://"); i >= 0 {
		return raw[:i]
	}
	return ""
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func boolLevel(on bool) string {
	if on {
		return LevelOK
	}
	return LevelWarn
}

func asString(v any) string {
	switch s := v.(type) {
	case string:
		return s
	case fmt.Stringer:
		return s.String()
	default:
		return ""
	}
}

func asBool(v any) bool {
	switch b := v.(type) {
	case bool:
		return b
	case int:
		return b != 0
	case int64:
		return b != 0
	case float64:
		return b != 0
	case string:
		return b == "1" || b == "true" || b == "on" || b == "yes"
	default:
		return false
	}
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// randomSecretHex 生成 32 字节的随机十六进制串（v11 bin2hex(random_bytes(32))）。
func randomSecretHex() string {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		// crypto/rand 失败是极端环境异常；退回 sha256 时间戳以保证可用性，
		// 且绝不 panic（密钥生成不是请求路径上的关键正确性边界，失败时由
		// UpdateSecurity 的写入兜底）。
		return sha256Hex(time.Now().String())
	}
	return hex.EncodeToString(buf)
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
