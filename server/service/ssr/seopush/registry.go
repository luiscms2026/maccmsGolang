package seopush

// SeoEndpointRegistry is the SEO push target-endpoint whitelist (v11
// SeoEndpointRegistry). The `endpoint` field of a register request may only be
// one of these codes; the target URL is a code constant and never enters the
// request body, the database, or the config — so the admin backend cannot be
// turned into an arbitrary-target outbound requester (v11 取舍 9). The D16
// worker resolves the code to the target URL via EndpointURL at delivery time.
const (
	// EndpointBaidu is 百度搜索资源平台「实时推送」.
	EndpointBaidu = "baidu"
	// EndpointBaiduFast is 百度「快速收录」 (same interface, distinct token).
	EndpointBaiduFast = "baidufast"
	// EndpointBing is Bing/IndexNow protocol (also Yandex/Naver compatible).
	EndpointBing = "bing"
)

// endpointURLs maps each registered code to its fixed target URL (v11 private
// const ENDPOINTS). These are code constants, not config.
var endpointURLs = map[string]string{
	EndpointBaidu:     "https://data.zz.baidu.com/urls",
	EndpointBaiduFast: "https://data.zz.baidu.com/urls",
	EndpointBing:      "https://api.indexnow.org/indexnow",
}

// IsRegisteredEndpoint reports whether endpoint is a registered code.
func IsRegisteredEndpoint(endpoint string) bool {
	_, ok := endpointURLs[endpoint]
	return ok
}

// EndpointURL returns the fixed target URL for a registered endpoint code, or
// ok=false when the code is unregistered. It is consumed by the D16 worker
// (deliver); this package never uses it for outbound I/O.
func EndpointURL(endpoint string) (url string, ok bool) {
	url, ok = endpointURLs[endpoint]
	return url, ok
}

// KnownEndpoints returns the registered endpoint codes in registration order.
func KnownEndpoints() []string {
	return []string{EndpointBaidu, EndpointBaiduFast, EndpointBing}
}

// BatchModules is the module whitelist for POST /admin/seo-push/batch (v11
// BATCH_MODULES): the 7 content modules the v10 push page actually supported.
// live is deliberately absent (v10 never supported it).
var BatchModules = []string{"vod", "art", "topic", "actor", "role", "manga", "website"}

// BatchScopes is the scope whitelist for the batch path (v11 BATCH_SCOPES):
// today (updated_at today), today_added (created_at today, issue #770) and
// all (unbounded).
var BatchScopes = []string{"today", "today_added", "all"}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
