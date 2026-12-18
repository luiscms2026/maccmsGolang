package recovery

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/backup"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// businessTables are the synthetic "whole-site" recoverable business tables:
// users = 用户余额, orders = 订单, pages = 可用页面 (DB-level proxy).
var businessTables = []string{"users", "orders", "pages"}

// testMigrations is the synthetic, reentrant business DDL applied through the
// REAL versionledger contract to BOTH the source and the fresh target instance,
// so the schema fingerprint and the unique constraints are verifiable end-to-end.
var testMigrations = []versionledger.Migration{
	{
		Version: 1,
		Name:    "create_users_table",
		Up:      []string{`CREATE TABLE users (id INTEGER PRIMARY KEY AUTOINCREMENT, username TEXT NOT NULL UNIQUE, balance INTEGER NOT NULL DEFAULT 0)`},
		Down:    []string{`DROP TABLE IF EXISTS users`},
	},
	{
		Version: 2,
		Name:    "create_orders_table",
		Up:      []string{`CREATE TABLE orders (id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL, order_no TEXT NOT NULL UNIQUE, amount INTEGER NOT NULL, status INTEGER NOT NULL)`},
		Down:    []string{`DROP TABLE IF EXISTS orders`},
	},
	{
		Version: 3,
		Name:    "create_pages_table",
		Up:      []string{`CREATE TABLE pages (id INTEGER PRIMARY KEY AUTOINCREMENT, slug TEXT NOT NULL UNIQUE, title TEXT NOT NULL, body TEXT NOT NULL)`},
		Down:    []string{`DROP TABLE IF EXISTS pages`},
	},
}

// Typed row shapes avoid the float64 round-trip hazard of scanning into
// map[string]any across a JSON snapshot boundary (int64 stays int64).
type userRow struct {
	ID       uint64 `json:"id" gorm:"column:id"`
	Username string `json:"username" gorm:"column:username"`
	Balance  int64  `json:"balance" gorm:"column:balance"`
}

type orderRow struct {
	ID      uint64 `json:"id" gorm:"column:id"`
	UserID  uint64 `json:"user_id" gorm:"column:user_id"`
	OrderNo string `json:"order_no" gorm:"column:order_no"`
	Amount  int64  `json:"amount" gorm:"column:amount"`
	Status  int64  `json:"status" gorm:"column:status"`
}

type pageRow struct {
	ID    uint64 `json:"id" gorm:"column:id"`
	Slug  string `json:"slug" gorm:"column:slug"`
	Title string `json:"title" gorm:"column:title"`
	Body  string `json:"body" gorm:"column:body"`
}

// snapshot is the synthetic backup-snapshot payload the producer writes to the
// synthetic object store and the executor restores from. It is deterministic
// (ordered by id) so the checksum is reproducible across a re-dump.
type snapshot struct {
	Format string     `json:"format"`
	Users  []userRow  `json:"users"`
	Orders []orderRow `json:"orders"`
	Pages  []pageRow  `json:"pages"`
}

// snapshotProducer is the synthetic BackupProducer: it dumps the recoverable
// business tables into a deterministic JSON snapshot, computes the sha256
// checksum + size via backup.Digest, and writes it to the synthetic object
// store (the stand-in for the RustFS bucket). The real mysqldump producer is
// 待联调.
type snapshotProducer struct {
	db      *gorm.DB
	objects backup.ObjectStore
}

func (p *snapshotProducer) Produce(ctx context.Context, taskID uint64) (backup.MarkDoneExtra, error) {
	var users []userRow
	var orders []orderRow
	var pages []pageRow
	if err := p.db.WithContext(ctx).Table("users").Order("id ASC").Find(&users).Error; err != nil {
		return backup.MarkDoneExtra{}, fmt.Errorf("dump users: %w", err)
	}
	if err := p.db.WithContext(ctx).Table("orders").Order("id ASC").Find(&orders).Error; err != nil {
		return backup.MarkDoneExtra{}, fmt.Errorf("dump orders: %w", err)
	}
	if err := p.db.WithContext(ctx).Table("pages").Order("id ASC").Find(&pages).Error; err != nil {
		return backup.MarkDoneExtra{}, fmt.Errorf("dump pages: %w", err)
	}
	snap := snapshot{Format: "recovery-v1", Users: users, Orders: orders, Pages: pages}
	data, err := json.Marshal(snap)
	if err != nil {
		return backup.MarkDoneExtra{}, err
	}
	checksum, size := backup.Digest(data)
	key := fmt.Sprintf("db-backups/%d.json", taskID)
	if err := p.objects.Put(ctx, key, data); err != nil {
		return backup.MarkDoneExtra{}, err
	}
	return backup.MarkDoneExtra{
		ObjectKey:  key,
		Checksum:   checksum,
		SizeBytes:  size,
		TableCount: uint32(len(businessTables)),
		RowCount:   uint64(len(users) + len(orders) + len(pages)),
	}, nil
}

// snapshotExecutor is the synthetic RestoreExecutor: it reads the snapshot from
// the synthetic object store, verifies the object checksum AND size against the
// registered ObjectRef BEFORE touching any data (corrupted backup → reject,
// original copy preserved), then applies the rows to the target instance inside
// a single transaction. The real mysqldump-import executor is 待联调.
type snapshotExecutor struct {
	db      *gorm.DB
	objects backup.ObjectStore
	calls   int
}

func (e *snapshotExecutor) Restore(ctx context.Context, ref backup.ObjectRef) (backup.MarkDoneExtra, error) {
	e.calls++
	data, err := e.objects.Get(ctx, ref.ObjectKey)
	if err != nil {
		return backup.MarkDoneExtra{}, err
	}
	checksum, size := backup.Digest(data)
	if checksum != ref.Checksum {
		return backup.MarkDoneExtra{}, fmt.Errorf("restore object checksum mismatch: registered %s actual %s (corrupted backup rejected)", ref.Checksum, checksum)
	}
	if size != ref.SizeBytes {
		return backup.MarkDoneExtra{}, fmt.Errorf("restore object size mismatch: registered %d actual %d", ref.SizeBytes, size)
	}
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return backup.MarkDoneExtra{}, err
	}
	var rows int64
	err = e.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, u := range snap.Users {
			if err := tx.Table("users").Create(&u).Error; err != nil {
				return fmt.Errorf("insert users: %w", err)
			}
			rows++
		}
		for _, o := range snap.Orders {
			if err := tx.Table("orders").Create(&o).Error; err != nil {
				return fmt.Errorf("insert orders: %w", err)
			}
			rows++
		}
		for _, p := range snap.Pages {
			if err := tx.Table("pages").Create(&p).Error; err != nil {
				return fmt.Errorf("insert pages: %w", err)
			}
			rows++
		}
		return nil
	})
	if err != nil {
		return backup.MarkDoneExtra{}, err
	}
	return backup.MarkDoneExtra{TableCount: uint32(len(businessTables)), RowCount: uint64(rows)}, nil
}

// businessData is the full business snapshot used to assert convergence and to
// prove the original copy is preserved when a restore is rejected.
type businessData struct {
	Users  []userRow
	Orders []orderRow
	Pages  []pageRow
}

func okEnqueue(_ context.Context, _ string, _ []byte) error { return nil }

type enqueueCall struct {
	queue   string
	payload string
}

func recordingEnqueuer(calls *[]enqueueCall) backup.Enqueuer {
	return func(_ context.Context, queue string, payload []byte) error {
		*calls = append(*calls, enqueueCall{queue: queue, payload: string(payload)})
		return nil
	}
}

// openDB opens an isolated synthetic SQLite instance (temp file). `_txlock=immediate`
// takes the write lock at BEGIN (closest to MySQL row-lock semantics on SQLite),
// and busy_timeout makes concurrent transactions wait rather than fail.
func openDB(t *testing.T, name string) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), name+".db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

// migrateSchema applies the synthetic business schema through the REAL
// versionledger contract and creates the db_backup_task table (AutoMigrate, as
// the backup package's own tests do — the production MySQL DDL from
// backup.Migrations() is MySQL-only and is applied by the integrator on MySQL).
func migrateSchema(t *testing.T, db *gorm.DB) {
	t.Helper()
	svc := versionledger.New(versionledger.NewGormStore(db))
	applied, err := svc.Up(context.Background(), testMigrations)
	if err != nil {
		t.Fatalf("apply business migrations: %v", err)
	}
	if applied != len(testMigrations) {
		t.Fatalf("applied migrations = %d, want %d", applied, len(testMigrations))
	}
	if err := db.AutoMigrate(&backup.Task{}); err != nil {
		t.Fatalf("migrate db_backup_task: %v", err)
	}
}

// seedSource seeds the synthetic "whole site" business data on the source
// instance: user balances, orders, and available pages.
func seedSource(t *testing.T, db *gorm.DB) {
	t.Helper()
	stmts := []string{
		`INSERT INTO users (username, balance) VALUES ('alice', 1000), ('bob', 250)`,
		`INSERT INTO orders (user_id, order_no, amount, status) VALUES (1, 'O-1001', 300, 1), (1, 'O-1002', 700, 0), (2, 'O-2001', 150, 1)`,
		`INSERT INTO pages (slug, title, body) VALUES ('home', 'Home', 'home body'), ('vod', 'Vod index', 'vod body'), ('search', 'Search', 'search body')`,
	}
	for _, s := range stmts {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
}

func readBusinessData(t *testing.T, db *gorm.DB) businessData {
	t.Helper()
	var d businessData
	if err := db.Table("users").Order("id ASC").Find(&d.Users).Error; err != nil {
		t.Fatalf("read users: %v", err)
	}
	if err := db.Table("orders").Order("id ASC").Find(&d.Orders).Error; err != nil {
		t.Fatalf("read orders: %v", err)
	}
	if err := db.Table("pages").Order("id ASC").Find(&d.Pages).Error; err != nil {
		t.Fatalf("read pages: %v", err)
	}
	return d
}

// recoverCatalog injects the done backup's catalog metadata (object_key /
// checksum / size_bytes) into the fresh instance's db_backup_task table. This
// is the operator step that points a fresh instance at a snapshot recorded
// before the disaster (计划 5.4「受保护材料」); RequestRestore still performs its
// full validation (status + hash_equals) against it.
func recoverCatalog(t *testing.T, target *gorm.DB, done backup.Task) {
	t.Helper()
	catalog := backup.Task{
		ID:        done.ID,
		Type:      backup.TypeBackup,
		Status:    backup.StatusDone,
		ObjectKey: done.ObjectKey,
		Checksum:  done.Checksum,
		SizeBytes: done.SizeBytes,
		Volumes:   1,
	}
	if err := target.Create(&catalog).Error; err != nil {
		t.Fatalf("recover catalog: %v", err)
	}
}

// setupSourceBackup drives the source instance: migrate schema, seed data,
// register a backup, run BackupJob to done, and return the source db, the
// shared synthetic object store and the done backup row.
func setupSourceBackup(t *testing.T, enqueue backup.Enqueuer) (*gorm.DB, *backup.MemoryObjectStore, backup.Task) {
	t.Helper()
	ctx := context.Background()
	source := openDB(t, "source")
	migrateSchema(t, source)
	seedSource(t, source)

	objects := backup.NewMemoryObjectStore()
	svc := backup.New(source, objects, enqueue)
	row, err := svc.RegisterBackup(ctx, nil)
	if err != nil {
		t.Fatalf("RegisterBackup: %v", err)
	}
	if err := backup.NewBackupJob(svc, &snapshotProducer{db: source, objects: objects}).Run(ctx, row.ID); err != nil {
		t.Fatalf("BackupJob.Run: %v", err)
	}
	done, err := svc.Detail(ctx, row.ID)
	if err != nil {
		t.Fatalf("Detail backup: %v", err)
	}
	if done.Status != backup.StatusDone || done.ObjectKey == nil || done.Checksum == nil || done.SizeBytes == nil {
		t.Fatalf("source backup = %+v, want done with object metadata", done)
	}
	return source, objects, done
}

// TestRecoveryEndToEndConverges is the positive full-site recovery: a synthetic
// backup snapshot of the source instance is restored into a fresh isolated
// instance and every dimension — object checksum, table constraints, user
// balance, orders, available pages, task resume — converges.
func TestRecoveryEndToEndConverges(t *testing.T) {
	ctx := context.Background()

	var deliveries []enqueueCall
	enqueue := recordingEnqueuer(&deliveries)
	source, objects, done := setupSourceBackup(t, enqueue)

	// 对象校验和收敛：registered metadata == actual object bytes.
	t.Run("object_checksum_converges", func(t *testing.T) {
		data, err := objects.Get(ctx, *done.ObjectKey)
		if err != nil {
			t.Fatalf("Get object: %v", err)
		}
		gotCS, gotSize := backup.Digest(data)
		if gotCS != *done.Checksum {
			t.Fatalf("object checksum = %s, want %s", gotCS, *done.Checksum)
		}
		if gotSize != int64(*done.SizeBytes) {
			t.Fatalf("object size = %d, want %d", gotSize, *done.SizeBytes)
		}
	})

	// Fresh isolated target instance.
	target := openDB(t, "target")
	migrateSchema(t, target)
	recoverCatalog(t, target, done)

	// Request + run restore into the fresh instance.
	targetSvc := backup.New(target, objects, enqueue)
	restoreRow, err := targetSvc.RequestRestore(ctx, done.ID, *done.Checksum)
	if err != nil {
		t.Fatalf("RequestRestore: %v", err)
	}
	executor := &snapshotExecutor{db: target, objects: objects}
	if err := backup.NewRestoreJob(targetSvc, &snapshotProducer{db: target, objects: objects}, executor).Run(ctx, restoreRow.ID, done.ID); err != nil {
		t.Fatalf("RestoreJob.Run: %v", err)
	}
	restoreDone, err := targetSvc.Detail(ctx, restoreRow.ID)
	if err != nil {
		t.Fatalf("Detail restore: %v", err)
	}
	if restoreDone.Status != backup.StatusDone {
		t.Fatalf("restore status = %s, want done (error=%v)", restoreDone.Status, restoreDone.ErrorMessage)
	}

	t.Run("enqueue_contract_exercised", func(t *testing.T) {
		if len(deliveries) != 2 || deliveries[0].queue != backup.QueueBackup || deliveries[1].queue != backup.QueueRestore {
			t.Fatalf("deliveries = %+v, want [db.backup, db.restore]", deliveries)
		}
	})

	t.Run("table_constraints_converge", func(t *testing.T) {
		srcFP, err := versionledger.New(versionledger.NewGormStore(source)).Fingerprint(ctx)
		if err != nil {
			t.Fatalf("source fingerprint: %v", err)
		}
		tgtFP, err := versionledger.New(versionledger.NewGormStore(target)).Fingerprint(ctx)
		if err != nil {
			t.Fatalf("target fingerprint: %v", err)
		}
		if srcFP != tgtFP {
			t.Fatalf("schema fingerprint drifted:\n--- source ---\n%s\n--- target ---\n%s", srcFP, tgtFP)
		}
		// Unique constraints survived restore: duplicate keys must be rejected.
		for _, dup := range []string{
			`INSERT INTO users (username, balance) VALUES ('alice', 1)`,
			`INSERT INTO orders (user_id, order_no, amount, status) VALUES (1, 'O-1001', 1, 1)`,
			`INSERT INTO pages (slug, title, body) VALUES ('home', 'x', 'y')`,
		} {
			if err := target.Exec(dup).Error; err == nil {
				t.Fatalf("duplicate key accepted on target (unique constraint lost): %s", dup)
			}
		}
	})

	t.Run("user_balance_orders_pages_converge", func(t *testing.T) {
		src := readBusinessData(t, source)
		dst := readBusinessData(t, target)
		if !reflect.DeepEqual(src.Users, dst.Users) {
			t.Fatalf("users did not converge:\n source=%+v\n target=%+v", src.Users, dst.Users)
		}
		if !reflect.DeepEqual(src.Orders, dst.Orders) {
			t.Fatalf("orders did not converge:\n source=%+v\n target=%+v", src.Orders, dst.Orders)
		}
		if !reflect.DeepEqual(src.Pages, dst.Pages) {
			t.Fatalf("pages did not converge:\n source=%+v\n target=%+v", src.Pages, dst.Pages)
		}
	})

	t.Run("task_resume_after_recovery", func(t *testing.T) {
		// 任务续跑收敛：the recovered instance keeps running tasks, and an
		// interrupted backup (running at the recovery point) is safely re-run to
		// done via RecoverRerun — never left stuck, never silently dropped.
		row, err := targetSvc.RegisterBackup(ctx, nil)
		if err != nil {
			t.Fatalf("RegisterBackup on recovered instance: %v", err)
		}
		producer := &snapshotProducer{db: target, objects: objects}
		job := backup.NewBackupJob(targetSvc, producer)
		// First delivery: claim (queued→running), then worker dies before
		// MarkDone — status stays running.
		if outcome, _, err := targetSvc.Claim(ctx, row.ID); err != nil || outcome != backup.ClaimedFresh {
			t.Fatalf("first claim = %v, %v; want ClaimedFresh", outcome, err)
		}
		// Redelivery: Claim → RecoveredFromCrash → backup re-runs → done.
		if err := job.Run(ctx, row.ID); err != nil {
			t.Fatalf("BackupJob.Run (redelivery): %v", err)
		}
		got, err := targetSvc.Detail(ctx, row.ID)
		if err != nil {
			t.Fatalf("Detail resumed backup: %v", err)
		}
		if got.Status != backup.StatusDone {
			t.Fatalf("resumed backup status = %s, want done", got.Status)
		}
		if got.ObjectKey == nil || !objects.Has(*got.ObjectKey) {
			t.Fatal("resumed backup did not produce a snapshot object")
		}
	})
}

// TestRecoveryCorruptedBackupRejected is the negative: a tampered snapshot
// object is rejected at restore time (the executor re-verifies the checksum
// BEFORE any write), the restore task is failed, and the target's original copy
// is preserved unchanged.
func TestRecoveryCorruptedBackupRejected(t *testing.T) {
	ctx := context.Background()
	_, objects, done := setupSourceBackup(t, okEnqueue)

	// Fresh target with its OWN pre-existing data — the original copy that must
	// survive a rejected restore.
	target := openDB(t, "target")
	migrateSchema(t, target)
	for _, s := range []string{
		`INSERT INTO users (username, balance) VALUES ('legacy', 999)`,
		`INSERT INTO orders (user_id, order_no, amount, status) VALUES (1, 'L-1', 42, 1)`,
		`INSERT INTO pages (slug, title, body) VALUES ('legacy', 'Legacy', 'legacy body')`,
	} {
		if err := target.Exec(s).Error; err != nil {
			t.Fatalf("seed original: %v", err)
		}
	}
	before := readBusinessData(t, target)

	recoverCatalog(t, target, done)

	// Tamper the snapshot object in the store (corruption): same key, different
	// bytes, so the actual digest no longer matches the registered checksum.
	if err := objects.Put(ctx, *done.ObjectKey, []byte(`{"format":"recovery-v1","users":null,"orders":null,"pages":null}`)); err != nil {
		t.Fatalf("tamper object: %v", err)
	}

	targetSvc := backup.New(target, objects, okEnqueue)
	// The request checksum still matches the registered catalog, so the request
	// gate passes; the corruption is caught by the executor at restore time.
	restoreRow, err := targetSvc.RequestRestore(ctx, done.ID, *done.Checksum)
	if err != nil {
		t.Fatalf("RequestRestore: %v", err)
	}
	executor := &snapshotExecutor{db: target, objects: objects}
	if err := backup.NewRestoreJob(targetSvc, &snapshotProducer{db: target, objects: objects}, executor).Run(ctx, restoreRow.ID, done.ID); err != nil {
		t.Fatalf("RestoreJob.Run: %v", err)
	}

	rd, err := targetSvc.Detail(ctx, restoreRow.ID)
	if err != nil {
		t.Fatalf("Detail restore: %v", err)
	}
	if rd.Status != backup.StatusFailed {
		t.Fatalf("restore status = %s, want failed (corrupted backup must be rejected)", rd.Status)
	}
	if rd.ErrorMessage == nil || *rd.ErrorMessage == "" {
		t.Fatal("restore failure must leave error_message")
	}
	if executor.calls != 1 {
		t.Fatalf("executor calls = %d, want 1 (rejected on first and only attempt)", executor.calls)
	}

	// 原副本保留：the target's pre-existing data is untouched; no corrupted or
	// partial data leaked in.
	if after := readBusinessData(t, target); !reflect.DeepEqual(before, after) {
		t.Fatalf("target data changed after rejected restore:\n before=%+v\n after=%+v", before, after)
	}
}

// TestRecoveryInterruptionNotAutoRedone is the negative: a restore that applied
// data once and then crashed (status left running) is NOT auto-redone on
// redelivery — it is failed via RecoverFail and the data is applied exactly
// once (no duplicate rows).
func TestRecoveryInterruptionNotAutoRedone(t *testing.T) {
	ctx := context.Background()
	source, objects, done := setupSourceBackup(t, okEnqueue)

	target := openDB(t, "target")
	migrateSchema(t, target)
	recoverCatalog(t, target, done)

	targetSvc := backup.New(target, objects, okEnqueue)
	restoreRow, err := targetSvc.RequestRestore(ctx, done.ID, *done.Checksum)
	if err != nil {
		t.Fatalf("RequestRestore: %v", err)
	}

	executor := &snapshotExecutor{db: target, objects: objects}
	job := backup.NewRestoreJob(targetSvc, &snapshotProducer{db: target, objects: objects}, executor)

	// First delivery: claim (queued→running), apply the snapshot ONCE (the
	// data-changing step), then the worker dies before MarkDone.
	if outcome, _, err := targetSvc.Claim(ctx, restoreRow.ID); err != nil || outcome != backup.ClaimedFresh {
		t.Fatalf("first claim = %v, %v; want ClaimedFresh", outcome, err)
	}
	if _, err := executor.Restore(ctx, backup.ObjectRef{
		ObjectKey: *done.ObjectKey,
		Checksum:  *done.Checksum,
		SizeBytes: int64(*done.SizeBytes),
	}); err != nil {
		t.Fatalf("first restore: %v", err)
	}
	// worker dies: no MarkDone; status stays running.

	// Redelivery: Claim → RecoveredFromCrash → RecoverFail → failed, executor
	// NOT called again.
	if err := job.Run(ctx, restoreRow.ID, done.ID); err != nil {
		t.Fatalf("RestoreJob.Run (redelivery): %v", err)
	}
	rd, err := targetSvc.Detail(ctx, restoreRow.ID)
	if err != nil {
		t.Fatalf("Detail restore: %v", err)
	}
	if rd.Status != backup.StatusFailed {
		t.Fatalf("restore status after redelivery = %s, want failed (never auto-redo)", rd.Status)
	}
	if executor.calls != 1 {
		t.Fatalf("executor calls = %d, want 1 (no duplicate data change)", executor.calls)
	}

	// Data applied exactly once: target rows equal source rows (no duplicates).
	assertConvergedData(t, source, target)
}

// assertConvergedData asserts the business rows of source and target are
// identical (used by the interruption test to prove single application).
func assertConvergedData(t *testing.T, source, target *gorm.DB) {
	t.Helper()
	src := readBusinessData(t, source)
	dst := readBusinessData(t, target)
	if !reflect.DeepEqual(src, dst) {
		t.Fatalf("business data did not converge:\n source=%+v\n target=%+v", src, dst)
	}
}
