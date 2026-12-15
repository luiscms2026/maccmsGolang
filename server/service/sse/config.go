package sse

// Config mirrors the `sse` config scope of docs/contracts/sse.md §5. The HTTP
// adapter resolves these from the application config and passes them in; this
// package never reads global config directly.
type Config struct {
	// Enabled is the master switch. false => 403 sse_disabled.
	Enabled bool
	// MaxConnections is the per-node concurrent SSE connection cap.
	MaxConnections int
	// MaxLifetimeSec is the per-connection maximum lifetime; the server ends the
	// response at this point and the client reconnects with Last-Event-ID.
	MaxLifetimeSec int
	// WindowSize is the per-channel replay window entry count.
	WindowSize int
	// WindowTTLSec is the per-channel window TTL: that many seconds without a
	// new event expires the whole channel window.
	WindowTTLSec int
	// HeartbeatSec is the heartbeat interval: a `: hb` comment frame is emitted
	// when no real event has arrived for this long.
	HeartbeatSec int
}

// DefaultConfig returns the contract §5 defaults.
func DefaultConfig() Config {
	return Config{
		Enabled:        true,
		MaxConnections: 500,
		MaxLifetimeSec: 300,
		WindowSize:     200,
		WindowTTLSec:   3600,
		HeartbeatSec:   15,
	}
}

// DefaultWindowSize and DefaultWindowTTLSec are the EventWindow defaults called
// out by the task card (window_size=200 / window_ttl_sec=3600); they match the
// contract defaults above.
const (
	DefaultWindowSize   = 200
	DefaultWindowTTLSec = 3600
)
