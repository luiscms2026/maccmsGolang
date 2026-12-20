// Package static_warm_task implements the D05 schema slice for the
// `static_warm_task` table (静态生成 / page_cache 预热任务状态机): an explicit,
// versioned DDL migration (NOT GORM AutoMigrate) consumed by the shared
// server/service/schema/versionledger service. It is the wiring bridge between
// the F00 version ledger and the D05 page-cache warm task slice
// (server/service/ssr/cachewarm), whose GORM store reads and writes this table
// but deliberately does not create it.
//
// Why not AutoMigrate: same rationale as service/schema/openapp, collect, vod,
// sign, themedisplay, annex and the sibling table-DDL slices — the F00 version
// ledger owns the full business-table lifecycle (apply in ascending version
// order, record each version in schema_migrations, reject duplicate/out-of-order
// versions, roll back the head). GORM AutoMigrate has no version ledger, cannot
// roll back, and would silently drift the table away from the v11 shape.
//
// # v11 alignment (final shape, ALTERs merged)
//
// The DDL mirrors the `static_warm_task` block of v11
// database/migrations/20260923000401_create_static_warm_task_tables.php
// (lines 32-47 — the first table of that single migration; the companion
// `static_warm_lock` table is the sibling F01241 slice) with the five later
// ALTER migrations merged in, so the single CREATE TABLE produces the final
// v11 shape (24 columns):
//
//   - 20260924001501 (devices / wap_skip_reason): devices JSON NULL
//     (after type_ids), wap_skip_reason TEXT NULL (after error_message);
//   - 20260924001901 (site_ids): site_ids JSON NULL (after devices);
//   - 20261001036001 (today): today TINYINT(1) UNSIGNED NOT NULL DEFAULT 0
//     (after force_refresh);
//   - 20261009077001 (category_ids / labels / rss_variants): category_ids JSON
//     NULL (after type_ids), labels JSON NULL (after category_ids),
//     rss_variants JSON NULL (after labels);
//   - 20261009083601 (unmade / vod_pages / progress_at / then_types): unmade
//     TINYINT(1) UNSIGNED NOT NULL DEFAULT 0 (after today), vod_pages JSON
//     NULL (after rss_variants), progress_at DATETIME NULL (after started_at),
//     then_types TINYINT(1) UNSIGNED NOT NULL DEFAULT 0 (after vod_pages).
//
// Merging the ALTERs follows the access_log / stat_session / topic convention
// ("subsequent ALTERs merged into the create statement so each CREATE TABLE
// produces the final table shape"); table-owners.tsv:53 marks static_warm_task
// 「保持业务语义，需核增量」 and these increments are exactly the eleven columns
// above.
//
// # v11 facts reproduced
//
//   - id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PK;
//   - status TINYINT UNSIGNED NOT NULL DEFAULT 0 — 0=queued 1=running 2=done
//     3=failed (driven by cachewarm.Register for queued / fail-closed failed and
//     the D16 static.warm worker for running/done/failed);
//   - requested_by INT UNSIGNED NULL — 发起预热的管理员 ID -> admin.id (审计用途,
//     软引用, 不加外键);
//   - page_types JSON NOT NULL — the only NOT NULL JSON column (登记时快照);
//     type_ids / devices / site_ids / category_ids / labels / rss_variants /
//     vod_pages are JSON NULL (登记时快照, 不随后续配置变更漂移);
//   - force_refresh TINYINT NOT NULL DEFAULT 0 — v11 explicitly `signed => true`,
//     NOT UNSIGNED (unlike status); today / unmade / then_types are v11 Phinx
//     `boolean` + `signed => false`, i.e. TINYINT(1) UNSIGNED;
//   - total_planned INT UNSIGNED NULL; success_count / failed_count INT UNSIGNED
//     NOT NULL DEFAULT 0;
//   - error_message TEXT NULL; wap_skip_reason TEXT NULL; created_at /
//     started_at / progress_at / finished_at DATETIME NULL;
//   - KEY idx_status (status) is the only secondary index (none of the five
//     ALTERs adds an index);
//   - no foreign key, no soft-delete column (预热任务硬删除语义);
//   - ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci.
//
// # Cross-directory divergence to reconcile (NOT fixable from this slice's
// # writable scope — flag for the integrator)
//
// The D05 service model server/service/ssr/cachewarm.Task binds the target list
// to a simplified explicit-URL column `urls JSON NOT NULL`
// (register(urls, force_refresh), the S50502 card's contract; see
// cachewarm/model.go:18-26 and cachewarm/gorm_store.go RegisterTask), whereas
// v11 stores `page_types` + `type_ids` (plus the merged ALTER columns) and
// resolves targets to URLs at runtime. This slice follows the repository-wide
// 「结构对齐 v11」 rule and creates the v11 columns (page_types / type_ids and the
// eleven ALTER columns); it does NOT add a `urls` column, because that would
// drift away from the v11 shape. The integrator must reconcile the two
// contracts before wiring — either adapt cachewarm.Task / cachewarm.gormStore
// to bind page_types/type_ids (v11-aligned), or, if the simplified
// explicit-URL contract is the accepted final Go contract, record that decision
// and replace page_types/type_ids with urls in this DDL (out of this slice's
// scope). Until that is decided, the cachewarm GORM store will not bind against
// a table created by this slice as written (its `urls` column does not exist in
// v11). This is an honest, recorded wiring item — not a silent pass.
//
// Reentrancy: MySQL DDL is not transactional. The single Up statement is
// therefore reentrant (CREATE TABLE IF NOT EXISTS) so a crash mid-apply
// self-heals on a later Up re-run, matching versionledger.GormStore's
// crash-consistency strategy.
//
// The integrator (serial wiring) concatenates Migrations() into the ordered
// migration list it feeds versionledger.Service.Up; this package only supplies
// the slice and does not run it, write business data, or register itself into
// initialize.businessMigrations (that wiring is the integrator's job).
package static_warm_task

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the static_warm_task table. It must be
// unique within the integrator's serial migration ordering and sort strictly
// after every version already wired into initialize.businessMigrations() (the
// current head is ai_response_feedback 20261016118102). It does NOT mirror the
// v11 Phinx number 20260923000401 — that number predates the already-applied
// head and would be a backward gap-fill (same convention as service/schema/
// annex, collect, stat_session, topic). Cross-reference to v11 is by table
// shape and migration name, not by ledger version number. 最终编号保留给整合人
// （编号保留给整合人）；the integrator renumbers on sibling collision without
// changing this DDL. The sibling static_warm_lock slice (F01241) should sort
// BEFORE this slice so the seeded lock row exists before any task registration
// (cachewarm's RegisterTask SELECT ... FOR UPDATE the lock row and fails-closed
// if it is missing).
const Version = 20261016118103

// migrationName mirrors the v11 migration class name (CreateStaticWarmTaskTables),
// narrowed to this slice's single table.
const migrationName = "create_static_warm_task_table"

// staticWarmTaskUp is the MySQL 8.4 DDL for static_warm_task, structurally
// identical to the static_warm_task block of v11
// database/migrations/20260923000401_create_static_warm_task_tables.php:32-47
// with the five later ALTERs merged in (final v11 column order):
//
//	id BIGINT UNSIGNED AUTO_INCREMENT
//	status TINYINT UNSIGNED NOT NULL DEFAULT 0
//	requested_by INT UNSIGNED NULL
//	page_types JSON NOT NULL
//	type_ids JSON NULL
//	category_ids JSON NULL          (20261009077001, after type_ids)
//	labels JSON NULL                (20261009077001)
//	rss_variants JSON NULL          (20261009077001)
//	vod_pages JSON NULL             (20261009083601, after rss_variants)
//	then_types TINYINT(1) UNSIGNED NOT NULL DEFAULT 0 (20261009083601)
//	devices JSON NULL               (20260924001501, after type_ids)
//	site_ids JSON NULL              (20260924001901, after devices)
//	force_refresh TINYINT NOT NULL DEFAULT 0        (v11 signed => true)
//	today TINYINT(1) UNSIGNED NOT NULL DEFAULT 0    (20261001036001, after force_refresh)
//	unmade TINYINT(1) UNSIGNED NOT NULL DEFAULT 0   (20261009083601, after today)
//	total_planned INT UNSIGNED NULL
//	success_count INT UNSIGNED NOT NULL DEFAULT 0
//	failed_count INT UNSIGNED NOT NULL DEFAULT 0
//	error_message TEXT NULL
//	wap_skip_reason TEXT NULL       (20260924001501, after error_message)
//	created_at DATETIME NULL
//	started_at DATETIME NULL
//	progress_at DATETIME NULL       (20261009083601, after started_at)
//	finished_at DATETIME NULL
//	PRIMARY KEY (id)
//	KEY idx_status (status)
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply is self-healed by a later Up re-run.
var staticWarmTaskUp = []string{
	`CREATE TABLE IF NOT EXISTS static_warm_task (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '任务 ID',
  status TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '任务状态 0=queued 1=running 2=done 3=failed',
  requested_by INT UNSIGNED NULL DEFAULT NULL COMMENT '发起预热的管理员 ID -> admin.id（审计用途，软引用，不加外键）',
  page_types JSON NOT NULL COMMENT '本次任务覆盖的页型清单（登记时快照，不随后续配置变更漂移）',
  type_ids JSON NULL DEFAULT NULL COMMENT '可选：仅生成这些目标主键（要求 page_types 恰好一个非 home 元素），为空表示按配置的上限全量遍历该页型',
  category_ids JSON NULL DEFAULT NULL COMMENT '详情页按分类限定（type_id IN），登记时快照；NULL 表示不限定（20261009077001 ALTER 合并）',
  labels JSON NULL DEFAULT NULL COMMENT 'label 页型的自定义页名清单，登记时快照；NULL 表示没有 label 目标（20261009077001 ALTER 合并）',
  rss_variants JSON NULL DEFAULT NULL COMMENT 'rss 页型的变体清单（index/baidu/google/so/sogou/bing/sm），登记时快照；NULL 表示没有 rss 目标（20261009077001 ALTER 合并）',
  vod_pages JSON NULL DEFAULT NULL COMMENT '影片附带预热的页（play/down/role/plot），登记时快照；NULL 表示只预热详情（20261009083601 ALTER 合并）',
  then_types TINYINT(1) UNSIGNED NOT NULL DEFAULT 0 COMMENT '详情预热完接着预热 category_ids 分类页（v10 jump），登记时快照（20261009083601 ALTER 合并）',
  devices JSON NULL DEFAULT NULL COMMENT '本次任务覆盖的设备清单（["pc"]/["pc","wap"]），登记时快照；NULL 时按 ["pc"] 处理（20260924001501 ALTER 合并）',
  site_ids JSON NULL DEFAULT NULL COMMENT '本次任务覆盖的站点 id 清单（0=默认站点，其余为 site.id），登记时快照；NULL 表示全部站点（20260924001901 ALTER 合并）',
  force_refresh TINYINT NOT NULL DEFAULT 0 COMMENT '是否绕过已有缓存强制重新渲染写入（v11 显式 signed，非 UNSIGNED）',
  today TINYINT(1) UNSIGNED NOT NULL DEFAULT 0 COMMENT '只预热当日更新的内容（v10 ac2=day），登记时快照；0 表示不限定（20261001036001 ALTER 合并）',
  unmade TINYINT(1) UNSIGNED NOT NULL DEFAULT 0 COMMENT '只预热 made_at 为空或早于 updated_at 的内容（v10 nomake），登记时快照（20261009083601 ALTER 合并）',
  total_planned INT UNSIGNED NULL DEFAULT NULL COMMENT '本次任务计划处理的目标总数（登记时可算出的才填，跑动过程中不再改变）',
  success_count INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '已成功预热的页面数，随任务执行递增，供轮询进度',
  failed_count INT UNSIGNED NOT NULL DEFAULT 0 COMMENT '处理失败的页面数（单个目标渲染失败不影响其余目标）',
  error_message TEXT NULL DEFAULT NULL COMMENT '任务整体失败原因（如总开关关闭），单个目标的失败原因不落此列',
  wap_skip_reason TEXT NULL DEFAULT NULL COMMENT '请求了 wap 但本次未预热的原因（站点未配置手机模板/绑定了独立 WAP 域名）；未跳过时为 NULL（20260924001501 ALTER 合并）',
  created_at DATETIME NULL DEFAULT NULL COMMENT '登记时间',
  started_at DATETIME NULL DEFAULT NULL COMMENT '开始处理时间',
  progress_at DATETIME NULL DEFAULT NULL COMMENT '最后一次处理目标的时间（成功或失败都刷新），看门狗按它判定无进展（20261009083601 ALTER 合并）',
  finished_at DATETIME NULL DEFAULT NULL COMMENT '结束时间（成功或失败）',
  PRIMARY KEY (id),
  KEY idx_status (status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='静态生成（page_cache 预热）任务状态机'`,
}

// staticWarmTaskDown undoes the static_warm_task table. It is reversible
// (versionledger RollbackLast can remove the head version and this table).
var staticWarmTaskDown = []string{
	`DROP TABLE IF EXISTS static_warm_task`,
}

// Migrations returns the D05 static_warm_task migration in ascending version
// order. It is the single, actually-callable registration entry for this
// package: the integrator concatenates the result into its serial DDL ordering
// and applies it with versionledger.Service.Up. The table is created by
// explicit DDL, never by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      staticWarmTaskUp,
			Down:    staticWarmTaskDown,
		},
	}
}
