package binding

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// bindingSchemaDDL is the minimal synthetic schema for the GormStore regression
// tests, mirroring the v11 `user` contact columns this adapter reads and writes
// (phone/email/updated_at). The migration layer owns creating the real table;
// these tests inline the schema so the adapter is exercised against a real SQL
// database (SQLite) without touching the migration layer.
var bindingSchemaDDL = []string{
	`CREATE TABLE user (
		id INTEGER PRIMARY KEY,
		phone TEXT NOT NULL DEFAULT '',
		email TEXT NOT NULL DEFAULT '',
		updated_at TEXT NULL
	)`,
}

func openBindingTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "binding.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for _, s := range bindingSchemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

// seedContact inserts a user row with the given phone/email; updated_at is left
// NULL so a later write's stamp is observable.
func seedContact(t *testing.T, db *gorm.DB, id uint64, phone, email string) {
	t.Helper()
	if err := db.Exec(`INSERT INTO user (id, phone, email) VALUES (?, ?, ?)`, id, phone, email).Error; err != nil {
		t.Fatalf("seed user %d: %v", id, err)
	}
}

// contactRow is the read-back shape for the two contact columns plus the
// updated_at stamp (NULL until a write touches the row).
type contactRow struct {
	Phone     string         `gorm:"column:phone"`
	Email     string         `gorm:"column:email"`
	UpdatedAt sql.NullString `gorm:"column:updated_at"`
}

func readContact(t *testing.T, db *gorm.DB, id uint64) contactRow {
	t.Helper()
	var r contactRow
	if err := db.Raw(`SELECT phone, email, updated_at FROM user WHERE id = ?`, id).Scan(&r).Error; err != nil {
		t.Fatalf("read user %d: %v", id, err)
	}
	return r
}

// TestD08 is the domain acceptance entry for the binding GORM adapter (the
// SQLite inline-DDL regression). It drives the real GormStore through
// binding.Service so an empty or skipped run cannot masquerade as a pass. It
// aggregates the G07 (A05 in-site silent contact transfer) positive and
// negative examples: the same-transaction holder-clear + actor-set, and the
// write-interruption rollback that leaves both parties unchanged.
func TestD08(t *testing.T) {
	t.Run("G07/transfer_clears_holder_and_sets_actor", testGormTransferMovesFromHolder)
	t.Run("G07/write_interruption_rolls_back_both", testGormWriteInterruptionRollsBack)
	t.Run("G07/validation_failure_leaves_both_unchanged", testGormValidationFailureNoWrite)
}

// testGormTransferMovesFromHolder verifies G07's positive branch over real SQL
// rows: A binds a synthetic phone already held by B, and one transaction clears
// B and sets A — plus the updated_at stamp is written.
func testGormTransferMovesFromHolder(t *testing.T) {
	db := openBindingTestDB(t)
	seedContact(t, db, 1, "", "")            // A: unbound
	seedContact(t, db, 2, "13800138000", "") // B: holds the phone

	svc := New(NewGormStore(db), nil, nil, nil, nil, nil)
	if err := svc.TransferContact(context.Background(), 1, ChannelPhone, "13800138000"); err != nil {
		t.Fatalf("TransferContact = %v, want nil", err)
	}

	a, b := readContact(t, db, 1), readContact(t, db, 2)
	if a.Phone != "13800138000" {
		t.Errorf("user 1 phone = %q, want %q", a.Phone, "13800138000")
	}
	if b.Phone != "" {
		t.Errorf("user 2 phone = %q, want cleared", b.Phone)
	}
	if !a.UpdatedAt.Valid || a.UpdatedAt.String == "" {
		t.Errorf("user 1 updated_at not stamped: %+v", a.UpdatedAt)
	}
	if !b.UpdatedAt.Valid || b.UpdatedAt.String == "" {
		t.Errorf("user 2 updated_at not stamped: %+v", b.UpdatedAt)
	}
}

// testGormWriteInterruptionRollsBack verifies G07's write-interruption branch:
// the second write (SetContact on the actor) is made to fail at the SQL layer,
// and the whole transaction must roll back so the holder keeps the value and
// the actor is unchanged.
func testGormWriteInterruptionRollsBack(t *testing.T) {
	db := openBindingTestDB(t)
	seedContact(t, db, 1, "", "")            // A: unbound
	seedContact(t, db, 2, "13800138000", "") // B: holds the phone

	// Fault injection: abort any update that would assign a non-empty phone to
	// the actor (id 1), so TransferContact's SetContact step fails after the
	// ClearContact step has already run inside the same transaction.
	if err := db.Exec(`
		CREATE TRIGGER fail_set_contact
		BEFORE UPDATE OF phone ON user
		FOR EACH ROW WHEN NEW.id = 1 AND NEW.phone <> ''
		BEGIN
			SELECT RAISE(ABORT, 'injected set failure');
		END`).Error; err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	svc := New(NewGormStore(db), nil, nil, nil, nil, nil)
	err := svc.TransferContact(context.Background(), 1, ChannelPhone, "13800138000")
	if err == nil {
		t.Fatalf("TransferContact with injected set failure = nil, want error")
	}

	a, b := readContact(t, db, 1), readContact(t, db, 2)
	if b.Phone != "13800138000" {
		t.Errorf("user 2 phone = %q, want %q (rollback)", b.Phone, "13800138000")
	}
	if a.Phone != "" {
		t.Errorf("user 1 phone = %q, want unchanged (rollback)", a.Phone)
	}
	// The clear step must also have been rolled back, so B's updated_at stays
	// NULL (the interrupted transaction wrote nothing).
	if b.UpdatedAt.Valid {
		t.Errorf("user 2 updated_at = %q, want NULL (rollback)", b.UpdatedAt.String)
	}
}

// testGormValidationFailureNoWrite verifies G07's validation-failure branch:
// an invalid channel is rejected before any SQL is issued, leaving both parties
// unchanged.
func testGormValidationFailureNoWrite(t *testing.T) {
	db := openBindingTestDB(t)
	seedContact(t, db, 1, "", "")
	seedContact(t, db, 2, "13800138000", "")

	svc := New(NewGormStore(db), nil, nil, nil, nil, nil)
	err := svc.TransferContact(context.Background(), 1, "wechat", "x")
	if err != ErrValidationFailed {
		t.Fatalf("TransferContact(invalid column) = %v, want ErrValidationFailed", err)
	}

	a, b := readContact(t, db, 1), readContact(t, db, 2)
	if a.Phone != "" || b.Phone != "13800138000" {
		t.Errorf("rows changed on validation failure: A=%q B=%q", a.Phone, b.Phone)
	}
	if a.UpdatedAt.Valid || b.UpdatedAt.Valid {
		t.Errorf("updated_at stamped on validation failure: A=%+v B=%+v", a.UpdatedAt, b.UpdatedAt)
	}
}

// TestGormUnbindClearsOwnContact verifies the GormStore's ClearOwnContact
// (unbind's single write) through the Service, including the idempotent
// already-empty no-op.
func TestGormUnbindClearsOwnContact(t *testing.T) {
	db := openBindingTestDB(t)
	seedContact(t, db, 1, "13800138000", "a@b.co")
	seedContact(t, db, 2, "", "")

	svc := New(NewGormStore(db), pwIs(correctPassword), nil, nil, nil, nil)
	if err := svc.Unbind(context.Background(), User{ID: 1, Password: "hash"}, ChannelPhone, correctPassword); err != nil {
		t.Fatalf("Unbind = %v, want nil", err)
	}
	if r := readContact(t, db, 1); r.Phone != "" || r.Email != "a@b.co" {
		t.Errorf("user 1 after phone unbind = %+v, want phone cleared / email kept", r)
	}

	// Idempotent: an already-empty column still succeeds.
	if err := svc.Unbind(context.Background(), User{ID: 2, Password: "hash"}, ChannelEmail, correctPassword); err != nil {
		t.Fatalf("Unbind(already empty) = %v, want nil", err)
	}
}

// TestGormEmailTransfer verifies the email channel round-trips through the same
// adapter (clear holder + set actor), covering the second contact column.
func TestGormEmailTransfer(t *testing.T) {
	db := openBindingTestDB(t)
	seedContact(t, db, 1, "", "")
	seedContact(t, db, 2, "", "holder@example.com")

	svc := New(NewGormStore(db), nil, nil, nil, nil, nil)
	if err := svc.TransferContact(context.Background(), 1, ChannelEmail, "holder@example.com"); err != nil {
		t.Fatalf("TransferContact(email) = %v, want nil", err)
	}

	a, b := readContact(t, db, 1), readContact(t, db, 2)
	if a.Email != "holder@example.com" {
		t.Errorf("user 1 email = %q, want %q", a.Email, "holder@example.com")
	}
	if b.Email != "" {
		t.Errorf("user 2 email = %q, want cleared", b.Email)
	}
}

// TestGormErrorPropagation is the SQL-level fault injection for the adapter: a
// table is dropped out from under the store and the service must surface the
// real storage error, never silently succeed a write.
func TestGormErrorPropagation(t *testing.T) {
	t.Run("transfer_error_propagates", func(t *testing.T) {
		db := openBindingTestDB(t)
		seedContact(t, db, 1, "", "")
		seedContact(t, db, 2, "13800138000", "")
		if err := db.Exec(`DROP TABLE user`).Error; err != nil {
			t.Fatalf("drop user: %v", err)
		}
		svc := New(NewGormStore(db), nil, nil, nil, nil, nil)
		if err := svc.TransferContact(context.Background(), 1, ChannelPhone, "13800138000"); err == nil {
			t.Fatal("TransferContact after drop = nil, want non-nil")
		}
	})

	t.Run("unbind_error_propagates", func(t *testing.T) {
		db := openBindingTestDB(t)
		seedContact(t, db, 1, "13800138000", "")
		if err := db.Exec(`DROP TABLE user`).Error; err != nil {
			t.Fatalf("drop user: %v", err)
		}
		svc := New(NewGormStore(db), pwIs(correctPassword), nil, nil, nil, nil)
		if err := svc.Unbind(context.Background(), User{ID: 1, Password: "hash"}, ChannelPhone, correctPassword); err == nil {
			t.Fatal("Unbind after drop = nil, want non-nil")
		}
	})
}
