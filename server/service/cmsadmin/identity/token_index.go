package identity

import (
	"context"
	"sort"
	"sync"
	"time"
)

// MapIndex 是 TokenIndex 的内存实现（单机替身），带 TTL 淘汰。
// 生产应替换为 Redis Set 实现（对齐 v11 auth:admin:idx:<id>，待联调）。
type MapIndex struct {
	mu  sync.Mutex
	idx map[uint]map[string]time.Time // userID -> token -> expireAt（零值表示不过期）
}

// NewMapIndex 构造空的内存反向索引。
func NewMapIndex() *MapIndex {
	return &MapIndex{idx: make(map[uint]map[string]time.Time)}
}

func (m *MapIndex) Add(_ context.Context, userID uint, token string, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.idx[userID] == nil {
		m.idx[userID] = make(map[string]time.Time)
	}
	if ttl > 0 {
		m.idx[userID][token] = time.Now().Add(ttl)
	} else {
		m.idx[userID][token] = time.Time{}
	}
	return nil
}

func (m *MapIndex) Members(_ context.Context, userID uint) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	var out []string
	for token, exp := range m.idx[userID] {
		if !exp.IsZero() && now.After(exp) {
			continue
		}
		out = append(out, token)
	}
	sort.Strings(out)
	return out, nil
}

func (m *MapIndex) Delete(_ context.Context, userID uint) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.idx, userID)
	return nil
}

// MapCache 是 RevocationCache 的内存实现（对应 GVA global.BlackCache 的单机替身）。
type MapCache struct {
	mu sync.Mutex
	m  map[string]struct{}
}

// NewMapCache 构造空的内存撤销缓存。
func NewMapCache() *MapCache {
	return &MapCache{m: make(map[string]struct{})}
}

func (c *MapCache) Set(token string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m[token] = struct{}{}
}

func (c *MapCache) Get(token string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.m[token]
	return ok
}
