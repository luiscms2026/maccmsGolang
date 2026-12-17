// Package meilihttp implements the production Meilisearch HTTP client adapter
// for the D04 search domain. It is the transport layer that satisfies both the
// read-side gateway.Client (POST /indexes/{uid}/search) and the write-side
// meilisync.Client (POST /indexes/{uid}/documents?primaryKey=id and POST
// /indexes/{uid}/documents/delete-batch) boundaries, mirroring the v11
// hand-written curl client (app/common/service/search/MeiliClient.php).
//
// The client is transport-only: it performs exactly one request and reports
// success or failure. It never decides whether Meili should be used at all,
// whether to retry, or how a failure should degrade — those decisions belong to
// the gateway (a non-nil error folds into ok=false → MySQL fallback) and the
// sync service (logs and swallows). Every failure — unreachable host, timeout,
// non-2xx status, undecodable response body — is returned as a non-nil error.
//
// Wiring: the integrator constructs one *Client from the resolved config.meili
// scope (scheme/host/port/timeout/api_key/ssl_verify, with the master-key
// precedence applied) and passes it to both gateway.NewGateway and
// meilisync.NewSyncService. Only the isolated Meili stand-in is ever targeted;
// no real third-party instance is contacted.
package meilihttp
