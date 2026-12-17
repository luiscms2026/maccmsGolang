package safety

import "context"

// Enqueuer 把一条 job 投递到给定队列名（v11 Queue::push）。队列名必须是
// integrity.scan / malware.scan；payload 是已序列化的 job 数据。生产适配器是
// Valkey RPUSH；nil 或缺依赖时 Trigger fail-closed（补偿已提交的任务行并返回
// 错误，绝不假成功）。
type Enqueuer func(ctx context.Context, queueName string, payload []byte) error

// ManifestStore 是完整性清单基线的读取边界（对象存储 s3 磁盘）。生产适配器读
// RustFS 里的 integrity/manifest.json；MemoryManifest 供测试。读不到清单返回
// (false, nil)（"没有基线"），对象存储不可达返回 ErrIntegrityStorageUnreachable
// （与"清单确实不存在"区分，v11 IntegrityManifestService）。
type ManifestStore interface {
	// Exists 报告清单是否已生成；存储不可达时返回 ErrIntegrityStorageUnreachable。
	Exists(ctx context.Context) (bool, error)
	// Load 返回清单内容；不存在返回 (nil, nil)；不可达返回
	// ErrIntegrityStorageUnreachable。
	Load(ctx context.Context) (*Manifest, error)
}

// ConfigSource 是安全体检读取运行时配置的边界。它只暴露检查所需的原始值——
// 本包绝不把 secret 原文写进返回值或日志（18K-A 硬约束 3）。生产适配器读
// .env/config()；MemoryConfig 供测试。
type ConfigSource interface {
	// Debug 报告 app debug 模式（APP_DEBUG）。
	Debug() bool
	// Secrets 返回五个 secret 的运行时原文：db_password、cache_password、
	// s3_key、s3_secret、meili_master_key。
	Secrets() map[string]string
	// Security 返回 security scope 配置（键 => 值）。
	Security() map[string]any
	// Hosts 返回主机/端点值：mysql、valkey、meili、s3_endpoint。
	Hosts() map[string]string
	// SiteURL 返回配置的站点 URL（未配置返回 ""）。
	SiteURL() string
	// RuntimeWritable 报告 runtime/ 目录是否可写（文件系统检查，生产接线时
	// 由整合人接真实 is_writable）。
	RuntimeWritable() bool
	// PublicUploadExecutables 返回 public/storage 下可执行扩展名文件的相对
	// 路径列表（文件系统检查，生产接线时接真实遍历）。
	PublicUploadExecutables() []string
	// UpdateSecurity 写入 security scope 补丁（fix 只传 changed 的键）。
	UpdateSecurity(ctx context.Context, patch map[string]any) error
}

// IntegrityStore 是完整性扫描的持久化边界（integrity_scan +
// integrity_scan_result）。GORM 适配器生产实现，MemoryIntegrityStore 供测试。
type IntegrityStore interface {
	// CountActive 返回 status IN (queued, running) 的扫描数（触发幂等守卫）。
	CountActive(ctx context.Context) (int, error)
	// Insert 登记一行 queued 扫描，并回填 ID。
	Insert(ctx context.Context, s *IntegrityScan) error
	// Find 返回扫描行，不存在返回 ErrNotFound。
	Find(ctx context.Context, id int64) (*IntegrityScan, error)
	// Latest 返回最新一行扫描（id desc），不存在返回 (nil, nil)。
	Latest(ctx context.Context) (*IntegrityScan, error)
	// Claim 做 queued→running 条件更新并裁决（v11 claim）。
	Claim(ctx context.Context, id int64, startedAt string) (ClaimOutcome, error)
	// RestartAfterCrash 刷新 running 任务的 started_at（RecoveredFromCrash 留痕）。
	RestartAfterCrash(ctx context.Context, id int64, startedAt string) error
	// DeleteResults 删除该扫描的旧差异行（RecoveredFromCrash 重跑清理）。
	DeleteResults(ctx context.Context, scanID int64) error
	// InsertResults 写入差异行并回填 ID。
	InsertResults(ctx context.Context, results []IntegrityResult) error
	// ListResults 按 id 升序返回该扫描的差异行。
	ListResults(ctx context.Context, scanID int64) ([]IntegrityResult, error)
	// MarkDone 把 running 扫描置 done 并落元数据。
	MarkDone(ctx context.Context, id int64, d IntegrityDoneMeta, finishedAt string) error
	// MarkFailed 把 queued/running 扫描置 failed 并留痕。
	MarkFailed(ctx context.Context, id int64, message, finishedAt string) error
}

// MalwareStore 是挂马扫描的持久化边界（malware_scan + malware_scan_result）。
// GORM 适配器生产实现，MemoryMalwareStore 供测试。
type MalwareStore interface {
	// CountActive 返回 status IN (queued, running) 的扫描数（触发幂等守卫）。
	CountActive(ctx context.Context) (int, error)
	// Insert 登记一行 queued 扫描，并回填 ID。
	Insert(ctx context.Context, s *MalwareScan) error
	// Find 返回扫描行，不存在返回 ErrNotFound。
	Find(ctx context.Context, id int64) (*MalwareScan, error)
	// Claim 做 queued→running 条件更新并裁决（v11 claim）。
	Claim(ctx context.Context, id int64, startedAt string) (ClaimOutcome, error)
	// RestartAfterCrash 刷新 running 任务的 started_at。
	RestartAfterCrash(ctx context.Context, id int64, startedAt string) error
	// DeleteResults 删除该扫描的旧命中行（RecoveredFromCrash 重跑清理）。
	DeleteResults(ctx context.Context, scanID int64) error
	// InsertResults 写入命中行并回填 ID。
	InsertResults(ctx context.Context, hits []MalwareHit) error
	// ListResults 按 id 升序返回该扫描的命中行。
	ListResults(ctx context.Context, scanID int64) ([]MalwareHit, error)
	// MarkDone 把 running 扫描置 done 并落元数据（含确认指纹）。
	MarkDone(ctx context.Context, id int64, d MalwareDoneMeta, finishedAt string) error
	// MarkFailed 把 queued/running 扫描置 failed 并留痕。
	MarkFailed(ctx context.Context, id int64, message, finishedAt string) error
	// List 按 id 倒序分页返回扫描任务（v11 list）。
	List(ctx context.Context, page, perPage int) ([]MalwareScan, int64, error)
}
