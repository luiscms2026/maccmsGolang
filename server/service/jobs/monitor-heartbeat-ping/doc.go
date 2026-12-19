// Package heartbeatping implements the D15 监控外部心跳 command slice: the
// `monitor:heartbeat-ping` scheduled command that sends one external heartbeat
// GET to the operator-configured `monitor.heartbeat_url` (e.g. a
// healthchecks.io `https://hc-ping.com/<uuid>`), mirroring v11
// app/common/command/MonitorHeartbeatPing.php,
// app/common/service/monitor/MonitorHeartbeatPinger.php and
// app/common/service/monitor/MonitorSwitch.php (issue #517/#605/#607).
//
// The command is fail-closed and never reports a false success:
//
//   - monitor.enabled=false → output "monitor disabled", exit 0 (no request).
//   - heartbeat_url empty/whitespace → output "未配置", exit 0 (no request).
//   - SSRF-blocked target, DNS failure, network failure, timeout, 4xx/5xx or an
//     over-size body → visible failure (exit 1), never a success.
//   - 2xx/3xx → success (exit 0). 3xx is NOT followed (v11 follow=false).
//
// The outbound GET goes through this package's own SSRF guard: scheme
// whitelist (http/https), literal-IP and non-canonical-literal blacklist, and
// DNS resolution with an all-candidate-IPs-must-be-public check. The
// `monitor.webhook_allow_private` flag (issue #607) skips the private-network
// check exactly as v11 MonitorHeartbeatPinger does via
// SafeHttpClient::withPrivateNetworkAllowed().
//
// Failures are logged with the target host only — never the full URL (the
// heartbeat URL's path carries the uuid credential), reproducing v11
// "监控外部心跳失败：host=%s，%s".
//
// The package is self-contained: the config source, HTTP transport, DNS
// resolver and logger are injected, so tests run against synthetic values only
// (no database, no real network, no real data). Out of scope for this slice
// and left to the integrator (16 jobs / D01 config): the ScheduleRegistry entry
// (key monitor_heartbeat_ping, every_cycle 60s), the scheduleCommandRunner
// dispatch, the `monitor` config-scope GORM adapter, and the production zap
// logger wiring. The static SSRF check performed when *saving*
// monitor.heartbeat_url (`monitor_heartbeat_url_blocked`, errors.tsv:162) also
// belongs to the D01 config-save slice, not here.
package heartbeatping
