package safety

// IntegrityScan 是 integrity_scan 的一行（v11 同表）。清单字段
// （ManifestGeneratedAt/IncludeVendor/ManifestFileCount）与差异计数字段
// （ModifiedCount/MissingCount/ExtraCount）只在扫描完成时写入；queued/running
// 阶段为 nil。
type IntegrityScan struct {
	ID                  int64
	Status              Status
	RequestedBy         *int64
	ManifestGeneratedAt *string
	IncludeVendor       *bool
	ManifestFileCount   *int
	ScannedFileCount    *int
	ModifiedCount       *int
	MissingCount        *int
	ExtraCount          *int
	ErrorMessage        *string
	CreatedAt           string
	StartedAt           *string
	FinishedAt          *string
}

// IntegrityResultCategory 是 integrity_scan_result.category 的编码
// （v11 IntegrityScanService CATEGORY_*）。
type IntegrityResultCategory int

const (
	// CategoryModified 是 0：清单有、本地也有，但 sha256 不一致。
	CategoryModified IntegrityResultCategory = 0
	// CategoryMissing 是 1：清单有、本地缺失。
	CategoryMissing IntegrityResultCategory = 1
	// CategoryExtra 是 2：本地有、清单没有。
	CategoryExtra IntegrityResultCategory = 2
)

// IntegrityResult 是 integrity_scan_result 的一行差异明细。
type IntegrityResult struct {
	ID             int64
	ScanID         int64
	Category       IntegrityResultCategory
	Path           string
	ExpectedSHA256 *string
	ActualSHA256   *string
	CreatedAt      string
}

// IntegrityDiff 是一次清单比对的三类差异明细（modified/missing/extra），
// 对应查询端点的三个数组字段。
type IntegrityDiff struct {
	Modified []DiffEntry `json:"modified"`
	Missing  []DiffEntry `json:"missing"`
	Extra    []DiffEntry `json:"extra"`
}

// DiffEntry 是一条差异明细的对外形状（v11 format 的条目）。
type DiffEntry struct {
	Path           string  `json:"path"`
	ExpectedSHA256 *string `json:"expected_sha256"`
	ActualSHA256   *string `json:"actual_sha256"`
}

// Manifest 是完整性清单的解析结果（v11 IntegrityManifestService::load）。
type Manifest struct {
	GeneratedAt   string
	IncludeVendor bool
	FileCount     int
	Files         map[string]string // path => sha256 hex
}

// MalwareScan 是 malware_scan 的一行（v11 同表）。
type MalwareScan struct {
	ID                 int64
	Status             Status
	RequestedBy        *int64
	HitCount           *int
	Truncated          bool
	ConfirmFingerprint *string
	ErrorMessage       *string
	CreatedAt          string
	StartedAt          *string
	FinishedAt         *string
}

// MalwareHit 是 malware_scan_result 的一行命中（v11 同表）。HitPreview 落库前
// 即已脱敏（铁律 4），不含原始 payload 子串。
type MalwareHit struct {
	ID         int64
	ScanID     int64
	TableName  string
	ColumnName string
	RowID      string
	Pattern    string
	HitPreview string
	CreatedAt  string
}

// CheckupItem 是安全体检报告的一个检查项（v11 SecurityCheckupService::item）。
type CheckupItem struct {
	ID         string `json:"id"`
	Level      string `json:"level"`
	Value      any    `json:"value"`
	Suggestion string `json:"suggestion"`
	Fixable    bool   `json:"fixable"`
	FixAction  string `json:"fix_action,omitempty"`
}

// FixResult 是一键修复的结果（v11 SecurityCheckupService::fix 返回值）。
// ConfigKey 为 nil 表示批量动作（enable_all_security / fix_all_recommended）；
// Value 对生成的审计密钥只回 "set"（不回显密钥原文）。
type FixResult struct {
	Action    string   `json:"action"`
	ConfigKey *string  `json:"config_key"`
	Value     any      `json:"value"`
	Changed   []string `json:"changed"`
	FixedBy   int64    `json:"fixed_by"`
	FixedAt   string   `json:"fixed_at"`
}

// IntegrityDoneMeta 是完整性扫描完成时落库的元数据（v11 complete 的 update）。
type IntegrityDoneMeta struct {
	ManifestGeneratedAt *string
	IncludeVendor       bool
	ManifestFileCount   int
	ScannedFileCount    int
	ModifiedCount       int
	MissingCount        int
	ExtraCount          int
}

// MalwareDoneMeta 是挂马扫描完成时落库的元数据（v11 complete 的 update）。
type MalwareDoneMeta struct {
	HitCount           int
	Truncated          bool
	ConfirmFingerprint string
}
