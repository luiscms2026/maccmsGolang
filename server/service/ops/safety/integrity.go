package safety

import (
	"context"
	"sort"
	"time"
)

// IntegrityScanService 实现文件完整性异步扫描的登记 + 状态机（v11
// IntegrityScanService）。真正的遍历/哈希/比对在 worker（integrity.scan）里
// 执行；本服务只做：登记任务行、投递队列、只读查询、状态机的条件更新。
//
// 幂等口径：
//   - 清单尚未生成 → 拒绝 422 integrity_manifest_missing，不创建任何任务行；
//   - 已有扫描处于 queued/running → 拒绝 422 integrity_scan_already_running；
//   - 扫描是只读比对，RecoveredFromCrash 可安全重来一遍（Complete 先清旧差异行）。
type IntegrityScanService struct {
	store    IntegrityStore
	manifest ManifestStore
	enqueue  Enqueuer
	now      func() time.Time
}

// IntegrityOption 配置 IntegrityScanService。
type IntegrityOption func(*IntegrityScanService)

// WithIntegrityClock 注入时钟（默认 time.Now）。
func WithIntegrityClock(now func() time.Time) IntegrityOption {
	return func(s *IntegrityScanService) { s.now = now }
}

// NewIntegrityScanService 返回以 store/manifest/enqueue 为边界的服务。
// enqueue 为 nil 时 Trigger fail-closed。
func NewIntegrityScanService(store IntegrityStore, manifest ManifestStore, enqueue Enqueuer, opts ...IntegrityOption) *IntegrityScanService {
	s := &IntegrityScanService{store: store, manifest: manifest, enqueue: enqueue, now: time.Now}
	for _, o := range opts {
		o(s)
	}
	return s
}

func (s *IntegrityScanService) nowTime() time.Time {
	if s.now == nil {
		return time.Now()
	}
	return s.now()
}

// Trigger 登记一次扫描任务并投递 integrity.scan 队列，返回任务详情（HTTP 适配
// 层据此回 201）。清单未生成或已有扫描在进行时拒绝，不创建任务行。
func (s *IntegrityScanService) Trigger(ctx context.Context, requestedBy *int64) (*IntegrityDetail, error) {
	exists, err := s.manifest.Exists(ctx)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrIntegrityManifestMissing
	}

	n, err := s.store.CountActive(ctx)
	if err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, ErrIntegrityScanAlreadyRunning
	}

	now := s.nowTime().Format(DateTimeLayout)
	row := &IntegrityScan{Status: StatusQueued, RequestedBy: requestedBy, CreatedAt: now}
	if err := s.store.Insert(ctx, row); err != nil {
		return nil, err
	}

	payload, err := marshalScanPayload(row.ID)
	if err != nil {
		return nil, err
	}
	if err := deliver(ctx, s.enqueue, QueueIntegrityScan, payload); err != nil {
		// 投递失败：补偿已提交的 queued 行，绝不假成功。
		_ = s.store.MarkFailed(ctx, row.ID, "投递 integrity.scan 队列失败："+err.Error(), s.nowTime().Format(DateTimeLayout))
		return nil, err
	}
	return s.Detail(ctx, row.ID)
}

// Latest 返回最近一次扫描详情；从未扫描过返回 never_scanned 状态壳，
// manifest_available 仍如实反映清单是否已生成（两件事独立）。
func (s *IntegrityScanService) Latest(ctx context.Context) (*IntegrityDetail, error) {
	row, err := s.store.Latest(ctx)
	if err != nil {
		return nil, err
	}
	if row == nil {
		available, aerr := s.manifestAvailableSafe(ctx)
		if aerr != nil {
			return nil, aerr
		}
		return &IntegrityDetail{Status: "never_scanned", ManifestAvailable: available}, nil
	}
	return s.detail(ctx, row)
}

// Detail 返回一次扫描详情，不存在返回 ErrNotFound。
func (s *IntegrityScanService) Detail(ctx context.Context, id int64) (*IntegrityDetail, error) {
	row, err := s.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.detail(ctx, row)
}

// Claim 是队列任务出队时的三态裁决（v11 claim）：queued→running 返回
// ClaimedFresh；running 返回 RecoveredFromCrash；done/failed/不存在返回
// AlreadyFinished。
func (s *IntegrityScanService) Claim(ctx context.Context, id int64) (ClaimOutcome, error) {
	return s.store.Claim(ctx, id, s.nowTime().Format(DateTimeLayout))
}

// RestartAfterCrash 刷新 running 任务的 started_at 留痕（v11 restartAfterCrash）。
func (s *IntegrityScanService) RestartAfterCrash(ctx context.Context, id int64) error {
	return s.store.RestartAfterCrash(ctx, id, s.nowTime().Format(DateTimeLayout))
}

// Complete 扫描完成：清掉旧差异行、写入本次差异、落三类计数、标记 done。清单
// 比对逻辑见 CompareManifest（本方法只做落库）。
func (s *IntegrityScanService) Complete(ctx context.Context, id int64, manifestGeneratedAt string, includeVendor bool, manifestFiles, localFiles map[string]string) error {
	diff := CompareManifest(manifestFiles, localFiles)

	now := s.nowTime().Format(DateTimeLayout)
	if err := s.store.DeleteResults(ctx, id); err != nil {
		return err
	}

	results := make([]IntegrityResult, 0, len(diff.Modified)+len(diff.Missing)+len(diff.Extra))
	for _, e := range diff.Modified {
		results = append(results, IntegrityResult{ScanID: id, Category: CategoryModified, Path: e.Path, ExpectedSHA256: e.ExpectedSHA256, ActualSHA256: e.ActualSHA256, CreatedAt: now})
	}
	for _, e := range diff.Missing {
		results = append(results, IntegrityResult{ScanID: id, Category: CategoryMissing, Path: e.Path, ExpectedSHA256: e.ExpectedSHA256, CreatedAt: now})
	}
	for _, e := range diff.Extra {
		results = append(results, IntegrityResult{ScanID: id, Category: CategoryExtra, Path: e.Path, ActualSHA256: e.ActualSHA256, CreatedAt: now})
	}
	if len(results) > 0 {
		if err := s.store.InsertResults(ctx, results); err != nil {
			return err
		}
	}

	var mgen *string
	if manifestGeneratedAt != "" {
		mgen = &manifestGeneratedAt
	}
	return s.store.MarkDone(ctx, id, IntegrityDoneMeta{
		ManifestGeneratedAt: mgen,
		IncludeVendor:       includeVendor,
		ManifestFileCount:   len(manifestFiles),
		ScannedFileCount:    len(localFiles),
		ModifiedCount:       len(diff.Modified),
		MissingCount:        len(diff.Missing),
		ExtraCount:          len(diff.Extra),
	}, s.nowTime().Format(DateTimeLayout))
}

// MarkFailed 把 queued/running 扫描置 failed 并留痕。
func (s *IntegrityScanService) MarkFailed(ctx context.Context, id int64, message string) error {
	return s.store.MarkFailed(ctx, id, message, s.nowTime().Format(DateTimeLayout))
}

// manifestAvailableSafe 是 manifest_available 的只读展示口径：对象存储不可达时
// 降级为 false，不让只读端点因为这一个展示字段整体失败（v11 18Q 缺陷修复 3）。
func (s *IntegrityScanService) manifestAvailableSafe(ctx context.Context) (bool, error) {
	available, err := s.manifest.Exists(ctx)
	if err != nil && Code(err) == CodeIntegrityStorageUnreachable {
		return false, nil
	}
	return available, err
}

// detail 把一个扫描行 + 差异明细格式化为对外详情（v11 format）。
func (s *IntegrityScanService) detail(ctx context.Context, row *IntegrityScan) (*IntegrityDetail, error) {
	available, err := s.manifestAvailableSafe(ctx)
	if err != nil {
		return nil, err
	}

	results, err := s.store.ListResults(ctx, row.ID)
	if err != nil {
		return nil, err
	}

	d := &IntegrityDetail{
		ID:                  row.ID,
		Status:              row.Status.String(),
		ManifestAvailable:   available,
		ManifestGeneratedAt: row.ManifestGeneratedAt,
		IncludeVendor:       row.IncludeVendor,
		ManifestFileCount:   row.ManifestFileCount,
		ScannedFileCount:    row.ScannedFileCount,
		ModifiedCount:       row.ModifiedCount,
		MissingCount:        row.MissingCount,
		ExtraCount:          row.ExtraCount,
		ErrorMessage:        row.ErrorMessage,
		CreatedAt:           row.CreatedAt,
		StartedAt:           row.StartedAt,
		FinishedAt:          row.FinishedAt,
		Modified:            []DiffEntry{},
		Missing:             []DiffEntry{},
		Extra:               []DiffEntry{},
	}

	for _, r := range results {
		entry := DiffEntry{Path: r.Path, ExpectedSHA256: r.ExpectedSHA256, ActualSHA256: r.ActualSHA256}
		switch r.Category {
		case CategoryModified:
			d.Modified = append(d.Modified, entry)
		case CategoryMissing:
			d.Missing = append(d.Missing, entry)
		default:
			d.Extra = append(d.Extra, entry)
		}
	}
	return d, nil
}

// IntegrityDetail 是一次完整性扫描的对外详情（v11 format/latest 返回值）。
type IntegrityDetail struct {
	ID                  int64       `json:"id"`
	Status              string      `json:"status"`
	ManifestAvailable   bool        `json:"manifest_available"`
	ManifestGeneratedAt *string     `json:"manifest_generated_at"`
	IncludeVendor       *bool       `json:"include_vendor"`
	ManifestFileCount   *int        `json:"manifest_file_count"`
	ScannedFileCount    *int        `json:"scanned_file_count"`
	ModifiedCount       *int        `json:"modified_count"`
	MissingCount        *int        `json:"missing_count"`
	ExtraCount          *int        `json:"extra_count"`
	ErrorMessage        *string     `json:"error_message"`
	CreatedAt           string      `json:"created_at"`
	StartedAt           *string     `json:"started_at"`
	FinishedAt          *string     `json:"finished_at"`
	Modified            []DiffEntry `json:"modified"`
	Missing             []DiffEntry `json:"missing"`
	Extra               []DiffEntry `json:"extra"`
}

// CompareManifest 做清单比对（v11 IntegrityScanService::complete 的差异判定）：
//   - modified：清单有、本地也有但 sha256 不同；
//   - missing：清单有、本地缺失；
//   - extra：本地有、清单没有。
//
// 结果按 path 排序，保证确定性。清单字段的哈希用 strings.EqualFold 判等（v11
// hash_equals 对同一字符串比对，两边都是十六进制小写，严格相等即可）。
func CompareManifest(manifestFiles, localFiles map[string]string) IntegrityDiff {
	diff := IntegrityDiff{Modified: []DiffEntry{}, Missing: []DiffEntry{}, Extra: []DiffEntry{}}

	paths := make([]string, 0, len(manifestFiles)+len(localFiles))
	seen := map[string]struct{}{}
	for p := range manifestFiles {
		if _, ok := seen[p]; !ok {
			seen[p] = struct{}{}
			paths = append(paths, p)
		}
	}
	for p := range localFiles {
		if _, ok := seen[p]; !ok {
			seen[p] = struct{}{}
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)

	for _, p := range paths {
		expected, inManifest := manifestFiles[p]
		actual, inLocal := localFiles[p]
		switch {
		case inManifest && !inLocal:
			diff.Missing = append(diff.Missing, DiffEntry{Path: p, ExpectedSHA256: &expected})
		case inManifest && inLocal && expected != actual:
			diff.Modified = append(diff.Modified, DiffEntry{Path: p, ExpectedSHA256: &expected, ActualSHA256: &actual})
		case !inManifest && inLocal:
			diff.Extra = append(diff.Extra, DiffEntry{Path: p, ActualSHA256: &actual})
		}
	}
	return diff
}
