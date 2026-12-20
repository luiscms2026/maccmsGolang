package updatetask

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/update"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// schemaDDL is the minimal synthetic SQLite schema for the update GormStore,
// mirroring the columns the update package's row projections read. Only
// synthetic data is used; no network, no real keys, no external service.
var schemaDDL = []string{
	`CREATE TABLE update_site_state (
		channel TEXT PRIMARY KEY,
		highest_sequence INTEGER NOT NULL DEFAULT 0,
		latest_version TEXT,
		latest_severity TEXT,
		latest_published_at TEXT,
		latest_expires_at TEXT,
		manifest_sha256 TEXT,
		trust_doc_sha256 TEXT,
		trust_issued_at TEXT,
		state TEXT NOT NULL DEFAULT 'idle',
		staged_version TEXT,
		staged_sha256 TEXT,
		staged_at TEXT,
		install_task_id TEXT,
		last_checked_at TEXT,
		last_error TEXT,
		auto_install_security INTEGER NOT NULL DEFAULT 0,
		updated_at TEXT
	)`,
	`CREATE TABLE update_task (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		task_id TEXT NOT NULL UNIQUE,
		action TEXT NOT NULL,
		channel TEXT NOT NULL,
		version TEXT NOT NULL,
		sequence INTEGER NOT NULL DEFAULT 0,
		artifact_sha256 TEXT NOT NULL,
		manifest_sha256 TEXT NOT NULL,
		manifest_envelope TEXT NOT NULL,
		requested_by INTEGER NOT NULL DEFAULT 0,
		deadline TEXT NOT NULL,
		nonce TEXT NOT NULL UNIQUE,
		status TEXT NOT NULL DEFAULT 'queued',
		attempts INTEGER NOT NULL DEFAULT 0,
		claimed_by TEXT,
		claimed_at TEXT,
		heartbeat_at TEXT,
		error_code TEXT,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL,
		finished_at TEXT
	)`,
	`CREATE UNIQUE INDEX uk_action_channel_version ON update_task (action, channel, version)`,
	`CREATE INDEX idx_status_id ON update_task (status, id)`,
	`CREATE TABLE update_audit (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		event TEXT NOT NULL,
		actor TEXT NOT NULL,
		task_id TEXT,
		version TEXT,
		manifest_sha256 TEXT,
		result TEXT NOT NULL,
		error_code TEXT,
		created_at TEXT NOT NULL
	)`,
	`CREATE INDEX idx_task_id ON update_audit (task_id)`,
}

type testEnv struct {
	cmd   *Command
	svc   *update.UpdateTaskService
	store update.Store
	db    *gorm.DB
}

// newTestEnv opens a temp SQLite DB and assembles the real GormStore-backed
// task service plus the command handler under test. The production wiring
// (real MySQL + trust root + config) is deliberately absent; the command layer
// is exercised against the real service/store logic with synthetic rows.
func newTestEnv(t *testing.T) testEnv {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "update.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	for _, s := range schemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	store := update.NewGormStore(db)
	audit := update.NewAuditService(store)
	state := update.NewStateService(store, audit)
	svc := update.NewUpdateTaskService(store, state, audit)
	return testEnv{cmd: NewCommand(svc), svc: svc, store: store, db: db}
}

// seedTask creates a queued install task via the real service (the Web-side
// path the command's claim/finish/… actions consume).
func (e testEnv) seedTask(t *testing.T, channel, version, envelope string, requestedBy int64) update.Task {
	t.Helper()
	if envelope == "" {
		envelope = `{"schema":"synthetic","manifest":"bGVhZg"}`
	}
	task, err := e.svc.CreateTask(context.Background(), update.TaskCreate{
		Action:           "install",
		Channel:          channel,
		Version:          version,
		Sequence:         1,
		ArtifactSHA256:   strings.Repeat("a", 64),
		ManifestSHA256:   strings.Repeat("b", 64),
		ManifestEnvelope: envelope,
		RequestedBy:      requestedBy,
		Deadline:         time.Now().Add(time.Hour),
		Actor:            "cli",
	})
	if err != nil {
		t.Fatalf("seed task: %v", err)
	}
	return task
}

func run(t *testing.T, cmd *Command, argv ...string) (string, int) {
	t.Helper()
	return cmd.Run(context.Background(), argv)
}

func TestClaimNoTasksReturnsNone(t *testing.T) {
	env := newTestEnv(t)
	out, code := run(t, env.cmd, "claim", "--executor=host-1")
	if code != ExitOK {
		t.Fatalf("claim exit = %d, want %d (out=%q)", code, ExitOK, out)
	}
	if out != "NONE=1\n" {
		t.Fatalf("claim out = %q, want %q", out, "NONE=1\n")
	}
}

func TestClaimReturnsAndMarksInstalling(t *testing.T) {
	env := newTestEnv(t)
	env.seedTask(t, "stable", "1.2.3", "", 1)

	out, code := run(t, env.cmd, "claim", "--executor=host-1")
	if code != ExitOK {
		t.Fatalf("claim exit = %d (out=%q)", code, out)
	}
	for _, want := range []string{
		"CHANNEL=stable\n", "VERSION=1.2.3\n", "SEQUENCE=1\n",
		"ARTIFACT_SHA256=" + strings.Repeat("a", 64) + "\n",
		"MANIFEST_SHA256=" + strings.Repeat("b", 64) + "\n",
		"REQUESTED_BY=1\n", "STATUS=installing\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("claim out missing %q; got:\n%s", want, out)
		}
	}
	if !strings.HasPrefix(out, "TASK_ID=") {
		t.Fatalf("claim out missing TASK_ID line; got:\n%s", out)
	}
	if !strings.Contains(out, "DEADLINE=") {
		t.Fatalf("claim out missing DEADLINE line; got:\n%s", out)
	}

	// The task must actually be claimed (installing), not just printed.
	task, err := env.svc.ClaimNext(context.Background(), "host-2")
	if err != nil {
		t.Fatalf("second claim: %v", err)
	}
	if task != nil {
		t.Fatalf("second claim unexpectedly got a task while one is in flight: %+v", task)
	}
}

func TestHeartbeatOwnedAndForeign(t *testing.T) {
	env := newTestEnv(t)
	task := env.seedTask(t, "stable", "1.2.3", "", 0)
	if _, err := env.svc.ClaimNext(context.Background(), "host-1"); err != nil {
		t.Fatalf("claim: %v", err)
	}

	out, code := run(t, env.cmd, "heartbeat", "--task="+task.TaskID, "--executor=host-1")
	if code != ExitOK || out != "OK=1\n" {
		t.Fatalf("owned heartbeat = (%q, %d), want (%q, %d)", out, code, "OK=1\n", ExitOK)
	}

	out, code = run(t, env.cmd, "heartbeat", "--task="+task.TaskID, "--executor=host-2")
	if code != ExitOK || out != "OK=0\n" {
		t.Fatalf("foreign heartbeat = (%q, %d), want (%q, %d)", out, code, "OK=0\n", ExitOK)
	}
}

func TestFinishAndFail(t *testing.T) {
	env := newTestEnv(t)
	task := env.seedTask(t, "stable", "1.2.3", "", 0)
	if _, err := env.svc.ClaimNext(context.Background(), "host-1"); err != nil {
		t.Fatalf("claim: %v", err)
	}

	out, code := run(t, env.cmd, "finish", "--task="+task.TaskID, "--actor=cli")
	if code != ExitOK || out != "OK=1\n" {
		t.Fatalf("finish = (%q, %d), want (%q, %d)", out, code, "OK=1\n", ExitOK)
	}
	got, err := env.store.GetTask(context.Background(), task.TaskID)
	if err != nil {
		t.Fatalf("get task: %v", err)
	}
	if got.Status != "installed" {
		t.Fatalf("finish status = %q, want installed", got.Status)
	}

	// fail path with an error code.
	task2 := env.seedTask(t, "security", "1.2.4", "", 0)
	if _, err := env.svc.ClaimNext(context.Background(), "host-1"); err != nil {
		t.Fatalf("claim 2: %v", err)
	}
	out, code = run(t, env.cmd, "fail", "--task="+task2.TaskID, "--error=update_artifact_hash_mismatch", "--actor=cli")
	if code != ExitOK || out != "OK=1\n" {
		t.Fatalf("fail = (%q, %d), want (%q, %d)", out, code, "OK=1\n", ExitOK)
	}
	got2, err := env.store.GetTask(context.Background(), task2.TaskID)
	if err != nil {
		t.Fatalf("get task 2: %v", err)
	}
	if got2.Status != "install_failed" || got2.ErrorCode != "update_artifact_hash_mismatch" {
		t.Fatalf("fail task = status %q error %q, want install_failed/update_artifact_hash_mismatch", got2.Status, got2.ErrorCode)
	}
}

func TestFinishUnknownTaskFailsClosed(t *testing.T) {
	env := newTestEnv(t)
	out, code := run(t, env.cmd, "finish", "--task=AAAAAAAAAAAAAAAAAAAAAAAAAA", "--actor=cli")
	if code != ExitFail {
		t.Fatalf("finish unknown task exit = %d, want %d (out=%q)", code, ExitFail, out)
	}
	if strings.Contains(out, "OK=1") {
		t.Fatalf("finish unknown task must not print OK=1; got %q", out)
	}
}

func TestCancelQueuedAndInstalling(t *testing.T) {
	env := newTestEnv(t)
	queued := env.seedTask(t, "stable", "1.2.3", "", 0)
	out, code := run(t, env.cmd, "cancel", "--task="+queued.TaskID, "--actor=cli")
	if code != ExitOK || out != "STATUS=cancelled\n" {
		t.Fatalf("cancel queued = (%q, %d), want (%q, %d)", out, code, "STATUS=cancelled\n", ExitOK)
	}

	installing := env.seedTask(t, "stable", "1.2.4", "", 0)
	if _, err := env.svc.ClaimNext(context.Background(), "host-1"); err != nil {
		t.Fatalf("claim: %v", err)
	}
	out, code = run(t, env.cmd, "cancel", "--task="+installing.TaskID, "--actor=cli")
	if code != ExitOK || out != "STATUS=cancel_requested\n" {
		t.Fatalf("cancel installing = (%q, %d), want (%q, %d)", out, code, "STATUS=cancel_requested\n", ExitOK)
	}
}

func TestRollback(t *testing.T) {
	env := newTestEnv(t)
	task := env.seedTask(t, "stable", "1.2.3", "", 0)
	if _, err := env.svc.ClaimNext(context.Background(), "host-1"); err != nil {
		t.Fatalf("claim: %v", err)
	}
	if _, code := run(t, env.cmd, "finish", "--task="+task.TaskID, "--actor=cli"); code != ExitOK {
		t.Fatalf("finish failed")
	}

	out, code := run(t, env.cmd, "rollback", "--task="+task.TaskID, "--actor=cli")
	if code != ExitOK || out != "OK=1\n" {
		t.Fatalf("rollback = (%q, %d), want (%q, %d)", out, code, "OK=1\n", ExitOK)
	}
	got, err := env.store.GetTask(context.Background(), task.TaskID)
	if err != nil {
		t.Fatalf("get task: %v", err)
	}
	if got.Status != "rolled_back" {
		t.Fatalf("rollback status = %q, want rolled_back", got.Status)
	}
}

func TestPolicyAndState(t *testing.T) {
	env := newTestEnv(t)

	// issue #1763: fresh rows seed auto_install_security=1.
	out, code := run(t, env.cmd, "state")
	if code != ExitOK {
		t.Fatalf("state exit = %d (out=%q)", code, out)
	}
	var st stateOutput
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &st); err != nil {
		t.Fatalf("state json: %v (out=%q)", err, out)
	}
	if st.Stable.Channel != "stable" || st.Security.Channel != "security" {
		t.Fatalf("state channels = %q/%q", st.Stable.Channel, st.Security.Channel)
	}
	if st.Stable.AutoInstallSecurity != 1 || st.Security.AutoInstallSecurity != 1 {
		t.Fatalf("state default auto_install_security = %d/%d, want 1/1", st.Stable.AutoInstallSecurity, st.Security.AutoInstallSecurity)
	}

	out, code = run(t, env.cmd, "policy", "--enable=0", "--actor=cli")
	if code != ExitOK || out != "OK=1\n" {
		t.Fatalf("policy disable = (%q, %d), want (%q, %d)", out, code, "OK=1\n", ExitOK)
	}
	out, _ = run(t, env.cmd, "state")
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &st); err != nil {
		t.Fatalf("state json after disable: %v", err)
	}
	if st.Stable.AutoInstallSecurity != 0 || st.Security.AutoInstallSecurity != 0 {
		t.Fatalf("state after disable = %d/%d, want 0/0", st.Stable.AutoInstallSecurity, st.Security.AutoInstallSecurity)
	}

	out, code = run(t, env.cmd, "policy", "--enable=1", "--actor=cli")
	if code != ExitOK || out != "OK=1\n" {
		t.Fatalf("policy enable = (%q, %d)", out, code)
	}
}

func TestManifest(t *testing.T) {
	env := newTestEnv(t)
	envelope := `{"schema":"synthetic","manifest":"bGVhZg"}`
	task := env.seedTask(t, "stable", "1.2.3", envelope, 0)

	out, code := run(t, env.cmd, "manifest", "--task="+task.TaskID)
	if code != ExitOK {
		t.Fatalf("manifest exit = %d (out=%q)", code, out)
	}
	want := base64.StdEncoding.EncodeToString([]byte(envelope)) + "\n"
	if out != want {
		t.Fatalf("manifest = %q, want %q", out, want)
	}
}

func TestUnknownOpIsUsageError(t *testing.T) {
	env := newTestEnv(t)
	out, code := run(t, env.cmd, "download", "--archive=/tmp/x")
	if code != ExitUsage {
		t.Fatalf("download exit = %d, want %d (out=%q)", code, ExitUsage, out)
	}
	if !strings.Contains(out, "unknown op") {
		t.Fatalf("download out should mention unknown op; got %q", out)
	}
}

func TestMissingTaskIsUsageError(t *testing.T) {
	env := newTestEnv(t)
	out, code := run(t, env.cmd, "finish", "--actor=cli")
	if code != ExitUsage {
		t.Fatalf("finish missing --task exit = %d, want %d (out=%q)", code, ExitUsage, out)
	}
}

func TestUnknownOptionIsUsageError(t *testing.T) {
	env := newTestEnv(t)
	for _, argv := range [][]string{
		{"claim", "--url=https://evil.example/x"},
		{"claim", "--limit=5"}, // --limit belongs to the out-of-scope list action
		{"claim", "--archive=/tmp/x"},
	} {
		out, code := run(t, env.cmd, argv...)
		if code != ExitUsage {
			t.Fatalf("%v exit = %d, want %d (out=%q)", argv, code, ExitUsage, out)
		}
	}
}

func TestPolicyBadEnableIsUsageError(t *testing.T) {
	env := newTestEnv(t)
	out, code := run(t, env.cmd, "policy", "--enable=2", "--actor=cli")
	if code != ExitUsage {
		t.Fatalf("policy --enable=2 exit = %d, want %d (out=%q)", code, ExitUsage, out)
	}
}

func TestRejectsURLPathShellInputs(t *testing.T) {
	env := newTestEnv(t)
	task := env.seedTask(t, "stable", "1.2.3", "", 0)

	cases := [][]string{
		{"claim", "--executor=https://evil.example/x"},
		{"claim", "--executor=../../etc/passwd"},
		{"claim", "--executor=host; rm -rf /"},
		{"heartbeat", "--task=" + task.TaskID, "--executor=host-1; touch /tmp/pwn"},
		{"finish", "--task=../" + task.TaskID, "--actor=cli"},
		{"manifest", "--task=" + task.TaskID + " && echo x"},
	}
	for _, argv := range cases {
		out, code := run(t, env.cmd, argv...)
		if code != ExitFail {
			t.Fatalf("%v exit = %d, want %d (out=%q)", argv, code, ExitFail, out)
		}
		if strings.Contains(out, "OK=1") || strings.Contains(out, "TASK_ID=") {
			t.Fatalf("%v must not fake success; got %q", argv, out)
		}
	}
}

func TestNilServiceFailsClosed(t *testing.T) {
	out, code := NewCommand(nil).Run(context.Background(), []string{"claim"})
	if code != ExitFail {
		t.Fatalf("nil service exit = %d, want %d (out=%q)", code, ExitFail, out)
	}
}
