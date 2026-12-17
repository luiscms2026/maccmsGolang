package safety

import (
	"context"
	"sort"
	"sync"
)

// MemoryIntegrityStore 是 IntegrityStore 的内存实现，仅供测试与本地开发；
// 不跨进程共享，不得用于持久化真实数据。它忠实模拟 id 自增、id 升序/倒序
// 与条件更新语义（GORM 适配器同样提供）。
type MemoryIntegrityStore struct {
	mu      sync.Mutex
	nextID  int64
	scans   map[int64]*IntegrityScan
	results map[int64][]IntegrityResult // scanID -> rows（id 升序）
}

// NewMemoryIntegrityStore 返回空的内存完整性扫描存储。
func NewMemoryIntegrityStore() *MemoryIntegrityStore {
	return &MemoryIntegrityStore{
		nextID:  1,
		scans:   make(map[int64]*IntegrityScan),
		results: make(map[int64][]IntegrityResult),
	}
}

func (m *MemoryIntegrityStore) CountActive(_ context.Context) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, s := range m.scans {
		if s.Status == StatusQueued || s.Status == StatusRunning {
			n++
		}
	}
	return n, nil
}

func (m *MemoryIntegrityStore) Insert(_ context.Context, s *IntegrityScan) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *s
	cp.ID = m.nextID
	m.nextID++
	m.scans[cp.ID] = &cp
	*s = cp
	return nil
}

func (m *MemoryIntegrityStore) Find(_ context.Context, id int64) (*IntegrityScan, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.scans[id]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneIntegrityScan(s), nil
}

func (m *MemoryIntegrityStore) Latest(_ context.Context) (*IntegrityScan, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var best *IntegrityScan
	for _, s := range m.scans {
		if best == nil || s.ID > best.ID {
			best = s
		}
	}
	if best == nil {
		return nil, nil
	}
	return cloneIntegrityScan(best), nil
}

func (m *MemoryIntegrityStore) Claim(_ context.Context, id int64, startedAt string) (ClaimOutcome, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.scans[id]
	if !ok {
		return AlreadyFinished, nil
	}
	switch s.Status {
	case StatusQueued:
		s.Status = StatusRunning
		s.StartedAt = &startedAt
		return ClaimedFresh, nil
	case StatusRunning:
		return RecoveredFromCrash, nil
	default:
		return AlreadyFinished, nil
	}
}

func (m *MemoryIntegrityStore) RestartAfterCrash(_ context.Context, id int64, startedAt string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.scans[id]
	if !ok {
		return ErrNotFound
	}
	if s.Status == StatusRunning {
		s.StartedAt = &startedAt
	}
	return nil
}

func (m *MemoryIntegrityStore) DeleteResults(_ context.Context, scanID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.results, scanID)
	return nil
}

func (m *MemoryIntegrityStore) InsertResults(_ context.Context, results []IntegrityResult) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := m.results[results[0].ScanID]
	for i := range results {
		cp := results[i]
		cp.ID = m.nextResultID(rows)
		rows = append(rows, cp)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	m.results[results[0].ScanID] = rows
	return nil
}

func (m *MemoryIntegrityStore) nextResultID(rows []IntegrityResult) int64 {
	max := int64(0)
	for _, r := range rows {
		if r.ID > max {
			max = r.ID
		}
	}
	return max + 1
}

func (m *MemoryIntegrityStore) ListResults(_ context.Context, scanID int64) ([]IntegrityResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := m.results[scanID]
	out := make([]IntegrityResult, len(rows))
	copy(out, rows)
	return out, nil
}

func (m *MemoryIntegrityStore) MarkDone(_ context.Context, id int64, d IntegrityDoneMeta, finishedAt string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.scans[id]
	if !ok {
		return ErrNotFound
	}
	if s.Status != StatusRunning {
		return nil
	}
	s.Status = StatusDone
	s.FinishedAt = &finishedAt
	s.ManifestGeneratedAt = d.ManifestGeneratedAt
	incVendor := d.IncludeVendor
	s.IncludeVendor = &incVendor
	mfc := d.ManifestFileCount
	s.ManifestFileCount = &mfc
	sfc := d.ScannedFileCount
	s.ScannedFileCount = &sfc
	mc := d.ModifiedCount
	s.ModifiedCount = &mc
	mic := d.MissingCount
	s.MissingCount = &mic
	ec := d.ExtraCount
	s.ExtraCount = &ec
	return nil
}

func (m *MemoryIntegrityStore) MarkFailed(_ context.Context, id int64, message, finishedAt string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.scans[id]
	if !ok {
		return ErrNotFound
	}
	if s.Status != StatusQueued && s.Status != StatusRunning {
		return nil
	}
	s.Status = StatusFailed
	s.ErrorMessage = &message
	s.FinishedAt = &finishedAt
	return nil
}

// Scans 返回按 id 升序的扫描行副本（测试辅助）。
func (m *MemoryIntegrityStore) Scans() []IntegrityScan {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]IntegrityScan, 0, len(m.scans))
	for _, s := range m.scans {
		out = append(out, *cloneIntegrityScan(s))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// MemoryMalwareStore 是 MalwareStore 的内存实现，仅供测试与本地开发。
type MemoryMalwareStore struct {
	mu      sync.Mutex
	nextID  int64
	scans   map[int64]*MalwareScan
	results map[int64][]MalwareHit // scanID -> rows（id 升序）
}

// NewMemoryMalwareStore 返回空的内存挂马扫描存储。
func NewMemoryMalwareStore() *MemoryMalwareStore {
	return &MemoryMalwareStore{
		nextID:  1,
		scans:   make(map[int64]*MalwareScan),
		results: make(map[int64][]MalwareHit),
	}
}

func (m *MemoryMalwareStore) CountActive(_ context.Context) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, s := range m.scans {
		if s.Status == StatusQueued || s.Status == StatusRunning {
			n++
		}
	}
	return n, nil
}

func (m *MemoryMalwareStore) Insert(_ context.Context, s *MalwareScan) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *s
	cp.ID = m.nextID
	m.nextID++
	m.scans[cp.ID] = &cp
	*s = cp
	return nil
}

func (m *MemoryMalwareStore) Find(_ context.Context, id int64) (*MalwareScan, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.scans[id]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneMalwareScan(s), nil
}

func (m *MemoryMalwareStore) Claim(_ context.Context, id int64, startedAt string) (ClaimOutcome, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.scans[id]
	if !ok {
		return AlreadyFinished, nil
	}
	switch s.Status {
	case StatusQueued:
		s.Status = StatusRunning
		s.StartedAt = &startedAt
		return ClaimedFresh, nil
	case StatusRunning:
		return RecoveredFromCrash, nil
	default:
		return AlreadyFinished, nil
	}
}

func (m *MemoryMalwareStore) RestartAfterCrash(_ context.Context, id int64, startedAt string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.scans[id]
	if !ok {
		return ErrNotFound
	}
	if s.Status == StatusRunning {
		s.StartedAt = &startedAt
	}
	return nil
}

func (m *MemoryMalwareStore) DeleteResults(_ context.Context, scanID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.results, scanID)
	return nil
}

func (m *MemoryMalwareStore) InsertResults(_ context.Context, hits []MalwareHit) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := m.results[hits[0].ScanID]
	for i := range hits {
		cp := hits[i]
		cp.ID = m.nextHitID(rows)
		rows = append(rows, cp)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	m.results[hits[0].ScanID] = rows
	return nil
}

func (m *MemoryMalwareStore) nextHitID(rows []MalwareHit) int64 {
	max := int64(0)
	for _, r := range rows {
		if r.ID > max {
			max = r.ID
		}
	}
	return max + 1
}

func (m *MemoryMalwareStore) ListResults(_ context.Context, scanID int64) ([]MalwareHit, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := m.results[scanID]
	out := make([]MalwareHit, len(rows))
	copy(out, rows)
	return out, nil
}

func (m *MemoryMalwareStore) MarkDone(_ context.Context, id int64, d MalwareDoneMeta, finishedAt string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.scans[id]
	if !ok {
		return ErrNotFound
	}
	if s.Status != StatusRunning {
		return nil
	}
	s.Status = StatusDone
	s.FinishedAt = &finishedAt
	hc := d.HitCount
	s.HitCount = &hc
	s.Truncated = d.Truncated
	fp := d.ConfirmFingerprint
	s.ConfirmFingerprint = &fp
	return nil
}

func (m *MemoryMalwareStore) MarkFailed(_ context.Context, id int64, message, finishedAt string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.scans[id]
	if !ok {
		return ErrNotFound
	}
	if s.Status != StatusQueued && s.Status != StatusRunning {
		return nil
	}
	s.Status = StatusFailed
	s.ErrorMessage = &message
	s.FinishedAt = &finishedAt
	return nil
}

func (m *MemoryMalwareStore) List(_ context.Context, page, perPage int) ([]MalwareScan, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	all := make([]*MalwareScan, 0, len(m.scans))
	for _, s := range m.scans {
		all = append(all, s)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].ID > all[j].ID })

	total := int64(len(all))
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	start := (page - 1) * perPage
	if start > len(all) {
		start = len(all)
	}
	end := start + perPage
	if end > len(all) {
		end = len(all)
	}
	out := make([]MalwareScan, 0, end-start)
	for _, s := range all[start:end] {
		out = append(out, *cloneMalwareScan(s))
	}
	return out, total, nil
}

// Scans 返回按 id 升序的扫描行副本（测试辅助）。
func (m *MemoryMalwareStore) Scans() []MalwareScan {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]MalwareScan, 0, len(m.scans))
	for _, s := range m.scans {
		out = append(out, *cloneMalwareScan(s))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// MemoryManifest 是 ManifestStore 的内存实现，仅供测试与本地开发。
type MemoryManifest struct {
	// Stored 是对象存储里的清单；nil 表示清单不存在。
	Stored *Manifest
	// Unreachable 为 true 时 Exists/Load 返回 ErrIntegrityStorageUnreachable。
	Unreachable bool
}

// NewMemoryManifest 返回以 m 为内容的清单存储（nil 表示尚未生成）。
func NewMemoryManifest(m *Manifest) *MemoryManifest {
	return &MemoryManifest{Stored: m}
}

func (m *MemoryManifest) Exists(_ context.Context) (bool, error) {
	if m.Unreachable {
		return false, ErrIntegrityStorageUnreachable
	}
	return m.Stored != nil, nil
}

func (m *MemoryManifest) Load(_ context.Context) (*Manifest, error) {
	if m.Unreachable {
		return nil, ErrIntegrityStorageUnreachable
	}
	if m.Stored == nil {
		return nil, nil
	}
	cp := *m.Stored
	cp.Files = make(map[string]string, len(m.Stored.Files))
	for k, v := range m.Stored.Files {
		cp.Files[k] = v
	}
	return &cp, nil
}

// MemoryConfig 是 ConfigSource 的内存实现，仅供测试与本地开发。它保存一份
// 可读写的安全体检配置快照（含 secret 原文与 security scope），UpdateSecurity
// 只合并 patch（fix 只改提交字段的口径在服务层保证，本实现只做合并）。
type MemoryConfig struct {
	DebugMode     bool
	SecretValues  map[string]string
	SecurityScope map[string]any
	HostValues    map[string]string
	SiteURLValue  string
	Writable      bool
	UploadOffend  []string

	mu             sync.Mutex
	lastPatch      map[string]any
	updateSecurity func(ctx context.Context, patch map[string]any) error
}

// NewMemoryConfig 返回空的 MemoryConfig。
func NewMemoryConfig() *MemoryConfig {
	return &MemoryConfig{
		SecretValues:  map[string]string{},
		SecurityScope: map[string]any{},
		HostValues:    map[string]string{},
	}
}

func (m *MemoryConfig) Debug() bool                       { return m.DebugMode }
func (m *MemoryConfig) Secrets() map[string]string        { return m.SecretValues }
func (m *MemoryConfig) Security() map[string]any          { return m.SecurityScope }
func (m *MemoryConfig) Hosts() map[string]string          { return m.HostValues }
func (m *MemoryConfig) SiteURL() string                   { return m.SiteURLValue }
func (m *MemoryConfig) RuntimeWritable() bool             { return m.Writable }
func (m *MemoryConfig) PublicUploadExecutables() []string { return m.UploadOffend }

// UpdateSecurity 合并 patch 到 security scope 并记录本次提交的补丁。
func (m *MemoryConfig) UpdateSecurity(ctx context.Context, patch map[string]any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.updateSecurity != nil {
		if err := m.updateSecurity(ctx, patch); err != nil {
			return err
		}
	}
	for k, v := range patch {
		m.SecurityScope[k] = v
	}
	m.lastPatch = patch
	return nil
}

// SetUpdateSecurity 注入更新回调（测试可注入失败以做故障注入）。
func (m *MemoryConfig) SetUpdateSecurity(fn func(ctx context.Context, patch map[string]any) error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.updateSecurity = fn
}

// LastPatch 返回最近一次 UpdateSecurity 收到的补丁（测试辅助，断言 fix 只改
// 提交字段）。
func (m *MemoryConfig) LastPatch() map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]any, len(m.lastPatch))
	for k, v := range m.lastPatch {
		out[k] = v
	}
	return out
}

func cloneIntegrityScan(s *IntegrityScan) *IntegrityScan {
	if s == nil {
		return nil
	}
	cp := *s
	if s.RequestedBy != nil {
		v := *s.RequestedBy
		cp.RequestedBy = &v
	}
	if s.ManifestGeneratedAt != nil {
		v := *s.ManifestGeneratedAt
		cp.ManifestGeneratedAt = &v
	}
	if s.IncludeVendor != nil {
		v := *s.IncludeVendor
		cp.IncludeVendor = &v
	}
	if s.ManifestFileCount != nil {
		v := *s.ManifestFileCount
		cp.ManifestFileCount = &v
	}
	if s.ScannedFileCount != nil {
		v := *s.ScannedFileCount
		cp.ScannedFileCount = &v
	}
	if s.ModifiedCount != nil {
		v := *s.ModifiedCount
		cp.ModifiedCount = &v
	}
	if s.MissingCount != nil {
		v := *s.MissingCount
		cp.MissingCount = &v
	}
	if s.ExtraCount != nil {
		v := *s.ExtraCount
		cp.ExtraCount = &v
	}
	if s.ErrorMessage != nil {
		v := *s.ErrorMessage
		cp.ErrorMessage = &v
	}
	if s.StartedAt != nil {
		v := *s.StartedAt
		cp.StartedAt = &v
	}
	if s.FinishedAt != nil {
		v := *s.FinishedAt
		cp.FinishedAt = &v
	}
	return &cp
}

func cloneMalwareScan(s *MalwareScan) *MalwareScan {
	if s == nil {
		return nil
	}
	cp := *s
	if s.RequestedBy != nil {
		v := *s.RequestedBy
		cp.RequestedBy = &v
	}
	if s.HitCount != nil {
		v := *s.HitCount
		cp.HitCount = &v
	}
	if s.ConfirmFingerprint != nil {
		v := *s.ConfirmFingerprint
		cp.ConfirmFingerprint = &v
	}
	if s.ErrorMessage != nil {
		v := *s.ErrorMessage
		cp.ErrorMessage = &v
	}
	if s.StartedAt != nil {
		v := *s.StartedAt
		cp.StartedAt = &v
	}
	if s.FinishedAt != nil {
		v := *s.FinishedAt
		cp.FinishedAt = &v
	}
	return &cp
}
