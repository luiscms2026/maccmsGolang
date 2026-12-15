// Package bootstrap implements the F00 "controlled first-super-admin
// initialization boundary" (docs/issues.md F00, docs/reference/domains/01-admin.md
// H.3, plans/20261215-go-rewrite.md M0 核验单「受控首管初始化」).
//
// The gap it closes: GVA's stock initializer auto-seeds a `sys_users` row with
// authority_id == 888 (server/source/system/user.go) with no boundary, so a
// super-admin can appear silently. This package makes `Service.Initialize` the
// single controlled path that mints the first enabled super-admin
// (authority_id == 888, enable == 1) and writes the `admin_audit` row; every
// other path is refused by `GuardSuperAdminRole`.
//
// Guarantees (each asserted in bootstrap_test.go with synthetic data):
//
//   - first start on an empty database creates exactly one enabled super-admin;
//   - repeated initialization is idempotent (no second account, no second audit row);
//   - concurrent initialization creates at most one super-admin, enforced by a
//     single `SELECT ... ORDER BY id FOR UPDATE` over the enabled super-admin
//     rows plus the `sys_users.username` unique constraint as the backstop
//     (v11 `admin.name` UK);
//   - no path other than `Initialize` may create a super-admin:
//     `GuardSuperAdminRole` rejects authority_id == 888 for every general
//     admin-creation entry point.
//
// Wiring notes for the integrator (outside this package's write scope):
//
//   - remove the `server/source/system` blank import from
//     `server/initialize/register_init.go` (or gate it so the stock seed never
//     runs) and call `Initialize` exactly once, under the startup lock, before
//     the API begins serving;
//   - add a UNIQUE constraint on `sys_users.username` (mirroring v11
//     `admin.name` UK, `utf8mb4_0900_ai_ci`) so the duplicate-key backstop is
//     real in MySQL; and ensure the GORM dialector is opened with
//     `TranslateError: true` so a duplicate username surfaces as
//     `gorm.ErrDuplicatedKey`;
//   - callers may wrap `Initialize` in v11's `DeadlockRetry` pattern, exactly
//     like `superadmin.Service` documents for its guard.
//
// This package only writes to `sys_users` and `admin_audit`; it never reads
// real credentials, config, .env or business data, and is exercised only with
// synthetic SQLite fixtures.
package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/superadmin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Shared super-admin markers are taken from the superadmin package (the D01
// "last enabled super-admin" slice) so there is exactly one definition of
// "what a super-admin is" in the CMS admin tree.
const (
	// SuperAdminAuthorityID is the GVA role id that marks a super-admin.
	SuperAdminAuthorityID = superadmin.SuperAdminAuthorityID
	// EnableNormal is the GVA sys_users.enable value for a working account.
	EnableNormal = superadmin.EnableNormal

	// AuditActionBootstrap is the admin_audit.action written when the first
	// super-admin is created; it mirrors v11 AdminBootstrapService
	// (action "admin:create", admin_id 0, admin_username "system").
	AuditActionBootstrap = "admin:create"
	// AuditSystemAdminID is the admin_audit.admin_id snapshot for the
	// bootstrap/system actor (no logged-in admin exists yet).
	AuditSystemAdminID = 0
	// AuditSystemAdminUsername is the admin_audit.admin_username snapshot for
	// the bootstrap/system actor.
	AuditSystemAdminUsername = "system"
	// AuditTargetResourceAdmin is the admin_audit.target_resource for a
	// bootstrap-created admin account.
	AuditTargetResourceAdmin = "admin"
)

// Sentinel errors. ErrUsernameTaken carries the "account already exists"
// semantics of v11 AdminBootstrapService ("账号已存在，不覆盖").
var (
	// ErrEmptyUsername is returned when the login name is blank.
	ErrEmptyUsername = errors.New("bootstrap: username is empty")
	// ErrEmptyPassword is returned when no password hash is supplied.
	ErrEmptyPassword = errors.New("bootstrap: password is empty")
	// ErrUsernameTaken is returned when the requested login name is already
	// occupied by a non-super-admin row and no super-admin exists yet.
	ErrUsernameTaken = errors.New("bootstrap: username already taken")
	// ErrSuperAdminForbidden is returned by GuardSuperAdminRole when a
	// non-bootstrap path attempts to mint authority_id == 888.
	ErrSuperAdminForbidden = errors.New("bootstrap: super-admin creation forbidden outside the controlled bootstrap path")
)

// Input carries the identity of the first super-admin. PasswordHash is the
// bcrypt hash (utils.BcryptHash), never the plaintext: this package stores it
// as-is and does not log it.
type Input struct {
	Username     string
	PasswordHash string
	NickName     string
	HeaderImg    string
	Phone        string
	Email        string
}

// Result reports what Initialize observed or did.
type Result struct {
	// Created is true only when a new row was inserted.
	Created bool
	// AdminID is the new (or, when idempotent, pre-existing) super-admin id.
	AdminID uint
	// Username is the new (or pre-existing) super-admin login name.
	Username string
}

// Service is the controlled first-super-admin bootstrap boundary. Construct
// with New; it owns exactly one write path into sys_users with
// authority_id == 888.
type Service struct {
	db *gorm.DB
}

// New builds a Service on the given GVA database handle.
func New(db *gorm.DB) *Service {
	return &Service{db: db}
}

// GuardSuperAdminRole rejects any attempt to mint a super-admin
// (authority_id == 888) outside the controlled bootstrap path. Every general
// admin-creation entry point (for example D01's ManageService.Create) must call
// it before inserting a sys_users row, so the only way a super-admin can ever
// appear is Service.Initialize.
func GuardSuperAdminRole(authorityID uint) error {
	if authorityID == SuperAdminAuthorityID {
		return ErrSuperAdminForbidden
	}
	return nil
}

// superAdminRow is the minimal shape Initialize needs from sys_users.
type superAdminRow struct {
	ID       uint
	Username string
}

// Initialize is the single controlled path that creates the first enabled
// super-admin. It is idempotent and concurrency-safe:
//
//  1. inside one transaction it locks every enabled super-admin row with a
//     `SELECT ... ORDER BY id FOR UPDATE` (fixed lock order prevents
//     deadlock), then re-checks;
//  2. if a super-admin already exists it returns that row with Created == false
//     and writes nothing — repeated or racing initializations never mint a
//     second account;
//  3. otherwise it inserts exactly one super-admin row and one admin_audit row
//     (audit "admin:create", system actor), atomically — a failure rolls back
//     both;
//  4. if two racing initializations pass the empty check, the sys_users
//     username unique constraint is the backstop: the losing insert surfaces as
//     gorm.ErrDuplicatedKey and is mapped back to the surviving super-admin
//     (idempotent) or to ErrUsernameTaken when the name is held by a
//     non-super-admin.
func (s *Service) Initialize(ctx context.Context, in Input) (*Result, error) {
	username := strings.TrimSpace(in.Username)
	if username == "" {
		return nil, ErrEmptyUsername
	}
	if in.PasswordHash == "" {
		return nil, ErrEmptyPassword
	}

	var res *Result
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		existing, err := lockEnabledSuperAdmins(tx)
		if err != nil {
			return err
		}
		if len(existing) > 0 {
			res = &Result{Created: false, AdminID: existing[0].ID, Username: existing[0].Username}
			return nil
		}

		// Also lock/check the requested username explicitly. GVA's stock
		// sys_users schema only indexes username (not UNIQUE), so relying on
		// the unique-key backstop alone would let a duplicate-username
		// super-admin be inserted on the real schema.
		taken, err := usernameTaken(tx, username)
		if err != nil {
			return err
		}
		if taken {
			return ErrUsernameTaken
		}

		id, err := insertSuperAdmin(tx, in, username)
		if err != nil {
			return err
		}
		if err := insertBootstrapAudit(tx, id, username); err != nil {
			return err
		}
		res = &Result{Created: true, AdminID: id, Username: username}
		return nil
	})
	if err != nil {
		// Unique-constraint backstop: another initialization (or an unrelated
		// row) already holds this username. Re-read under normal isolation.
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			return s.existingOrUsernameTaken(ctx, username)
		}
		return nil, err
	}
	return res, nil
}

// lockEnabledSuperAdmins locks every enabled super-admin row in id order. The
// FOR UPDATE is emitted on MySQL; the SQLite dialector strips it (SQLite has no
// row-level locking) while the test opens transactions in immediate mode so
// writers serialize.
func lockEnabledSuperAdmins(tx *gorm.DB) ([]superAdminRow, error) {
	var rows []superAdminRow
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Table("sys_users").
		Select("id", "username").
		Where("authority_id = ? AND enable = ? AND deleted_at IS NULL", SuperAdminAuthorityID, EnableNormal).
		Order("id").
		Find(&rows).Error
	return rows, err
}

// usernameTaken locks and reports whether any sys_users row (including a
// soft-deleted one, matching a database UNIQUE constraint's scope) already
// uses username. The FOR UPDATE keeps the check and the following INSERT in
// one serialized critical section.
func usernameTaken(tx *gorm.DB, username string) (bool, error) {
	var row struct{ ID uint }
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Table("sys_users").
		Select("id").
		Where("username = ?", username).
		Take(&row).Error
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, gorm.ErrRecordNotFound):
		return false, nil
	default:
		return false, err
	}
}

// insertSuperAdmin writes one super-admin row with explicit columns so the
// package never depends on the full GVA field set (uuid/origin_setting are left
// to their schema defaults).
func insertSuperAdmin(tx *gorm.DB, in Input, username string) (uint, error) {
	now := time.Now()
	if err := tx.Exec(
		`INSERT INTO sys_users (created_at, updated_at, deleted_at, username, password, nick_name, header_img, authority_id, phone, email, enable)
		 VALUES (?, ?, NULL, ?, ?, ?, ?, ?, ?, ?, ?)`,
		now, now, username, in.PasswordHash, in.NickName, in.HeaderImg,
		SuperAdminAuthorityID, in.Phone, in.Email, EnableNormal,
	).Error; err != nil {
		return 0, err
	}
	// Read the auto-increment id back through the unique username (portable
	// across MySQL/SQLite, unlike driver-specific LastInsertId helpers).
	var id uint
	if err := tx.Raw(`SELECT id FROM sys_users WHERE username = ? AND deleted_at IS NULL`, username).Scan(&id).Error; err != nil {
		return 0, err
	}
	return id, nil
}

// insertBootstrapAudit mirrors v11 AdminBootstrapService::recordAudit: a
// system-actor "admin:create" row with only the account name in the request
// summary (never the password or its hash).
func insertBootstrapAudit(tx *gorm.DB, adminID uint, username string) error {
	summary, err := json.Marshal(map[string]string{"name": username})
	if err != nil {
		return err
	}
	return tx.Exec(
		`INSERT INTO admin_audit (admin_id, admin_username, action, target_mid, target_rid, target_resource, target_id, request_summary, success, error_code, ip_truncated, ua_category, created_at)
		 VALUES (?, ?, ?, NULL, NULL, ?, ?, ?, 1, NULL, '', 'unknown', ?)`,
		AuditSystemAdminID, AuditSystemAdminUsername, AuditActionBootstrap,
		AuditTargetResourceAdmin, adminID, string(summary), time.Now(),
	).Error
}

// existingOrUsernameTaken re-reads the enabled super-admins after a duplicate
// username surfaced. If a super-admin now exists (a racing init won), return it
// idempotently; otherwise the name belongs to a non-super-admin row and cannot
// be reused for the first super-admin.
func (s *Service) existingOrUsernameTaken(ctx context.Context, username string) (*Result, error) {
	var rows []superAdminRow
	if err := s.db.WithContext(ctx).
		Table("sys_users").
		Select("id", "username").
		Where("authority_id = ? AND enable = ? AND deleted_at IS NULL", SuperAdminAuthorityID, EnableNormal).
		Order("id").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) > 0 {
		return &Result{Created: false, AdminID: rows[0].ID, Username: rows[0].Username}, nil
	}
	return nil, fmt.Errorf("%w: %q", ErrUsernameTaken, username)
}
