package update

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Persistence boundary for this slice (v11 UpdateStateService/UpdateTaskService/
// UpdateAuditService persistence over update_site_state / update_task /
// update_audit). GormStore adapts to a *gorm.DB; the schema is created by
// Migrations(), never AutoMigrate.

// State is the public view of one update_site_state row.
type State struct {
	Channel             string
	HighestSequence     int64
	LatestVersion       string
	LatestSeverity      string
	LatestPublishedAt   time.Time
	LatestExpiresAt     time.Time
	ManifestSHA256      string
	TrustDocSHA256      string
	TrustIssuedAt       time.Time
	State               string
	StagedVersion       string
	StagedSHA256        string
	StagedAt            time.Time
	InstallTaskID       string
	LastCheckedAt       time.Time
	LastError           string
	AutoInstallSecurity bool
}

// StatePatch is a set of state fields to write; nil pointer means "leave
// unchanged" (v11 UpdateStateService::save whitelist).
type StatePatch struct {
	HighestSequence     *int64
	LatestVersion       *string
	LatestSeverity      *string
	LatestPublishedAt   *time.Time
	LatestExpiresAt     *time.Time
	ManifestSHA256      *string
	TrustDocSHA256      *string
	TrustIssuedAt       *time.Time
	State               *string
	StagedVersion       *string
	StagedSHA256        *string
	StagedAt            *time.Time
	InstallTaskID       *string
	LastCheckedAt       *time.Time
	LastError           *string
	AutoInstallSecurity *bool
}

// Task is the public view of one update_task row.
type Task struct {
	ID               uint64
	TaskID           string
	Action           string
	Channel          string
	Version          string
	Sequence         int64
	ArtifactSHA256   string
	ManifestSHA256   string
	ManifestEnvelope string
	RequestedBy      int64
	Deadline         time.Time
	Nonce            string
	Status           string
	Attempts         int
	ClaimedBy        string
	ClaimedAt        time.Time
	HeartbeatAt      time.Time
	ErrorCode        string
	CreatedAt        time.Time
	UpdatedAt        time.Time
	FinishedAt       time.Time
}

// Audit is the public view of one update_audit row.
type Audit struct {
	ID             uint64
	Event          string
	Actor          string
	TaskID         string
	Version        string
	ManifestSHA256 string
	Result         string
	ErrorCode      string
	CreatedAt      time.Time
}

// TaskCreate is the task creation payload (v11 UpdateTaskService::create).
// TaskID and Nonce are server-generated; Status is NOT accepted from the
// caller — the Web side only creates a queued row, so GormStore.CreateTask
// always writes STATUS_QUEUED.
type TaskCreate struct {
	Action           string
	Channel          string
	Version          string
	Sequence         int64
	ArtifactSHA256   string
	ManifestSHA256   string
	ManifestEnvelope string
	RequestedBy      int64
	Deadline         time.Time
	TaskID           string
	Nonce            string
	Actor            string
}

// Store is the persistence boundary for the update slice.
type Store interface {
	// GetState returns the state row for channel, creating it (v11 defaults)
	// if missing. It never returns ErrNotFound for a valid channel.
	GetState(ctx context.Context, channel string) (State, error)

	// SaveState writes the non-nil fields of patch onto channel's row (v11
	// UpdateStateService::save).
	SaveState(ctx context.Context, channel string, patch StatePatch) error

	// CreateTask inserts a task row. Returns the persisted view.
	CreateTask(ctx context.Context, in TaskCreate, now time.Time) (Task, error)

	// FindTaskByVersion returns the task for (action, channel, version), or
	// nil when none exists.
	FindTaskByVersion(ctx context.Context, action, channel, version string) (*Task, error)

	// GetTask returns the task for taskID, or ErrNotFound.
	GetTask(ctx context.Context, taskID string) (*Task, error)

	// ClaimNext atomically claims the next queued task for executor, enforcing
	// the site-level single-install mutex: it locks the state rows, refuses
	// while another install is in flight, picks the oldest queued task and
	// transitions it queued→installing (claimed_by/claimed_at/heartbeat_at/
	// attempts+1). Returns nil when no task is available.
	ClaimNext(ctx context.Context, executor string, now time.Time) (*Task, error)

	// Heartbeat refreshes heartbeat_at for a task currently owned by executor
	// in a running status. Returns false when the task does not exist or is not
	// owned by executor.
	Heartbeat(ctx context.Context, taskID, executor string, now time.Time) (bool, error)

	// Transition moves taskID from from→to (conditional on status=from) with
	// the extra field updates. It returns a *VerificationError
	// (CodeInvalidTransition) when the task is not in status from or to is not
	// an allowed transition (validated by the caller via allowedTransitions).
	Transition(ctx context.Context, taskID, from, to string, fields map[string]any, now time.Time) error

	// RecentTasks returns the most recent tasks, newest first.
	RecentTasks(ctx context.Context, limit int) ([]Task, error)

	// LastAutoInstalled returns the newest auto-installed task (requested_by=0,
	// status=installed), or nil.
	LastAutoInstalled(ctx context.Context) (*Task, error)

	// StaleHeartbeats returns running tasks whose heartbeat_at is older than
	// threshold.
	StaleHeartbeats(ctx context.Context, threshold time.Time) ([]Task, error)

	// RecordAudit writes one audit row (v11 UpdateAuditService::record).
	RecordAudit(ctx context.Context, event, actor, result, taskID, version, manifestSHA256, errorCode string, now time.Time) error
}

// ErrNotFound is returned when a task does not exist.
var ErrNotFound = errors.New("update: task not found")

// ErrInvalidTransition is returned when a state transition is not allowed.
var ErrInvalidTransition = errors.New("update: " + CodeInvalidTransition)

// GormStore adapts Store to *gorm.DB over update_site_state / update_task /
// update_audit. ClaimNext runs in one transaction with the update_site_state
// rows locked (SELECT ... FOR UPDATE), so concurrent claims serialize and the
// second observes the first's committed installing state (v11
// UpdateTaskService::claimNext). The SQLite dialector strips the FOR clause but
// still serializes via its own write lock when opened with _txlock=immediate,
// which the regression tests rely on.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore { return &GormStore{db: db} }

var _ Store = (*GormStore)(nil)

func stateFromRow(r updateSiteStateRow) State {
	s := State{
		Channel:             r.Channel,
		HighestSequence:     r.HighestSequence,
		LatestVersion:       strOrEmpty(r.LatestVersion),
		LatestSeverity:      strOrEmpty(r.LatestSeverity),
		LatestPublishedAt:   parseDBTime(strOrEmpty(r.LatestPublishedAt)),
		LatestExpiresAt:     parseDBTime(strOrEmpty(r.LatestExpiresAt)),
		ManifestSHA256:      strOrEmpty(r.ManifestSHA256),
		TrustDocSHA256:      strOrEmpty(r.TrustDocSHA256),
		TrustIssuedAt:       parseDBTime(strOrEmpty(r.TrustIssuedAt)),
		State:               r.State,
		StagedVersion:       strOrEmpty(r.StagedVersion),
		StagedSHA256:        strOrEmpty(r.StagedSHA256),
		StagedAt:            parseDBTime(strOrEmpty(r.StagedAt)),
		InstallTaskID:       strOrEmpty(r.InstallTaskID),
		LastCheckedAt:       parseDBTime(strOrEmpty(r.LastCheckedAt)),
		LastError:           strOrEmpty(r.LastError),
		AutoInstallSecurity: r.AutoInstallSecurity != 0,
	}
	return s
}

func taskFromRow(r updateTaskRow) Task {
	return Task{
		ID:               r.ID,
		TaskID:           r.TaskID,
		Action:           r.Action,
		Channel:          r.Channel,
		Version:          r.Version,
		Sequence:         r.Sequence,
		ArtifactSHA256:   r.ArtifactSHA256,
		ManifestSHA256:   r.ManifestSHA256,
		ManifestEnvelope: r.ManifestEnvelope,
		RequestedBy:      r.RequestedBy,
		Deadline:         parseDBTime(r.Deadline),
		Nonce:            r.Nonce,
		Status:           r.Status,
		Attempts:         r.Attempts,
		ClaimedBy:        strOrEmpty(r.ClaimedBy),
		ClaimedAt:        parseDBTime(strOrEmpty(r.ClaimedAt)),
		HeartbeatAt:      parseDBTime(strOrEmpty(r.HeartbeatAt)),
		ErrorCode:        strOrEmpty(r.ErrorCode),
		CreatedAt:        parseDBTime(r.CreatedAt),
		UpdatedAt:        parseDBTime(r.UpdatedAt),
		FinishedAt:       parseDBTime(strOrEmpty(r.FinishedAt)),
	}
}

func taskToRow(t Task) updateTaskRow {
	return updateTaskRow{
		ID:               t.ID,
		TaskID:           t.TaskID,
		Action:           t.Action,
		Channel:          t.Channel,
		Version:          t.Version,
		Sequence:         t.Sequence,
		ArtifactSHA256:   t.ArtifactSHA256,
		ManifestSHA256:   t.ManifestSHA256,
		ManifestEnvelope: t.ManifestEnvelope,
		RequestedBy:      t.RequestedBy,
		Deadline:         formatDBTime(t.Deadline),
		Nonce:            t.Nonce,
		Status:           t.Status,
		Attempts:         t.Attempts,
		ClaimedBy:        strPtrOrNil(t.ClaimedBy),
		ClaimedAt:        timeStrPtrOrNil(t.ClaimedAt),
		HeartbeatAt:      timeStrPtrOrNil(t.HeartbeatAt),
		ErrorCode:        strPtrOrNil(t.ErrorCode),
		CreatedAt:        formatDBTime(t.CreatedAt),
		UpdatedAt:        formatDBTime(t.UpdatedAt),
		FinishedAt:       timeStrPtrOrNil(t.FinishedAt),
	}
}

func strOrEmpty(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func strPtrOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func timeStrPtrOrNil(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	return strPtr(formatDBTime(t))
}

// GetState implements Store.
func (s *GormStore) GetState(ctx context.Context, channel string) (State, error) {
	if channel != "stable" && channel != "security" {
		return State{}, verr(CodeManifestInvalid, "channel")
	}
	if err := ensureStateRow(ctx, s.db, channel); err != nil {
		return State{}, err
	}
	var row updateSiteStateRow
	if err := s.db.WithContext(ctx).Where("channel = ?", channel).First(&row).Error; err != nil {
		return State{}, err
	}
	return stateFromRow(row), nil
}

// ensureStateRow creates the channel row if missing (v11 UpdateStateService::get
// INSERT IGNORE, issue #1763: new rows seed auto_install_security=1).
func ensureStateRow(ctx context.Context, db *gorm.DB, channel string) error {
	nowStr := formatDBTime(time.Now().UTC())
	switch db.Dialector.Name() {
	case "sqlite", "sqlite3":
		return db.WithContext(ctx).Exec(
			`INSERT OR IGNORE INTO update_site_state (channel, highest_sequence, state, auto_install_security, updated_at) VALUES (?, 0, 'idle', 1, ?)`,
			channel, nowStr,
		).Error
	default: // mysql
		return db.WithContext(ctx).Exec(
			`INSERT IGNORE INTO update_site_state (channel, highest_sequence, state, auto_install_security, updated_at) VALUES (?, 0, 'idle', 1, ?)`,
			channel, nowStr,
		).Error
	}
}

// SaveState implements Store.
func (s *GormStore) SaveState(ctx context.Context, channel string, patch StatePatch) error {
	if channel != "stable" && channel != "security" {
		return verr(CodeManifestInvalid, "channel")
	}
	// Ensure the row exists before the UPDATE, otherwise an empty table (or a
	// missing channel row) silently updates 0 rows and returns nil (v11
	// UpdateStateService::save first calls get() which INSERT IGNOREs).
	if err := ensureStateRow(ctx, s.db, channel); err != nil {
		return err
	}
	updates := make(map[string]any)
	setStr := func(k string, v *string) {
		if v != nil {
			updates[k] = *v
		}
	}
	setInt := func(k string, v *int64) {
		if v != nil {
			updates[k] = *v
		}
	}
	setTime := func(k string, v *time.Time) {
		if v != nil {
			updates[k] = formatDBTime(*v)
		}
	}
	setInt("highest_sequence", patch.HighestSequence)
	setStr("latest_version", patch.LatestVersion)
	setStr("latest_severity", patch.LatestSeverity)
	setTime("latest_published_at", patch.LatestPublishedAt)
	setTime("latest_expires_at", patch.LatestExpiresAt)
	setStr("manifest_sha256", patch.ManifestSHA256)
	setStr("trust_doc_sha256", patch.TrustDocSHA256)
	setTime("trust_issued_at", patch.TrustIssuedAt)
	setStr("state", patch.State)
	setStr("staged_version", patch.StagedVersion)
	setStr("staged_sha256", patch.StagedSHA256)
	setTime("staged_at", patch.StagedAt)
	setStr("install_task_id", patch.InstallTaskID)
	setTime("last_checked_at", patch.LastCheckedAt)
	setStr("last_error", patch.LastError)
	if patch.AutoInstallSecurity != nil {
		if *patch.AutoInstallSecurity {
			updates["auto_install_security"] = 1
		} else {
			updates["auto_install_security"] = 0
		}
	}
	if len(updates) == 0 {
		return nil
	}
	updates["updated_at"] = formatDBTime(time.Now().UTC())
	return s.db.WithContext(ctx).Model(&updateSiteStateRow{}).
		Where("channel = ?", channel).Updates(updates).Error
}

// CreateTask implements Store.
func (s *GormStore) CreateTask(ctx context.Context, in TaskCreate, now time.Time) (Task, error) {
	nowStr := formatDBTime(now)
	row := updateTaskRow{
		TaskID:           in.TaskID,
		Action:           in.Action,
		Channel:          in.Channel,
		Version:          in.Version,
		Sequence:         in.Sequence,
		ArtifactSHA256:   in.ArtifactSHA256,
		ManifestSHA256:   in.ManifestSHA256,
		ManifestEnvelope: in.ManifestEnvelope,
		RequestedBy:      in.RequestedBy,
		Deadline:         formatDBTime(in.Deadline),
		Nonce:            in.Nonce,
		Status:           statusQueued,
		Attempts:         0,
		CreatedAt:        nowStr,
		UpdatedAt:        nowStr,
	}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return Task{}, err
	}
	return taskFromRow(row), nil
}

// FindTaskByVersion implements Store.
func (s *GormStore) FindTaskByVersion(ctx context.Context, action, channel, version string) (*Task, error) {
	var row updateTaskRow
	err := s.db.WithContext(ctx).
		Where("action = ? AND channel = ? AND version = ?", action, channel, version).
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	t := taskFromRow(row)
	return &t, nil
}

// GetTask implements Store.
func (s *GormStore) GetTask(ctx context.Context, taskID string) (*Task, error) {
	var row updateTaskRow
	err := s.db.WithContext(ctx).Where("task_id = ?", taskID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	t := taskFromRow(row)
	return &t, nil
}

// ClaimNext implements Store.
func (s *GormStore) ClaimNext(ctx context.Context, executor string, now time.Time) (*Task, error) {
	nowStr := formatDBTime(now)

	// Ensure both channel rows exist so the FOR UPDATE below has lock objects
	// (v11 UpdateTaskService::claimNext INSERT IGNORE).
	for _, ch := range []string{"stable", "security"} {
		if err := ensureStateRow(ctx, s.db, ch); err != nil {
			return nil, err
		}
	}

	var out *Task
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Lock every state row to serialize site-level mutex checks.
		var states []updateSiteStateRow
		if err := tx.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).
			Find(&states).Error; err != nil {
			return err
		}

		var active int64
		if err := tx.WithContext(ctx).Model(&updateTaskRow{}).
			Where("status IN ?", []string{statusInstalling, statusCancelRequested}).
			Count(&active).Error; err != nil {
			return err
		}
		if active > 0 {
			return nil // an install is in flight: site-level single-install mutex
		}

		var row updateTaskRow
		err := tx.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("status = ? AND deadline >= ?", statusQueued, nowStr).
			Order("id ASC").First(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}

		res := tx.WithContext(ctx).Model(&updateTaskRow{}).
			Where("id = ? AND status = ?", row.ID, statusQueued).
			Updates(map[string]any{
				"status":       statusInstalling,
				"claimed_by":   truncate(executor, 64),
				"claimed_at":   nowStr,
				"heartbeat_at": nowStr,
				"updated_at":   nowStr,
				"attempts":     gorm.Expr("attempts + 1"),
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return nil // lost the race to another claim
		}

		var freshRow updateTaskRow
		if err := tx.WithContext(ctx).Where("task_id = ?", row.TaskID).First(&freshRow).Error; err != nil {
			return err
		}
		fresh := taskFromRow(freshRow)
		out = &fresh
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Heartbeat implements Store.
func (s *GormStore) Heartbeat(ctx context.Context, taskID, executor string, now time.Time) (bool, error) {
	nowStr := formatDBTime(now)
	res := s.db.WithContext(ctx).Model(&updateTaskRow{}).
		Where("task_id = ? AND claimed_by = ? AND status IN ?",
			taskID, executor, []string{statusInstalling, statusCancelRequested}).
		Updates(map[string]any{
			"heartbeat_at": nowStr,
			"updated_at":   nowStr,
		})
	if res.Error != nil {
		return false, res.Error
	}
	// A heartbeat may not change the stored value (same second); treat
	// "task exists and is owned by executor" as success, matching v11.
	var count int64
	if err := s.db.WithContext(ctx).Model(&updateTaskRow{}).
		Where("task_id = ? AND claimed_by = ? AND status IN ?",
			taskID, executor, []string{statusInstalling, statusCancelRequested}).
		Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// Transition implements Store.
func (s *GormStore) Transition(ctx context.Context, taskID, from, to string, fields map[string]any, now time.Time) error {
	updates := map[string]any{"status": to, "updated_at": formatDBTime(now)}
	for k, v := range fields {
		updates[k] = v
	}
	res := s.db.WithContext(ctx).Model(&updateTaskRow{}).
		Where("task_id = ? AND status = ?", taskID, from).
		Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		// Distinguish "not found" from "wrong status": v11 throws
		// INVALID_TRANSITION in both cases.
		return verr(CodeInvalidTransition, from+"->"+to)
	}
	return nil
}

// RecentTasks implements Store.
func (s *GormStore) RecentTasks(ctx context.Context, limit int) ([]Task, error) {
	if limit < 1 {
		limit = 1
	}
	if limit > 100 {
		limit = 100
	}
	var rows []updateTaskRow
	if err := s.db.WithContext(ctx).Order("id DESC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]Task, len(rows))
	for i, r := range rows {
		out[i] = taskFromRow(r)
	}
	return out, nil
}

// LastAutoInstalled implements Store.
func (s *GormStore) LastAutoInstalled(ctx context.Context) (*Task, error) {
	var row updateTaskRow
	err := s.db.WithContext(ctx).
		Where("action = ? AND requested_by = ? AND status = ?", actionInstall, 0, statusInstalled).
		Order("finished_at DESC, id DESC").First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	t := taskFromRow(row)
	return &t, nil
}

// StaleHeartbeats implements Store.
func (s *GormStore) StaleHeartbeats(ctx context.Context, threshold time.Time) ([]Task, error) {
	thr := formatDBTime(threshold)
	var rows []updateTaskRow
	err := s.db.WithContext(ctx).
		Where("status IN ? AND heartbeat_at < ?", []string{statusInstalling, statusCancelRequested}, thr).
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]Task, len(rows))
	for i, r := range rows {
		out[i] = taskFromRow(r)
	}
	return out, nil
}

// RecordAudit implements Store.
func (s *GormStore) RecordAudit(ctx context.Context, event, actor, result, taskID, version, manifestSHA256, errorCode string, now time.Time) error {
	row := updateAuditRow{
		Event:          truncate(event, 48),
		Actor:          truncate(actor, 64),
		TaskID:         strPtrOrNil(taskID),
		Version:        strPtrOrNil(truncate(version, 64)),
		ManifestSHA256: strPtrOrNil(manifestSHA256),
		Result:         truncate(result, 16),
		ErrorCode:      strPtrOrNil(truncate(errorCode, 64)),
		CreatedAt:      formatDBTime(now),
	}
	return s.db.WithContext(ctx).Create(&row).Error
}

// truncate truncates s to n runes (v11 mb_substr).
func truncate(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n])
}
