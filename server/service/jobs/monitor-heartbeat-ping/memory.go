package heartbeatping

import (
	"context"
	"sync"
)

// MemoryConfigSource is an in-memory ConfigSource for tests and local
// development. It is not shared across processes and must not be used to
// persist real data.
type MemoryConfigSource struct {
	mu  sync.RWMutex
	cfg MonitorConfig
}

// NewMemoryConfigSource returns an in-memory source seeded with cfg.
func NewMemoryConfigSource(cfg MonitorConfig) *MemoryConfigSource {
	return &MemoryConfigSource{cfg: cfg}
}

// Set replaces the stored config (test convenience).
func (m *MemoryConfigSource) Set(cfg MonitorConfig) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg = cfg
}

// MonitorConfig implements ConfigSource.
func (m *MemoryConfigSource) MonitorConfig(context.Context) (MonitorConfig, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfg, nil
}
