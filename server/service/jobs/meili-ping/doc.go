// Package meiliping implements the D04 `meili:ping` command: a connectivity
// self-check that issues one `GET /version` against the Meilisearch instance
// described by the `config.meili` scope and reports reachability. It mirrors the
// v11 `app/common/command/MeiliPing.php:31` (commands.tsv row 28, domain 04).
//
// The contract is fail-closed: the command returns a non-nil error (→ non-zero
// exit code at the schedule.run worker) on every failure — unreachable host,
// transport error, timeout, non-2xx status, undecodable body — and only ever
// reports success after a real 200 response carrying a JSON object. It never
// fakes a success, never swallows a probe failure, and never echoes the Meili
// master key (the key only goes into the Authorization header, mirroring
// v11 MeiliClient::apiKeyOf). The success output is the v11 shape:
//
//	Meilisearch 可达：pkgVersion=<version> commitSha=<sha>
//
// A component is not the whole site: this package only implements the command
// handler body. Wiring is the integrator's serial job — (1) registering the
// `meili_ping` key + `meili:ping` command in the schedule registry, (2) adding
// its dispatch case in initialize/schedule_worker.go, and (3) resolving the
// `config.meili` scope (scheme/host/port/timeout/api_key/ssl_verify, with the
// v11 master-key precedence) into a meilihttp.Config before each run. It
// reuses the meilihttp.Config transport shape (and its default constants) so
// the integrator resolves one config for both this probe and the gateway/sync
// adapters. Only the isolated Meili stand-in is ever targeted; no real
// third-party instance is contacted.
package meiliping
