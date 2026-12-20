package heartbeatping

import "testing"

// TestD15 is the domain-15 entry for this slice. The `monitor:heartbeat-ping`
// command is a scheduled cron command, not an HTTP route, so it has no V row in
// trace.tsv and no G row in cases.tsv (G05 is the *internal* Valkey heartbeat
// status read, a different slice). Its acceptance is the v11 feature test
// tests/Feature/Monitor/MonitorHeartbeatPingTest.php (E1–E7). This entry groups
// those cases under stable sub-test names so `go test -run '^TestD15$'` selects
// them instead of silently matching zero tests.
func TestD15(t *testing.T) {
	t.Run("E1_302_not_followed", TestClient302DoesNotFollow)
	t.Run("E2_status_boundaries", TestClientStatusBoundaries)
	t.Run("E4_private_dns_blocked", TestClientSSRFBlocked)
	t.Run("E5_whitespace_not_configured", TestPingerNotConfigured)
	t.Run("E6_timeout_fails_closed", TestSafeClientTimeoutEndToEnd)
	t.Run("log_masks_secret_path", TestPingerLogsHostNotURL)
	t.Run("command_exit_mapping", TestCommandRunMapsExitCodes)
	t.Run("switch_default_enabled", TestCommandDefaultEnabledOn)
}
