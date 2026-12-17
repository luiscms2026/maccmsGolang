package backup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"
)

// ObjectStore 是隔离 RustFS 桶的边界：备份产物的所有字节读写只经此接口，
// 绝不经过节点本地文件系统（"备份产物不落本地盘"由构造保证）。生产侧用
// S3/RustFS 适配器实现；测试用 MemoryObjectStore。本接口刻意不含 DEL/FLUSH，
// 误接线的调用方无法清空桶。
type ObjectStore interface {
	// Put 原子写入一份对象（同 key 重写替换旧版本，恰好保留一份）。
	Put(ctx context.Context, key string, data []byte) error
	// Get 读取对象字节；不存在返回 ErrObjectNotFound。
	Get(ctx context.Context, key string) ([]byte, error)
	// Delete 删除对象；删不存在的 key 是幂等 no-op。
	Delete(ctx context.Context, key string) error
}

// ErrObjectNotFound 是对象不存在。
var ErrObjectNotFound = errors.New("backup: object not found")

// Digest 返回 data 的小写十六进制 sha256 与字节长度——对象完整性的唯一事实
// 来源，Put（登记元数据）与 Get（读时校验）共用。
func Digest(data []byte) (checksum string, size int64) {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), int64(len(data))
}

// MemoryObjectStore 是内存版 ObjectStore，供测试与本地开发。它把对象字节放
// 在普通 map 里，不得用于持久化真实数据。
type MemoryObjectStore struct {
	mu      sync.RWMutex
	objects map[string][]byte
	failPut error
	failGet error
}

// NewMemoryObjectStore 返回空的内存对象存储。
func NewMemoryObjectStore() *MemoryObjectStore {
	return &MemoryObjectStore{objects: make(map[string][]byte)}
}

// Put 实现 ObjectStore。
func (m *MemoryObjectStore) Put(_ context.Context, key string, data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failPut != nil {
		return m.failPut
	}
	m.objects[key] = append([]byte(nil), data...)
	return nil
}

// Get 实现 ObjectStore。
func (m *MemoryObjectStore) Get(_ context.Context, key string) ([]byte, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.failGet != nil {
		return nil, m.failGet
	}
	if b, ok := m.objects[key]; ok {
		return append([]byte(nil), b...), nil
	}
	return nil, ErrObjectNotFound
}

// Delete 实现 ObjectStore。
func (m *MemoryObjectStore) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.objects, key)
	return nil
}

// SetFailPut 让 Put 返回 err 而不写入（故障注入）。
func (m *MemoryObjectStore) SetFailPut(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failPut = err
}

// SetFailGet 让 Get 返回 err（故障注入）。
func (m *MemoryObjectStore) SetFailGet(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failGet = err
}

// Has 报告 key 是否存在（测试助手）。
func (m *MemoryObjectStore) Has(key string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.objects[key]
	return ok
}

// Count 返回对象数量（测试助手）。
func (m *MemoryObjectStore) Count() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.objects)
}
