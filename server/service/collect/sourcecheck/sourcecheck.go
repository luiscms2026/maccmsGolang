// Package sourcecheck implements the D10 resource-hub source-eligibility
// slice: the pure-logic part of v11 ResourceHubService::resolveKnownUrl
// (app/common/service/resourcehub/ResourceHubService.php:96). It decides, for
// a candidate URL, whether it is a known source among the three eligible sets —
// `collect` (already-added collection sources), `ext_provider` (custom sites),
// and the cloud catalog — and, when eligible, resolves the connection context
// (type/appid/appkey/param) the probe needs. When the URL matches none of the
// three sets it returns the `resource_hub_unknown_url` rejection: the endpoint
// must not degrade into an arbitrary address scanner (hard constraint,
// plan §2.2 / domain G5).
//
// This slice is pure logic with no network, database or cache. The three
// source sets are passed in as []Entry by the caller (a later DB adapter /
// HTTP handler materializes them from the collect / ext_provider / cloud
// catalog rows). Matching is exact string equality — v11 compares with `===`
// on the raw URL and applies no URL normalization here (normalization belongs
// to the resource_site_check hash, not the eligibility check).
//
// Out of scope for this slice (kept for the HTTP adapter / later slices): the
// `url`/`type`/`requestedType` input validation performed by the controller
// before calling resolveKnownUrl (non-empty, <=255 bytes, requestedType in
// {1,2}), and the actual probe (`CollectSourceClient::fetchPage`) plus health
// recording (`ResourceSiteCheckService::recordCheckResult`) that follow a
// successful eligibility check.
package sourcecheck

import "errors"

// CodeUnknownURL is the v11 machine code for an ineligible URL
// (ErrorCode::ResourceHubUnknownUrl, HTTP 422).
const CodeUnknownURL = "resource_hub_unknown_url"

// ErrUnknownURL is returned by Resolve when the URL is in none of the three
// eligible source sets.
var ErrUnknownURL = errors.New("sourcecheck: url is not a known resource-hub source")

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	if errors.Is(err, ErrUnknownURL) {
		return CodeUnknownURL
	}
	return ""
}

// Context is the connection context the caller uses to probe a known source,
// mirroring the array shape v11 resolveKnownUrl returns
// (type/appid/appkey/param).
type Context struct {
	// Type is the connection protocol: 1=JSON, 2=XML (v11 collect.type).
	Type int
	// AppID/AppKey are the outbound auth material for collect / custom sources
	// and are always empty for a cloud-catalog match.
	AppID  string
	AppKey string
	Param  string
}

// Entry is one known-source record. URL is the exact-match key. Type is the
// connection type (1=JSON, 2=XML); for a cloud-catalog entry that carries no
// registered type use 0 so Resolve falls back to requestedType (v11
// `(int)($site['type'] ?? $requestedType)`). AppID/AppKey/Param are empty for
// cloud entries and passthrough for collect / custom entries.
//
// Caller mapping from v11 rows:
//   - collect entry:   URL=collect.url, Type=collect.type, AppID=collect.appid,
//     AppKey=collect.appkey, Param=collect.param;
//   - custom entry:    URL=ext_provider.conf.url, Type=conf.collect_type
//     (default 1), AppID=conf.appid, AppKey=conf.appkey, Param=conf.param;
//   - cloud entry:     URL=catalog site url, Type=site.type (0 when absent),
//     AppID/AppKey/Param empty.
type Entry struct {
	URL    string
	Type   int
	AppID  string
	AppKey string
	Param  string
}

// Resolve mirrors v11 ResourceHubService::resolveKnownUrl: look up url first
// among the collect rows, then the custom (ext_provider) sites, then the
// cloud-catalog sites, and return the first match's connection context. The
// three collections are searched in that fixed order, so a URL present in
// several sets resolves exactly like v11 (collect wins over custom wins over
// cloud). A cloud match with Entry.Type==0 falls back to requestedType and
// always carries empty AppID/AppKey/Param. When no set matches, Resolve
// returns ErrUnknownURL (machine code resource_hub_unknown_url).
func Resolve(url string, requestedType int, collect, custom, cloud []Entry) (Context, error) {
	for _, e := range collect {
		if e.URL == url {
			return Context{Type: e.Type, AppID: e.AppID, AppKey: e.AppKey, Param: e.Param}, nil
		}
	}
	for _, e := range custom {
		if e.URL == url {
			return Context{Type: e.Type, AppID: e.AppID, AppKey: e.AppKey, Param: e.Param}, nil
		}
	}
	for _, e := range cloud {
		if e.URL == url {
			typ := e.Type
			if typ == 0 {
				typ = requestedType
			}
			return Context{Type: typ}, nil
		}
	}
	return Context{}, ErrUnknownURL
}
