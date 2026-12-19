// Package app_secret implements the D01 schema slice for the standalone
// application-level app_secret table: an explicit, versioned DDL migration
// (NOT GORM AutoMigrate) consumed by the shared
// server/service/schema/versionledger service.
//
// app_secret is the 「应用级随机密钥」 table written and read by v11
// app/common/service/security/AppSecretService.php (issue #729): one row per
// secret *purpose name*, where `name` is the PRIMARY KEY and the 32-byte random
// value is stored as 64 hex chars in `value`. On first read per name the
// service does `INSERT IGNORE INTO app_secret (name, value, created_at) VALUES
// (...)` so that, under multi-node concurrent first-generation, only one row
// wins (name is the PK) and every node then reads back the same key — the
// ciphertext produced earlier can never have used a different key. It is
// deliberately NOT placed in `config`: the admin config page can rewrite
// secrets there, which would make already-stored ciphertext undecryptable.
//
// Field boundary: `open_app.app_secret` is a *column* on the open_app table
// (D17); this `app_secret` is the independent application-level table (D01,
// table-owners.tsv:174, v11 database/migrations/
// 20261009184501_add_card_encrypted_password_and_app_secret.php:13,29). The two
// are not the same identity (17-open.md §B).
//
// Why not AutoMigrate: same rationale as service/schema/openapp and
// service/schema/themedisplay — the F00 version ledger owns the full
// business-table lifecycle (apply in ascending version order, record each
// version in schema_migrations, reject duplicate/out-of-order versions, roll
// back the head). GORM AutoMigrate has no version ledger, cannot roll back, and
// would silently drift the table away from the v11 shape (e.g. a generated `id`
// column the v11 migration deliberately omitted via `id => false`).
//
// The DDL mirrors the v11 create block structurally: PRIMARY KEY (name) with
// `id => false`, name VARCHAR(64) NOT NULL, value VARCHAR(255) NOT NULL,
// created_at DATETIME NULL DEFAULT NULL, InnoDB / utf8mb4_0900_ai_ci. No later
// migration ALTERs this table (verified against the v11 database/migrations
// directory: only 20261009184501 references app_secret, and its `card`
// encrypted_password column is a sibling ALTER in the same file, NOT part of
// this slice — see the deferred note below).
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
package app_secret

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// Version is the ledger version of the app_secret table, mirroring the v11
// migration 20261009184501_add_card_encrypted_password_and_app_secret.php for
// cross-reference. It sorts strictly after every version already wired into
// initialize.businessMigrations() (open_app 20260920000101, adminbootstrap
// 20260921000101/02, schedule 20260922000101, buffer_flush_log
// 20260922000102, sign 20260925000101/02/03, update 20260925000104). The
// sibling `card.encrypted_password` column lives in the same v11 migration file
// but is deliberately out of this slice (F01126 `card` deferred it: the Go side
// has no consumer and 09-trade.md §B does not list the column); when it is
// implemented it must take its own strictly-ascending version, never this one.
const Version = 20261009184501

// migrationName mirrors the v11 migration class's app_secret half. The v11
// class AddCardEncryptedPasswordAndAppSecret does two things (card ALTER +
// app_secret CREATE); this slice only supplies the CREATE, hence the narrower
// name.
const migrationName = "create_app_secret_table"

// appSecretUp is the MySQL 8.4 DDL for app_secret, structurally identical to
// the v11 create block:
//
//	PK name varchar(64) not null (id => false, no auto-increment id)
//	value varchar(255) not null (32-byte random as 64 hex chars)
//	created_at datetime null default null
//	ENGINE=InnoDB, charset utf8mb4, collation utf8mb4_0900_ai_ci
//
// It is a single reentrant statement (CREATE TABLE IF NOT EXISTS) so a crash
// mid-apply self-heals on a later Up re-run. Column order follows the v11
// addColumn order (name, value, created_at); there is no updated_at and no
// soft-delete column.
var appSecretUp = []string{
	`CREATE TABLE IF NOT EXISTS app_secret (
  name VARCHAR(64) NOT NULL COMMENT '密钥用途名，如 card',
  value VARCHAR(255) NOT NULL COMMENT '密钥（十六进制）',
  created_at DATETIME NULL DEFAULT NULL COMMENT '生成时间',
  PRIMARY KEY (name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='应用级随机密钥（首次使用时生成，不经后台配置）'`,
}

// appSecretDown undoes the app_secret table. It is reversible (versionledger
// RollbackLast can remove the head version and this table).
var appSecretDown = []string{
	`DROP TABLE IF EXISTS app_secret`,
}

// Migrations returns the D01 app_secret migration in ascending version order.
// It is the single, actually-callable registration entry for this package: the
// integrator concatenates the result into its serial DDL ordering and applies
// it with versionledger.Service.Up. The table is created by explicit DDL, never
// by GORM AutoMigrate, and no business data is written.
func Migrations() []versionledger.Migration {
	return []versionledger.Migration{
		{
			Version: Version,
			Name:    migrationName,
			Up:      appSecretUp,
			Down:    appSecretDown,
		},
	}
}
