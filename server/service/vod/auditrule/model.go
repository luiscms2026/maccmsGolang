// Package auditrule implements the D02 「影片自动审核规则与命中记录」 slice
// for the vod domain: the `vod_audit_rule` dictionary model and its CRUD
// (List/Create/Update/Delete), the enabled-rule assembly that feeds
// publish.ApplyAudit, the `vod_audit_rule_hit` observability model and its
// per-rule / cross-rule read queries, and the asynchronous buffered write of
// hit records (v11 CounterBuffer → VodAuditRuleHitFlusher).
//
// Semantics mirror v11:
//
//   - VodAuditRuleService (app/common/service/VodAuditRuleService.php): the
//     dictionary CRUD with `type ∈ {title_keyword,pic_empty,pic_invalid}` and
//     `action ∈ {0,1,2}`, the strict validation (unknown/null keys, text
//     lengths and FormatCharGuard, strict-integer enums), and enabledRules()
//     returning status=1 rows ordered `sort ASC, id ASC`.
//
//   - VodAuditRuleHitService (app/common/service/VodAuditRuleHitService.php):
//     record() encodes one hit into a CounterBuffer member and increments the
//     `count` field without touching the business table (the save path is
//     never blocked by a hit write); hitsForRule()/listHits() read the
//     already-flushed rows.
//
//   - VodAuditRuleHitFlusher (app/common/buffer/flusher/VodAuditRuleHitFlusher.php):
//     the drained chunk is decoded (member = "<rule_id>|<vod_id>|<action>|
//     <base64(rule_name)>|<base64(vod_name)>|<base64(remark)>", field `count`)
//     and expanded into one `vod_audit_rule_hit` row per count (append-only
//     log, never an upsert).
//
// The package owns its persistence boundary directly through *gorm.DB (the
// production adapter migrates `vod_audit_rule` / `vod_audit_rule_hit` and the
// idx_status_sort / idx_rule_id_created_at / idx_created_at indexes); tests
// exercise it against an isolated SQLite database and the in-memory Buffer.
// The HTTP routes/权限点 (vod_audit_rule.read/create/update/delete, the six
// V13021–V13249 entries) and the cache-domain bump for enabledRules belong to
// the integrator.
package auditrule

import "time"

// Rule is one `vod_audit_rule` row (影片自动审核规则). The column types and
// nullability mirror v11 database/migrations/20260910000004_create_vod_tables.php
// (`vod_audit_rule` block): id is an unsigned identity; name/type/pattern/remark
// are bounded strings; action/status are tiny unsigned enums; sort is a signed
// int; the timestamps are nullable datetimes. Column defaults (name/type/pattern
// action/remark/status/sort) and the non-unique index idx_status_sort live in
// the Go migrations, not in these struct tags — so GORM never substitutes a
// database default for an explicit zero value (status=0 停用, action=0 待审).
type Rule struct {
	ID      uint32 `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	Name    string `gorm:"column:name;size:100;not null" json:"name"`
	Type    string `gorm:"column:type;size:20;not null" json:"type"`
	Pattern string `gorm:"column:pattern;size:500;not null" json:"pattern"`
	Action  uint8  `gorm:"column:action;not null" json:"action"` // 0待审 1通过 2驳回
	Remark  string `gorm:"column:remark;size:255;not null" json:"remark"`
	Status  uint8  `gorm:"column:status;not null" json:"status"` // 0停用 1启用
	Sort    int32  `gorm:"column:sort;not null" json:"sort"`

	CreatedAt *time.Time `gorm:"column:created_at" json:"created_at"`
	UpdatedAt *time.Time `gorm:"column:updated_at" json:"updated_at"`
}

// TableName pins the rule table name.
func (Rule) TableName() string { return "vod_audit_rule" }

// Hit is one `vod_audit_rule_hit` row (审核规则命中记录，异步缓冲写入). It is
// an append-only log row mirroring
// database/migrations/20260921000601_create_vod_audit_rule_hit_table.php:
// rule_id/vod_id are unsigned ints (no foreign key), rule_name/vod_name/remark
// are point-in-time snapshots truncated to their column widths, created_at is
// the flush time (not the real hit time). Column defaults and the
// idx_rule_id_created_at / idx_created_at indexes are owned by the migrations.
type Hit struct {
	ID       uint64 `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	RuleID   uint32 `gorm:"column:rule_id;not null" json:"rule_id"`
	RuleName string `gorm:"column:rule_name;size:100;not null" json:"rule_name"`
	Action   uint8  `gorm:"column:action;not null" json:"action"` // 0待审 1通过 2驳回
	VodID    uint32 `gorm:"column:vod_id;not null" json:"vod_id"`
	VodName  string `gorm:"column:vod_name;size:255;not null" json:"vod_name"`
	Remark   string `gorm:"column:remark;size:255;not null" json:"remark"`

	CreatedAt *time.Time `gorm:"column:created_at" json:"created_at"`
}

// TableName pins the hit table name.
func (Hit) TableName() string { return "vod_audit_rule_hit" }
