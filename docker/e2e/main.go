// Command e2e is the T05 internal trial harness.
//
// It runs against an isolated MySQL 8.4 + Valkey 9.2.2 compose stack and
// verifies:
//
//  1. empty-database replay  — versioned DDL applied to an empty DB, then
//     re-applied, must not change the schema (reentrant, ordered).
//  2. minimal persistent task same-key idempotency — redelivering the same
//     task key must return the original result and apply the effect exactly
//     once; a different amount for the same key is rejected.
//  3. rollback — a failing unit of work must leave no partial effect and the
//     task must remain available for retry.
//  4. credit (入账) same-key idempotency — redelivering a credit never credits
//     twice, and a different amount for the same key is rejected.
//  5. real MySQL restart -> pending recovery — a pending task persisted before
//     a genuine server restart survives, is recovered exactly once, and a
//     later redelivery does not apply a second time.
//
// It also does a smoke check of Valkey (PING/SET/GET/DEL) over the internal
// network. All identifiers are synthesised per run; no real credentials or
// data are used. Configuration is injected via environment variables only.
package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-sql-driver/mysql"
)

func main() {
	os.Exit(run())
}

func run() int {
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	host := envOr("DB_HOST", "mysql")
	port := envOr("DB_PORT", "3306")
	user := envOr("DB_USER", "t05app")
	pass := envOr("DB_PASSWORD", "")
	name := envOr("DB_NAME", "maccmsgo_test")
	rootUser := envOr("DB_ROOT_USER", "root")
	rootPass := envOr("DB_ROOT_PASSWORD", "")

	dsnBase := "tcp(%s:%s)/%s?parseTime=true&charset=utf8mb4&loc=UTC&timeout=5s&readTimeout=10s&writeTimeout=10s"
	dsn := fmt.Sprintf("%s:%s@"+dsnBase, user, pass, host, port, name)
	rootDSN := fmt.Sprintf("%s:%s@"+dsnBase, rootUser, rootPass, host, port, name)

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		fmt.Fprintf(os.Stderr, "open: %v\n", err)
		return 2
	}
	defer db.Close()

	if err := waitDB(ctx, db); err != nil {
		fmt.Fprintf(os.Stderr, "wait mysql: %v\n", err)
		return 2
	}

	c := &checker{}
	runID := newRunID()
	fmt.Printf("run id: %s\n", runID)

	scenarioEmptyReplay(ctx, db, c)
	scenarioTaskIdempotency(ctx, db, c, runID)
	scenarioRollback(ctx, db, c, runID)
	scenarioSameKeyConcurrency(ctx, db, c, runID)
	scenarioFailureRecovery(ctx, db, c, runID)
	scenarioCreditIdempotency(ctx, db, c, runID)
	scenarioMySQLRestartRecovery(ctx, c, dsn, rootDSN, runID)
	scenarioValkey(ctx, c, envOr("VALKEY_HOST", "valkey"), envOr("VALKEY_PORT", "6379"))

	fmt.Printf("\nresult: %d passed, %d failed\n", c.passed, c.failures)
	if c.failures > 0 {
		return 1
	}
	return 0
}

// ---------------------------------------------------------------------------
// tiny test harness

type checker struct {
	passed   int
	failures int
}

func (c *checker) check(name string, cond bool, detail string) {
	if cond {
		c.passed++
		fmt.Printf("  PASS  %s\n", name)
	} else {
		c.failures++
		fmt.Printf("  FAIL  %s  (%s)\n", name, detail)
	}
}

// ---------------------------------------------------------------------------
// helpers

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func newRunID() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("r%d", time.Now().UnixNano())
	}
	return "r" + hex.EncodeToString(b)
}

func waitDB(ctx context.Context, db *sql.DB) error {
	for {
		if err := db.PingContext(ctx); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// waitForMySQL opens a fresh probe connection and waits until MySQL accepts
// it. Used after the real restart to avoid relying on a pre-restart pool of
// now-stale connections.
func waitForMySQL(ctx context.Context, dsn string) error {
	probe, err := sql.Open("mysql", dsn)
	if err != nil {
		return err
	}
	defer probe.Close()
	return waitDB(ctx, probe)
}

// serverStartEpoch derives the wall-clock second at which the MySQL server
// process started, from its Uptime status counter. A genuine restart yields a
// strictly later start epoch than before SHUTDOWN, so the restart scenario can
// prove a new server process came up instead of trusting SHUTDOWN to have run.
func serverStartEpoch(ctx context.Context, db *sql.DB) (int64, error) {
	var name, uptimeStr string
	if err := db.QueryRowContext(ctx,
		`SHOW GLOBAL STATUS LIKE 'Uptime'`).Scan(&name, &uptimeStr); err != nil {
		return 0, err
	}
	uptime, err := strconv.ParseInt(uptimeStr, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parse Uptime %q: %w", uptimeStr, err)
	}
	return time.Now().Unix() - uptime, nil
}

// waitForMySQLDown polls fresh connections until a ping fails, proving the
// server actually stopped accepting connections after SHUTDOWN. If the server
// never goes away (for example SHUTDOWN was skipped or denied), it returns an
// error once timeout elapses so the test cannot pass without a real restart.
func waitForMySQLDown(ctx context.Context, dsn string, timeout time.Duration) error {
	downCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		probeCtx, probeCancel := context.WithTimeout(downCtx, 2*time.Second)
		probe, err := sql.Open("mysql", dsn)
		if err == nil {
			err = probe.PingContext(probeCtx)
			_ = probe.Close()
		}
		probeCancel()
		if err != nil {
			return nil
		}
		select {
		case <-downCtx.Done():
			return fmt.Errorf("mysql never stopped accepting connections within %s", timeout)
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func isDuplicateKey(err error) bool {
	var me *mysql.MySQLError
	return errors.As(err, &me) && me.Number == 1062
}

// ---------------------------------------------------------------------------
// versioned migrations

type migration struct {
	Version int
	Name    string
	SQL     []string
}

// migrations are ordered and reentrant: every statement uses IF NOT EXISTS,
// and applyMigrations only runs versions not yet recorded in schema_migrations.
var migrations = []migration{
	{
		Version: 1,
		Name:    "core_tables",
		SQL: []string{
			`CREATE TABLE IF NOT EXISTS schema_migrations (
				version    INT          NOT NULL,
				name       VARCHAR(128) NOT NULL,
				applied_at TIMESTAMP(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
				PRIMARY KEY (version)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,

			`CREATE TABLE IF NOT EXISTS tasks (
				id         BIGINT       NOT NULL AUTO_INCREMENT,
				subject    VARCHAR(64)  NOT NULL,
				action     VARCHAR(64)  NOT NULL,
				object     VARCHAR(64)  NOT NULL,
				amount     BIGINT       NOT NULL,
				status     VARCHAR(16)  NOT NULL DEFAULT 'pending',
				attempts   INT          NOT NULL DEFAULT 0,
				created_at TIMESTAMP(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
				updated_at TIMESTAMP(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
				PRIMARY KEY (id),
				UNIQUE KEY uk_task_key (subject, action, object)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,

			`CREATE TABLE IF NOT EXISTS effects (
				id         BIGINT       NOT NULL AUTO_INCREMENT,
				task_id    BIGINT       NOT NULL,
				idem_key   VARCHAR(128) NOT NULL,
				amount     BIGINT       NOT NULL,
				created_at TIMESTAMP(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
				PRIMARY KEY (id),
				UNIQUE KEY uk_effect_idem (idem_key),
				KEY idx_effect_task (task_id)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,

			`CREATE TABLE IF NOT EXISTS accounts (
				id      BIGINT      NOT NULL AUTO_INCREMENT,
				name    VARCHAR(64) NOT NULL,
				balance BIGINT      NOT NULL DEFAULT 0,
				PRIMARY KEY (id),
				UNIQUE KEY uk_account_name (name)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
	},
	{
		Version: 2,
		Name:    "audit_log",
		SQL: []string{
			`CREATE TABLE IF NOT EXISTS audit_log (
				id         BIGINT       NOT NULL AUTO_INCREMENT,
				task_id    BIGINT       NOT NULL,
				event      VARCHAR(32)  NOT NULL,
				detail     VARCHAR(255) NOT NULL,
				created_at TIMESTAMP(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
				PRIMARY KEY (id)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
	},
}

var expectedTables = []string{"accounts", "audit_log", "effects", "schema_migrations", "tasks"}

func applyMigrations(ctx context.Context, db *sql.DB) (int, error) {
	// ensure the tracking table exists even on a truly empty DB
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version    INT          NOT NULL,
		name       VARCHAR(128) NOT NULL,
		applied_at TIMESTAMP(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
		PRIMARY KEY (version)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`); err != nil {
		return 0, err
	}

	applied := map[int]bool{}
	rows, err := db.QueryContext(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			rows.Close()
			return 0, err
		}
		applied[v] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	count := 0
	for _, m := range migrations {
		if applied[m.Version] {
			continue
		}
		for _, stmt := range m.SQL {
			if _, err := db.ExecContext(ctx, stmt); err != nil {
				return count, fmt.Errorf("migration %d (%s): %w", m.Version, m.Name, err)
			}
		}
		if _, err := db.ExecContext(ctx,
			`INSERT INTO schema_migrations(version, name) VALUES(?, ?)`, m.Version, m.Name); err != nil {
			return count, fmt.Errorf("record migration %d: %w", m.Version, err)
		}
		count++
	}
	return count, nil
}

func listTables(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx,
		`SELECT table_name FROM information_schema.tables
		 WHERE table_schema = DATABASE() AND table_type = 'BASE TABLE' ORDER BY table_name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// schemaFingerprint is a stable textual snapshot of tables, columns and indexes
// for the current database, used to prove that re-running migrations is a
// no-op (no drift).
func schemaFingerprint(ctx context.Context, db *sql.DB) (string, error) {
	tables, err := listTables(ctx, db)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, t := range tables {
		fmt.Fprintf(&b, "TABLE %s\n", t)
		cols, err := db.QueryContext(ctx,
			`SELECT column_name, column_type, is_nullable, COALESCE(column_default,''), extra
			 FROM information_schema.columns
			 WHERE table_schema = DATABASE() AND table_name = ?
			 ORDER BY ordinal_position`, t)
		if err != nil {
			return "", err
		}
		for cols.Next() {
			var c, ty, nl, def, extra string
			if err := cols.Scan(&c, &ty, &nl, &def, &extra); err != nil {
				cols.Close()
				return "", err
			}
			fmt.Fprintf(&b, "  COL %s|%s|%s|%s|%s\n", c, ty, nl, def, extra)
		}
		cols.Close()
		if err := cols.Err(); err != nil {
			return "", err
		}

		idx, err := db.QueryContext(ctx,
			`SELECT index_name, GROUP_CONCAT(column_name ORDER BY seq_in_index), non_unique
			 FROM information_schema.statistics
			 WHERE table_schema = DATABASE() AND table_name = ?
			 GROUP BY index_name, non_unique ORDER BY index_name`, t)
		if err != nil {
			return "", err
		}
		for idx.Next() {
			var name, colsStr string
			var nonUnique int
			if err := idx.Scan(&name, &colsStr, &nonUnique); err != nil {
				idx.Close()
				return "", err
			}
			fmt.Fprintf(&b, "  IDX %s(%s) unique=%d\n", name, colsStr, 1-nonUnique)
		}
		idx.Close()
		if err := idx.Err(); err != nil {
			return "", err
		}
	}
	return b.String(), nil
}

// ---------------------------------------------------------------------------
// minimal persistent task: same-key idempotent ledger with rollback.
// Debit (扣减) and credit (入账) share one machinery; only the balance
// mutation differs.

// ledgerOp discriminates the two ledger directions exercised by the harness.
type ledgerOp string

const (
	opDebit  ledgerOp = "debit"  // 扣减: balance -= amount, guarded against going negative
	opCredit ledgerOp = "credit" // 入账: balance += amount
)

type ledgerResult struct {
	Status     string // applied | duplicate | rejected
	Reason     string
	Balance    int64
	Effects    int
	TaskStatus string
}

func idemKey(subject, action, object string, amount int64) string {
	return subject + "/" + action + "/" + object + ":" + strconv.FormatInt(amount, 10)
}

// applyOnce performs a single attempt of one task unit for the given ledger
// direction. It runs in one transaction: lock task, apply effect + audit +
// balance in the same unit, then mark done. A duplicate key or a business
// rejection rolls the whole unit back and reads the committed result.
func applyOnce(ctx context.Context, db *sql.DB, op ledgerOp, subject, action, object string, amount int64) (ledgerResult, error) {
	key := idemKey(subject, action, object, amount)

	// Phase 1: reserve/persist the task row and commit it separately, so a
	// rejected unit of work in phase 2 leaves the task pending for retry.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return ledgerResult{}, err
	}
	defer tx.Rollback()

	var taskID int64
	var dbAmount int64
	var status string
	err = tx.QueryRowContext(ctx,
		`SELECT id, amount, status FROM tasks WHERE subject=? AND action=? AND object=? FOR UPDATE`,
		subject, action, object).Scan(&taskID, &dbAmount, &status)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		res, e := tx.ExecContext(ctx,
			`INSERT INTO tasks(subject, action, object, amount, status) VALUES(?, ?, ?, ?, 'pending')`,
			subject, action, object, amount)
		if e != nil {
			return ledgerResult{}, e
		}
		taskID, _ = res.LastInsertId()
		status = "pending"
	case err != nil:
		return ledgerResult{}, err
	default:
		if status == "done" {
			tx.Rollback()
			if dbAmount != amount {
				bal, _ := balance(ctx, db, object)
				return ledgerResult{Status: "rejected", Reason: "different_params", Balance: bal, TaskStatus: status}, nil
			}
			return readCommitted(ctx, db, subject, action, object, key)
		}
		// Still pending: a retry may carry corrected parameters.
		if dbAmount != amount {
			if _, e := tx.ExecContext(ctx,
				`UPDATE tasks SET amount=? WHERE id=?`, amount, taskID); e != nil {
				return ledgerResult{}, e
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return ledgerResult{}, err
	}

	// Phase 2: apply effects, audit and balance atomically, then mark done.
	tx2, err := db.BeginTx(ctx, nil)
	if err != nil {
		return ledgerResult{}, err
	}
	defer tx2.Rollback()

	err = tx2.QueryRowContext(ctx,
		`SELECT id, amount, status FROM tasks WHERE subject=? AND action=? AND object=? FOR UPDATE`,
		subject, action, object).Scan(&taskID, &dbAmount, &status)
	if err != nil {
		return ledgerResult{}, err
	}
	if status == "done" {
		tx2.Rollback()
		if dbAmount != amount {
			bal, _ := balance(ctx, db, object)
			return ledgerResult{Status: "rejected", Reason: "different_params", Balance: bal, TaskStatus: status}, nil
		}
		return readCommitted(ctx, db, subject, action, object, key)
	}
	if dbAmount != amount {
		tx2.Rollback()
		bal, _ := balance(ctx, db, object)
		return ledgerResult{Status: "rejected", Reason: "different_params", Balance: bal, TaskStatus: status}, nil
	}

	// synthetic transient-failure injection point (scenario 6 only): a
	// positive armed count fails the apply phase once, exercising bounded
	// retry. The whole tx2 rolls back; the phase-1 task row stays pending.
	if err := injectFault(subject); err != nil {
		return ledgerResult{}, err
	}

	// effect write #1 — unique idem_key is the last line of defence
	if _, err := tx2.ExecContext(ctx,
		`INSERT INTO effects(task_id, idem_key, amount) VALUES(?, ?, ?)`, taskID, key, amount); err != nil {
		if isDuplicateKey(err) {
			tx2.Rollback()
			return readCommitted(ctx, db, subject, action, object, key)
		}
		return ledgerResult{}, err
	}

	// effect write #2 — audit trail in the same unit
	if _, err := tx2.ExecContext(ctx,
		`INSERT INTO audit_log(task_id, event, detail) VALUES(?, ?, ?)`,
		taskID, string(op), fmt.Sprintf("%s-%d", object, amount)); err != nil {
		return ledgerResult{}, err
	}

	// effect write #3 — direction-specific balance mutation
	if op == opDebit {
		// guarded balance decrement (never below zero)
		res, err := tx2.ExecContext(ctx,
			`UPDATE accounts SET balance = balance - ? WHERE name = ? AND balance >= ?`,
			amount, object, amount)
		if err != nil {
			return ledgerResult{}, err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			tx2.Rollback() // roll back effects #1 and #2; task row stays pending
			bal, _ := balance(ctx, db, object)
			return ledgerResult{Status: "rejected", Reason: "insufficient_balance", Balance: bal, TaskStatus: "pending"}, nil
		}
	} else {
		// credit (入账): add to balance, no negative-balance guard
		if _, err := tx2.ExecContext(ctx,
			`UPDATE accounts SET balance = balance + ? WHERE name = ?`,
			amount, object); err != nil {
			return ledgerResult{}, err
		}
	}

	if _, err := tx2.ExecContext(ctx,
		`UPDATE tasks SET status='done', attempts = attempts + 1 WHERE id = ?`, taskID); err != nil {
		return ledgerResult{}, err
	}
	if err := tx2.Commit(); err != nil {
		return ledgerResult{}, err
	}

	bal, _ := balance(ctx, db, object)
	nEff, _ := countEffects(ctx, db, key)
	return ledgerResult{Status: "applied", Balance: bal, Effects: nEff, TaskStatus: "done"}, nil
}

// apply retries transient races (deadlock 1213, duplicate-key 1062 on the
// task insert) a bounded number of times, re-running the whole idempotent
// unit each time. Business rejections (different_params, insufficient_balance)
// are returned by applyOnce as non-error results and are never retried.
func apply(ctx context.Context, db *sql.DB, op ledgerOp, subject, action, object string, amount int64) (ledgerResult, error) {
	key := idemKey(subject, action, object, amount)
	const maxAttempts = 12
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		r, err := applyOnce(ctx, db, op, subject, action, object, amount)
		if err == nil {
			return r, nil
		}
		lastErr = err
		if !isTransient(err) {
			return ledgerResult{}, err
		}
		select {
		case <-ctx.Done():
			return ledgerResult{}, ctx.Err()
		case <-time.After(time.Duration(attempt+1) * 5 * time.Millisecond):
		}
	}
	// Exhausted: another request owns the key; return the committed result.
	r, err := readCommitted(ctx, db, subject, action, object, key)
	if err != nil {
		return ledgerResult{}, fmt.Errorf("apply retries exhausted (%v): %w", lastErr, err)
	}
	return r, nil
}

// deduct is the debit direction (扣减); credit is the deposit direction (入账).
func deduct(ctx context.Context, db *sql.DB, subject, action, object string, amount int64) (ledgerResult, error) {
	return apply(ctx, db, opDebit, subject, action, object, amount)
}

func credit(ctx context.Context, db *sql.DB, subject, action, object string, amount int64) (ledgerResult, error) {
	return apply(ctx, db, opCredit, subject, action, object, amount)
}

// isTransient reports whether err is a short-lived MySQL conflict that is safe
// to retry as a whole idempotent unit: duplicate key (1062) or deadlock (1213).
func isTransient(err error) bool {
	var me *mysql.MySQLError
	if errors.As(err, &me) {
		return me.Number == 1062 || me.Number == 1213
	}
	return false
}

// syntheticFaults injects transient deadlock errors into the apply phase of
// applyOnce. Keyed by subject; a positive count causes that many transient
// failures before the write succeeds. Used only by scenario 6; never touches
// real infrastructure.
var syntheticFaults = struct {
	mu sync.Mutex
	m  map[string]int
}{m: map[string]int{}}

func armFault(subject string, count int) {
	syntheticFaults.mu.Lock()
	defer syntheticFaults.mu.Unlock()
	syntheticFaults.m[subject] = count
}

func injectFault(subject string) error {
	syntheticFaults.mu.Lock()
	defer syntheticFaults.mu.Unlock()
	if n := syntheticFaults.m[subject]; n > 0 {
		syntheticFaults.m[subject] = n - 1
		return &mysql.MySQLError{Number: 1213, Message: "synthetic deadlock injection"}
	}
	return nil
}

func readCommitted(ctx context.Context, db *sql.DB, subject, action, object, key string) (ledgerResult, error) {
	bal, err := balance(ctx, db, object)
	if err != nil {
		return ledgerResult{}, err
	}
	nEff, err := countEffects(ctx, db, key)
	if err != nil {
		return ledgerResult{}, err
	}
	var status string
	err = db.QueryRowContext(ctx,
		`SELECT status FROM tasks WHERE subject=? AND action=? AND object=?`,
		subject, action, object).Scan(&status)
	if err != nil {
		return ledgerResult{}, err
	}
	return ledgerResult{Status: "duplicate", Balance: bal, Effects: nEff, TaskStatus: status}, nil
}

func balance(ctx context.Context, db *sql.DB, name string) (int64, error) {
	var b int64
	err := db.QueryRowContext(ctx, `SELECT balance FROM accounts WHERE name = ?`, name).Scan(&b)
	return b, err
}

func countEffects(ctx context.Context, db *sql.DB, key string) (int, error) {
	var n int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM effects WHERE idem_key = ?`, key).Scan(&n)
	return n, err
}

func countAudit(ctx context.Context, db *sql.DB, taskID int64) (int, error) {
	var n int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_log WHERE task_id = ?`, taskID).Scan(&n)
	return n, err
}

func seedAccount(ctx context.Context, db *sql.DB, name string, bal int64) error {
	_, err := db.ExecContext(ctx,
		`INSERT INTO accounts(name, balance) VALUES(?, ?) ON DUPLICATE KEY UPDATE balance = VALUES(balance)`,
		name, bal)
	return err
}

func taskIDByKey(ctx context.Context, db *sql.DB, subject, action, object string) (int64, error) {
	var id int64
	err := db.QueryRowContext(ctx,
		`SELECT id FROM tasks WHERE subject=? AND action=? AND object=?`, subject, action, object).Scan(&id)
	return id, err
}

// ---------------------------------------------------------------------------
// scenarios

func scenarioEmptyReplay(ctx context.Context, db *sql.DB, c *checker) {
	fmt.Println("== scenario 1: empty-database replay (up -> up, no drift) ==")

	initial, err := listTables(ctx, db)
	c.check("list initial tables", err == nil, fmt.Sprintf("%v", err))
	if err != nil {
		return
	}
	fromEmpty := len(initial) == 0
	fmt.Printf("  initial table count = %d (from-empty=%v)\n", len(initial), fromEmpty)

	n1, err := applyMigrations(ctx, db)
	expectedApplied := 2
	if !fromEmpty {
		expectedApplied = 0
	}
	c.check("first up succeeds", err == nil && n1 == expectedApplied, fmt.Sprintf("applied=%d want=%d err=%v", n1, expectedApplied, err))

	after1, _ := listTables(ctx, db)
	sorted := append([]string(nil), after1...)
	sort.Strings(sorted)
	same := len(sorted) == len(expectedTables)
	if same {
		for i := range sorted {
			if sorted[i] != expectedTables[i] {
				same = false
				break
			}
		}
	}
	c.check("first up creates full schema", same, fmt.Sprintf("tables=%v", sorted))

	fp1, err := schemaFingerprint(ctx, db)
	c.check("fingerprint after first up", err == nil, fmt.Sprintf("%v", err))

	n2, err := applyMigrations(ctx, db)
	c.check("second up is a no-op", err == nil && n2 == 0, fmt.Sprintf("applied=%d err=%v", n2, err))

	fp2, err := schemaFingerprint(ctx, db)
	c.check("fingerprint after second up", err == nil, fmt.Sprintf("%v", err))

	c.check("replay produced no schema drift", fp1 == fp2, "fingerprints differ")

	var versions int
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&versions)
	c.check("migration versions not duplicated", versions == 2, fmt.Sprintf("versions=%d", versions))
}

func scenarioTaskIdempotency(ctx context.Context, db *sql.DB, c *checker, runID string) {
	fmt.Println("== scenario 2: persistent task same-key idempotency ==")

	acct := "acct-" + runID
	if err := seedAccount(ctx, db, acct, 1000); err != nil {
		c.check("seed account", false, err.Error())
		return
	}

	subject, action := "ledger", "deduct"

	r1, err := deduct(ctx, db, subject, action, acct, 100)
	c.check("first delivery applies", err == nil && r1.Status == "applied", fmt.Sprintf("r=%+v err=%v", r1, err))
	c.check("balance deducted once (900)", r1.Balance == 900, fmt.Sprintf("balance=%d", r1.Balance))
	c.check("exactly one effect row", r1.Effects == 1, fmt.Sprintf("effects=%d", r1.Effects))

	// redeliver the identical key (same subject/action/object/amount)
	r2, err := deduct(ctx, db, subject, action, acct, 100)
	c.check("redelivery returns duplicate", err == nil && r2.Status == "duplicate", fmt.Sprintf("r=%+v err=%v", r2, err))
	c.check("redelivery returns original result (900)", r2.Balance == 900, fmt.Sprintf("balance=%d", r2.Balance))
	c.check("redelivery applies no new effect (still 1)", r2.Effects == 1, fmt.Sprintf("effects=%d", r2.Effects))

	// same key but different amount -> rejected, no state change
	r3, err := deduct(ctx, db, subject, action, acct, 200)
	c.check("different params for same key rejected", err == nil && r3.Status == "rejected" && r3.Reason == "different_params", fmt.Sprintf("r=%+v err=%v", r3, err))
	c.check("rejected params leave balance unchanged (900)", r3.Balance == 900, fmt.Sprintf("balance=%d", r3.Balance))

	// a genuinely different key (different object) must still apply
	acct2 := "acct2-" + runID
	if err := seedAccount(ctx, db, acct2, 1000); err != nil {
		c.check("seed second account", false, err.Error())
		return
	}
	r4, err := deduct(ctx, db, subject, action, acct2, 50)
	c.check("different key applies", err == nil && r4.Status == "applied", fmt.Sprintf("r=%+v err=%v", r4, err))
	c.check("different key deducts its own account (950)", r4.Balance == 950, fmt.Sprintf("balance=%d", r4.Balance))
}

func scenarioRollback(ctx context.Context, db *sql.DB, c *checker, runID string) {
	fmt.Println("== scenario 3: rollback leaves no partial effect ==")

	acct := "acct-rollback-" + runID
	if err := seedAccount(ctx, db, acct, 100); err != nil {
		c.check("seed rollback account", false, err.Error())
		return
	}
	subject, action := "ledger", "deduct"

	// 150 from a 100 balance must fail: the effect+audit writes must be rolled
	// back with the guarded balance update, leaving no partial effect.
	r1, err := deduct(ctx, db, subject, action, acct, 150)
	c.check("over-deduct rejected", err == nil && r1.Status == "rejected" && r1.Reason == "insufficient_balance", fmt.Sprintf("r=%+v err=%v", r1, err))
	c.check("balance unchanged after rejection (100)", r1.Balance == 100, fmt.Sprintf("balance=%d", r1.Balance))

	tid, _ := taskIDByKey(ctx, db, subject, action, acct)
	key := idemKey(subject, action, acct, 150)
	nEff, _ := countEffects(ctx, db, key)
	c.check("no effect row persisted (rolled back)", nEff == 0, fmt.Sprintf("effects=%d", nEff))
	nAudit, _ := countAudit(ctx, db, tid)
	c.check("no audit row persisted (rolled back)", nAudit == 0, fmt.Sprintf("audit=%d", nAudit))

	var status string
	_ = db.QueryRowContext(ctx, `SELECT status FROM tasks WHERE id=?`, tid).Scan(&status)
	c.check("task still pending for retry", status == "pending", fmt.Sprintf("status=%s", status))

	// retry with a valid amount must succeed on the same task row
	r2, err := deduct(ctx, db, subject, action, acct, 100)
	c.check("retry after rollback succeeds", err == nil && r2.Status == "applied", fmt.Sprintf("r=%+v err=%v", r2, err))
	c.check("retry deducts correctly (0)", r2.Balance == 0, fmt.Sprintf("balance=%d", r2.Balance))

	// unique idem_key is the last line of defence: a direct duplicate insert
	// is rejected by the schema even if logic is bypassed.
	dupKey := idemKey(subject, action, acct, 100)
	if _, err := db.ExecContext(ctx, `INSERT INTO effects(task_id, idem_key, amount) VALUES(?, ?, ?)`, tid, dupKey, 100); err != nil {
		c.check("duplicate idem_key rejected by unique key", isDuplicateKey(err), err.Error())
	} else {
		c.check("duplicate idem_key rejected by unique key", false, "insert unexpectedly succeeded")
	}
}

func scenarioSameKeyConcurrency(ctx context.Context, db *sql.DB, c *checker, runID string) {
	fmt.Println("== scenario 5: same-key concurrency ==")

	acct := "acct-conc-" + runID
	if err := seedAccount(ctx, db, acct, 1000); err != nil {
		c.check("seed concurrency account", false, err.Error())
		return
	}

	subject, action := "ledger", "deduct"
	amount := int64(60)
	const n = 100

	results := make([]ledgerResult, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results[i], errs[i] = deduct(ctx, db, subject, action, acct, amount)
		}(i)
	}
	close(start)
	wg.Wait()

	applied, duplicate, rejected, failed := 0, 0, 0, 0
	for i := 0; i < n; i++ {
		if errs[i] != nil {
			failed++
			continue
		}
		switch results[i].Status {
		case "applied":
			applied++
		case "duplicate":
			duplicate++
		case "rejected":
			rejected++
		}
	}

	c.check("100 same-key requests all settle without error", failed == 0, fmt.Sprintf("failed=%d", failed))
	c.check("exactly one applied under concurrency", applied == 1, fmt.Sprintf("applied=%d", applied))
	c.check("99 concurrent duplicates observed", duplicate == 99, fmt.Sprintf("duplicate=%d", duplicate))
	c.check("no business rejection under same key", rejected == 0, fmt.Sprintf("rejected=%d", rejected))

	bal, _ := balance(ctx, db, acct)
	c.check("balance deducted exactly once (940)", bal == 940, fmt.Sprintf("balance=%d", bal))
	c.check("balance never negative", bal >= 0, fmt.Sprintf("balance=%d", bal))

	key := idemKey(subject, action, acct, amount)
	nEff, _ := countEffects(ctx, db, key)
	c.check("exactly one effect row under concurrency", nEff == 1, fmt.Sprintf("effects=%d", nEff))
}

func scenarioFailureRecovery(ctx context.Context, db *sql.DB, c *checker, runID string) {
	fmt.Println("== scenario 6: failure recovery ==")

	subject, action := "ledger", "deduct"

	// Part A: a worker persisted the task (status pending) but crashed before
	// applying the effect. Recovery must apply exactly once and mark done.
	acct := "acct-crash-" + runID
	if err := seedAccount(ctx, db, acct, 500); err != nil {
		c.check("seed crash account", false, err.Error())
		return
	}
	amount := int64(80)
	res, err := db.ExecContext(ctx,
		`INSERT INTO tasks(subject, action, object, amount, status) VALUES(?, ?, ?, ?, 'pending')`,
		subject, action, acct, amount)
	if err != nil {
		c.check("seed pending task (simulated crash)", false, err.Error())
		return
	}
	tid, _ := res.LastInsertId()

	r1, err := deduct(ctx, db, subject, action, acct, amount)
	c.check("recovery applies pending task", err == nil && r1.Status == "applied", fmt.Sprintf("r=%+v err=%v", r1, err))
	c.check("recovery deducts exactly once (420)", r1.Balance == 420, fmt.Sprintf("balance=%d", r1.Balance))
	c.check("recovery writes exactly one effect", r1.Effects == 1, fmt.Sprintf("effects=%d", r1.Effects))

	var status string
	_ = db.QueryRowContext(ctx, `SELECT status FROM tasks WHERE id = ?`, tid).Scan(&status)
	c.check("task marked done after recovery", status == "done", fmt.Sprintf("status=%s", status))

	r2, err := deduct(ctx, db, subject, action, acct, amount)
	c.check("redelivery after recovery is duplicate", err == nil && r2.Status == "duplicate", fmt.Sprintf("r=%+v err=%v", r2, err))
	c.check("redelivery leaves balance unchanged (420)", r2.Balance == 420, fmt.Sprintf("balance=%d", r2.Balance))

	// Part B: inject one transient deadlock into the apply phase. The first
	// attempt must roll back with no partial effect (task stays pending); the
	// bounded retry must recover and apply exactly once.
	acct2 := "acct-retry-" + runID
	if err := seedAccount(ctx, db, acct2, 300); err != nil {
		c.check("seed retry account", false, err.Error())
		return
	}
	amount2 := int64(70)
	armFault(subject, 1) // one synthetic deadlock before success

	r3, err := deduct(ctx, db, subject, action, acct2, amount2)
	c.check("transient failure recovers on retry", err == nil && r3.Status == "applied", fmt.Sprintf("r=%+v err=%v", r3, err))
	c.check("retry deducts exactly once (230)", r3.Balance == 230, fmt.Sprintf("balance=%d", r3.Balance))
	c.check("retry writes exactly one effect", r3.Effects == 1, fmt.Sprintf("effects=%d", r3.Effects))

	tid2, _ := taskIDByKey(ctx, db, subject, action, acct2)
	nAudit, _ := countAudit(ctx, db, tid2)
	c.check("failed attempt left no partial audit (exactly 1)", nAudit == 1, fmt.Sprintf("audit=%d", nAudit))
}

func scenarioCreditIdempotency(ctx context.Context, db *sql.DB, c *checker, runID string) {
	fmt.Println("== scenario 8: credit (入账) same-key idempotency ==")

	acct := "acct-credit-" + runID
	if err := seedAccount(ctx, db, acct, 100); err != nil {
		c.check("seed credit account", false, err.Error())
		return
	}
	subject, action := "ledger", "credit"

	r1, err := credit(ctx, db, subject, action, acct, 100)
	c.check("first credit applies", err == nil && r1.Status == "applied", fmt.Sprintf("r=%+v err=%v", r1, err))
	c.check("balance credited once (200)", r1.Balance == 200, fmt.Sprintf("balance=%d", r1.Balance))
	c.check("exactly one effect row", r1.Effects == 1, fmt.Sprintf("effects=%d", r1.Effects))

	// redeliver the identical key: must return the original result and never
	// credit twice.
	r2, err := credit(ctx, db, subject, action, acct, 100)
	c.check("redelivery returns duplicate", err == nil && r2.Status == "duplicate", fmt.Sprintf("r=%+v err=%v", r2, err))
	c.check("no double credit (still 200)", r2.Balance == 200, fmt.Sprintf("balance=%d", r2.Balance))
	c.check("redelivery adds no new effect (still 1)", r2.Effects == 1, fmt.Sprintf("effects=%d", r2.Effects))

	// same key, different amount -> rejected, no state change.
	r3, err := credit(ctx, db, subject, action, acct, 200)
	c.check("different params for same key rejected", err == nil && r3.Status == "rejected" && r3.Reason == "different_params", fmt.Sprintf("r=%+v err=%v", r3, err))
	c.check("rejected params leave balance unchanged (200)", r3.Balance == 200, fmt.Sprintf("balance=%d", r3.Balance))

	// a genuinely different key (different object) must still credit.
	acct2 := "acct-credit2-" + runID
	if err := seedAccount(ctx, db, acct2, 0); err != nil {
		c.check("seed second credit account", false, err.Error())
		return
	}
	r4, err := credit(ctx, db, subject, action, acct2, 30)
	c.check("different key credits independently", err == nil && r4.Status == "applied", fmt.Sprintf("r=%+v err=%v", r4, err))
	c.check("different key credits its own account (30)", r4.Balance == 30, fmt.Sprintf("balance=%d", r4.Balance))
}

func scenarioMySQLRestartRecovery(ctx context.Context, c *checker, dsn, rootDSN, runID string) {
	fmt.Println("== scenario 7: real MySQL restart -> pending recovery ==")

	subject, action := "ledger", "deduct"
	acct := "acct-restart-" + runID
	amount := int64(90)

	// Phase A: persist a pending task + account before the restart. This
	// simulates a worker that persisted the task row but crashed before
	// applying the effect.
	seed, err := sql.Open("mysql", dsn)
	if err != nil {
		c.check("open seed connection", false, err.Error())
		return
	}
	if err := seedAccount(ctx, seed, acct, 500); err != nil {
		c.check("seed restart account", false, err.Error())
		seed.Close()
		return
	}
	res, err := seed.ExecContext(ctx,
		`INSERT INTO tasks(subject, action, object, amount, status) VALUES(?, ?, ?, ?, 'pending')`,
		subject, action, acct, amount)
	if err != nil {
		c.check("seed pending task before restart", false, err.Error())
		seed.Close()
		return
	}
	tid, _ := res.LastInsertId()
	startBefore, err := serverStartEpoch(ctx, seed)
	if err != nil {
		c.check("read pre-restart server start time", false, err.Error())
		seed.Close()
		return
	}
	seed.Close()

	// Phase B: trigger a real MySQL restart via the root account. The mysql
	// service runs with restart=always and a named volume, so the same data
	// comes back after the server restarts.
	root, err := sql.Open("mysql", rootDSN)
	if err != nil {
		c.check("open root connection", false, err.Error())
		return
	}
	_, _ = root.ExecContext(ctx, "SHUTDOWN") // expected: connection drops as server restarts
	root.Close()

	// Phase C: observe the server go down, then wait for a new server process
	// to come back. Both steps are required so a skipped/failed SHUTDOWN can
	// never masquerade as a completed restart.
	if err := waitForMySQLDown(ctx, dsn, 30*time.Second); err != nil {
		c.check("mysql stops accepting connections after SHUTDOWN", false, err.Error())
		return
	}
	c.check("mysql stops accepting connections after SHUTDOWN", true, "")
	if err := waitForMySQL(ctx, dsn); err != nil {
		c.check("mysql becomes ready after restart", false, err.Error())
		return
	}
	c.check("mysql becomes ready after restart", true, "")

	// Phase D: the pending task + balance must have survived a genuine
	// restart: the new process must report a later start time than before.
	verify, err := sql.Open("mysql", dsn)
	if err != nil {
		c.check("open verify connection", false, err.Error())
		return
	}
	defer verify.Close()

	startAfter, err := serverStartEpoch(ctx, verify)
	if err != nil {
		c.check("read post-restart server start time", false, err.Error())
		return
	}
	c.check("mysql restarted with a new server start time", startAfter > startBefore,
		fmt.Sprintf("startBefore=%d startAfter=%d", startBefore, startAfter))

	var status string
	_ = verify.QueryRowContext(ctx, `SELECT status FROM tasks WHERE id = ?`, tid).Scan(&status)
	c.check("pending task survives restart", status == "pending", fmt.Sprintf("status=%s", status))
	bal, _ := balance(ctx, verify, acct)
	c.check("balance survives restart (500)", bal == 500, fmt.Sprintf("balance=%d", bal))

	// Phase E: recover the pending task exactly once.
	r1, err := deduct(ctx, verify, subject, action, acct, amount)
	c.check("recovery after restart applies", err == nil && r1.Status == "applied", fmt.Sprintf("r=%+v err=%v", r1, err))
	c.check("recovery deducts exactly once (410)", r1.Balance == 410, fmt.Sprintf("balance=%d", r1.Balance))
	c.check("recovery writes exactly one effect", r1.Effects == 1, fmt.Sprintf("effects=%d", r1.Effects))

	var st2 string
	_ = verify.QueryRowContext(ctx, `SELECT status FROM tasks WHERE id = ?`, tid).Scan(&st2)
	c.check("task marked done after recovery", st2 == "done", fmt.Sprintf("status=%s", st2))

	// Phase F: re-delivery after recovery must not apply a second time.
	r2, err := deduct(ctx, verify, subject, action, acct, amount)
	c.check("redelivery after restart is duplicate", err == nil && r2.Status == "duplicate", fmt.Sprintf("r=%+v err=%v", r2, err))
	c.check("no double deduction after restart (410)", r2.Balance == 410, fmt.Sprintf("balance=%d", r2.Balance))
	c.check("still exactly one effect after restart", r2.Effects == 1, fmt.Sprintf("effects=%d", r2.Effects))
}

func scenarioValkey(ctx context.Context, c *checker, host, port string) {
	fmt.Println("== scenario 4: valkey smoke check (internal network) ==")
	addr := net.JoinHostPort(host, port)
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	c.check("connect to valkey", err == nil, fmt.Sprintf("%v", err))
	if err != nil {
		return
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	r := bufio.NewReader(conn)
	w := bufio.NewWriter(conn)

	cmd := func(args ...string) (string, error) {
		fmt.Fprintf(w, "*%d\r\n", len(args))
		for _, a := range args {
			fmt.Fprintf(w, "$%d\r\n%s\r\n", len(a), a)
		}
		if err := w.Flush(); err != nil {
			return "", err
		}
		return readReply(r)
	}

	ping, err := cmd("PING")
	c.check("PING -> PONG", err == nil && ping == "PONG", fmt.Sprintf("got=%q err=%v", ping, err))

	k := "t05:" + newRunID()
	_, err = cmd("SET", k, "hello")
	c.check("SET ok", err == nil, fmt.Sprintf("%v", err))

	got, err := cmd("GET", k)
	c.check("GET returns value", err == nil && got == "hello", fmt.Sprintf("got=%q err=%v", got, err))

	del, err := cmd("DEL", k)
	c.check("DEL removes key", err == nil && del == "1", fmt.Sprintf("del=%q err=%v", del, err))

	// keep ctx usage honest
	_ = ctx
}

func readReply(r *bufio.Reader) (string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return "", err
	}
	line = strings.TrimRight(line, "\r\n")
	switch {
	case strings.HasPrefix(line, "+"):
		return line[1:], nil
	case strings.HasPrefix(line, "-"):
		return "", errors.New("valkey error: " + line[1:])
	case strings.HasPrefix(line, ":"):
		return line[1:], nil
	case strings.HasPrefix(line, "$"):
		n, err := strconv.Atoi(line[1:])
		if err != nil {
			return "", err
		}
		if n < 0 {
			return "", nil
		}
		buf := make([]byte, n+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return "", err
		}
		return string(buf[:n]), nil
	default:
		return line, nil
	}
}
