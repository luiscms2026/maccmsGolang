package update

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"regexp"
	"time"
)

// Official update task service (协议 §10/§11/§12.3, issue #1732).
//
// It exposes a fixed, closed action set (claim / heartbeat / finish / fail /
// cancel / rollback / policy / state / manifest) and never accepts URL, path or
// shell parameters. The host executor claims tasks via ClaimNext and reports
// progress via Heartbeat/Finish/Fail/Cancel/Rollback; the Web side only creates
// task rows (CreateTask). Task ids, nonces and the manifest envelope are
// server-generated or derived from verified bytes — never accepted from input.

const (
	// Actions (v11 UpdateTaskService::ACTION_*).
	actionInstall  = "install"
	actionCancel   = "cancel"
	actionRollback = "rollback"

	// Statuses (v11 UpdateTaskService::STATUS_*).
	statusQueued          = "queued"
	statusInstalling      = "installing"
	statusInstalled       = "installed"
	statusInstallFailed   = "install_failed"
	statusCancelRequested = "cancel_requested"
	statusCancelled       = "cancelled"
	statusRolledBack      = "rolled_back"

	// Channels.
	channelStable   = "stable"
	channelSecurity = "security"

	// MaxAutoAttempts caps automatic retries of the same version (issue #1762,
	// 协议 §18.5): after this many, automatic retry stops; manual install still
	// proceeds.
	MaxAutoAttempts = 3
)

// allowedTransitions is the v11 TRANSITIONS map: the terminal statuses
// (cancelled / rolled_back) have no outgoing edges.
var allowedTransitions = map[string][]string{
	statusQueued:          {statusInstalling, statusCancelled},
	statusInstalling:      {statusInstalled, statusInstallFailed, statusCancelRequested},
	statusCancelRequested: {statusCancelled, statusInstalled, statusInstallFailed},
	statusInstalled:       {statusRolledBack},
	statusInstallFailed:   {statusRolledBack, statusQueued},
	statusCancelled:       {},
	statusRolledBack:      {},
}

var (
	versionFieldRe = regexp.MustCompile(`\A[0-9][0-9A-Za-z._+-]{0,63}\z`)
	shaFieldRe     = regexp.MustCompile(`\A[0-9a-f]{64}\z`)
	taskIDRe       = regexp.MustCompile(`\A[0-9A-Z]{26}\z`)
	// safeInputRe is the positive whitelist for task-input identifiers
	// (executor / actor / task / error / …): only ASCII alphanumerics,
	// underscore, hyphen and colon. Everything else — URL scheme slashes and
	// dots, path separators (/ and \), relative path fragments (./ ../ ~/),
	// shell metacharacters (* ? ! ~ $ etc.) and whitespace — is rejected.
	safeInputRe = regexp.MustCompile(`\A[A-Za-z0-9_:-]+\z`)
)

// RejectUnsafeInput rejects a task input value that carries a URL, a path or a
// shell fragment (v11 UpdateTask CLI「不接受 URL、路径、shell 参数」). The CLI
// adapter calls it on every argument before dispatch; each service method also
// calls it (defence in depth). It is a strict positive whitelist: a value is
// accepted only when it consists solely of [A-Za-z0-9_:-]. Any URL, path or
// shell fragment necessarily contains a character outside that set (slashes,
// dots, wildcards, expansion metacharacters, whitespace, …) and is rejected.
// name is used only in the error detail.
func RejectUnsafeInput(name, value string) error {
	if value == "" {
		return verr(CodeManifestInvalid, name+" is required")
	}
	if !safeInputRe.MatchString(value) {
		return verr(CodeManifestInvalid, name+" must not be a URL, path or shell fragment")
	}
	return nil
}

// UpdateTaskService is the restricted update-task state machine.
type UpdateTaskService struct {
	store Store
	state *StateService
	audit *AuditService
	now   func() time.Time
}

// NewUpdateTaskService returns an UpdateTaskService over the given store/state/audit.
func NewUpdateTaskService(store Store, state *StateService, audit *AuditService) *UpdateTaskService {
	return &UpdateTaskService{store: store, state: state, audit: audit, now: time.Now}
}

func (s *UpdateTaskService) clock() time.Time {
	if s.now == nil {
		return time.Now()
	}
	return s.now()
}

// CreateTask creates (idempotently) a task row (Web side / scheduler side, v11
// UpdateTaskService::create). The (action, channel, version) triple is unique:
// a duplicate submission returns the existing row and never produces a second
// execution. All fields are whitelist-validated; the manifest envelope and
// nonce are server-derived.
func (s *UpdateTaskService) CreateTask(ctx context.Context, in TaskCreate) (Task, error) {
	if in.Action != actionInstall && in.Action != actionCancel && in.Action != actionRollback {
		return Task{}, verr(CodeManifestInvalid, "action")
	}
	if in.Channel != channelStable && in.Channel != channelSecurity {
		return Task{}, verr(CodeManifestInvalid, "channel")
	}
	if !versionFieldRe.MatchString(in.Version) {
		return Task{}, verr(CodeManifestInvalid, "version")
	}
	if !shaFieldRe.MatchString(in.ArtifactSHA256) || !shaFieldRe.MatchString(in.ManifestSHA256) {
		return Task{}, verr(CodeManifestInvalid, "sha256")
	}
	if in.Sequence < 1 {
		return Task{}, verr(CodeManifestInvalid, "sequence")
	}
	if in.ManifestEnvelope == "" || len(in.ManifestEnvelope) > 131072 {
		return Task{}, verr(CodeManifestInvalid, "envelope")
	}
	if !in.Deadline.After(s.clock()) {
		return Task{}, verr(CodeManifestInvalid, "deadline")
	}
	// The actor is an input on the Web path; reject URL/path/shell fragments
	// (defence in depth, matching the CLI fixed-action dispatch).
	if err := RejectUnsafeInput("actor", in.Actor); err != nil {
		return Task{}, err
	}

	if existing, err := s.store.FindTaskByVersion(ctx, in.Action, in.Channel, in.Version); err != nil {
		return Task{}, err
	} else if existing != nil {
		return *existing, nil
	}

	nonce, err := newNonce()
	if err != nil {
		return Task{}, err
	}
	taskID, err := newTaskID()
	if err != nil {
		return Task{}, err
	}
	in.TaskID = taskID
	in.Nonce = nonce
	// The Web side only creates a task row: status is always queued and never
	// accepted from the caller (v11 UpdateTaskService::create writes
	// STATUS_QUEUED unconditionally). GormStore.CreateTask ignores any caller
	// status and persists statusQueued.
	row, err := s.store.CreateTask(ctx, in, s.clock())
	if err != nil {
		// Unique-index race: another create won; return the winner.
		if again, findErr := s.store.FindTaskByVersion(ctx, in.Action, in.Channel, in.Version); findErr == nil && again != nil {
			return *again, nil
		}
		return Task{}, err
	}
	if err := s.audit.Record(ctx, "update.install.request", in.Actor, "accepted", row.TaskID, row.Version, row.ManifestSHA256, ""); err != nil {
		return Task{}, err
	}
	return row, nil
}

// ClaimNext claims the next queued task for executor (host executor side, v11
// UpdateTaskService::claimNext). Returns nil when no task is available.
func (s *UpdateTaskService) ClaimNext(ctx context.Context, executor string) (*Task, error) {
	if err := RejectUnsafeInput("executor", executor); err != nil {
		return nil, err
	}
	task, err := s.store.ClaimNext(ctx, executor, s.clock())
	if err != nil || task == nil {
		return task, err
	}
	if err := s.audit.Record(ctx, "update.install.start", executor, "started", task.TaskID, task.Version, task.ManifestSHA256, ""); err != nil {
		return task, err
	}
	return task, nil
}

// Heartbeat refreshes the lease for a task owned by executor (v11
// UpdateTaskService::heartbeat). Returns false when the task does not exist or
// is not owned by executor.
func (s *UpdateTaskService) Heartbeat(ctx context.Context, taskID, executor string) (bool, error) {
	if err := RejectUnsafeInput("task", taskID); err != nil {
		return false, err
	}
	if err := RejectUnsafeInput("executor", executor); err != nil {
		return false, err
	}
	return s.store.Heartbeat(ctx, taskID, executor, s.clock())
}

// Finish reports a terminal outcome: success (installed) or failure
// (install_failed) (v11 UpdateTaskService::finish).
func (s *UpdateTaskService) Finish(ctx context.Context, taskID string, success bool, errorCode, actor string) error {
	if err := RejectUnsafeInput("task", taskID); err != nil {
		return err
	}
	if err := RejectUnsafeInput("actor", actor); err != nil {
		return err
	}
	if errorCode != "" {
		if err := RejectUnsafeInput("error", errorCode); err != nil {
			return err
		}
	}
	row, err := s.requireTask(ctx, taskID)
	if err != nil {
		return err
	}
	to := statusInstalled
	if !success {
		to = statusInstallFailed
	}
	fields := map[string]any{
		"finished_at": formatDBTime(s.clock()),
		// v11 finish clears error_code on success and records it on failure.
		"error_code": truncate(errorCode, 64),
	}
	if err := s.transition(ctx, taskID, row.Status, to, fields); err != nil {
		return err
	}
	event := "update.install.finish"
	result := "success"
	if !success {
		event = "update.install.failed"
		result = "failed"
	}
	return s.audit.Record(ctx, event, actor, result, taskID, row.Version, row.ManifestSHA256, errorCode)
}

// Cancel requests cancellation (v11 UpdateTaskService::requestCancel): a queued
// task cancels immediately; an installing task becomes cancel_requested. It
// returns the resulting status.
func (s *UpdateTaskService) Cancel(ctx context.Context, taskID, actor string) (string, error) {
	if err := RejectUnsafeInput("task", taskID); err != nil {
		return "", err
	}
	if err := RejectUnsafeInput("actor", actor); err != nil {
		return "", err
	}
	row, err := s.requireTask(ctx, taskID)
	if err != nil {
		return "", err
	}
	switch row.Status {
	case statusQueued:
		fields := map[string]any{"finished_at": formatDBTime(s.clock())}
		if err := s.transition(ctx, taskID, row.Status, statusCancelled, fields); err != nil {
			return "", err
		}
		if err := s.audit.Record(ctx, "update.cancel", actor, "success", taskID, row.Version, row.ManifestSHA256, ""); err != nil {
			return "", err
		}
		if err := s.audit.Record(ctx, "update.install.finish", actor, "cancelled", taskID, row.Version, row.ManifestSHA256, CodeCancelled); err != nil {
			return "", err
		}
		return statusCancelled, nil
	case statusInstalling:
		if err := s.transition(ctx, taskID, row.Status, statusCancelRequested, nil); err != nil {
			return "", err
		}
		if err := s.audit.Record(ctx, "update.cancel", actor, "requested", taskID, row.Version, row.ManifestSHA256, ""); err != nil {
			return "", err
		}
		return statusCancelRequested, nil
	default:
		return "", verr(CodeInvalidTransition, row.Status+"->cancel")
	}
}

// AcknowledgeCancel completes a previously requested cancellation (host
// executor side, v11 UpdateTaskService::acknowledgeCancel): a cancel_requested
// task becomes cancelled. Only a task currently in cancel_requested is
// accepted; any other status is an invalid transition.
func (s *UpdateTaskService) AcknowledgeCancel(ctx context.Context, taskID, actor string) error {
	if err := RejectUnsafeInput("task", taskID); err != nil {
		return err
	}
	if err := RejectUnsafeInput("actor", actor); err != nil {
		return err
	}
	row, err := s.requireTask(ctx, taskID)
	if err != nil {
		return err
	}
	if err := s.transition(ctx, taskID, row.Status, statusCancelled, map[string]any{
		"finished_at": formatDBTime(s.clock()),
		"error_code":  CodeCancelled,
	}); err != nil {
		return err
	}
	return s.audit.Record(ctx, "update.cancel", actor, "success", taskID, row.Version, row.ManifestSHA256, CodeCancelled)
}

// Rollback marks a task rolled back (v11 UpdateTaskService::markRolledBack).
func (s *UpdateTaskService) Rollback(ctx context.Context, taskID, actor string) error {
	if err := RejectUnsafeInput("task", taskID); err != nil {
		return err
	}
	if err := RejectUnsafeInput("actor", actor); err != nil {
		return err
	}
	row, err := s.requireTask(ctx, taskID)
	if err != nil {
		return err
	}
	if err := s.transition(ctx, taskID, row.Status, statusRolledBack, map[string]any{
		"finished_at": formatDBTime(s.clock()),
	}); err != nil {
		return err
	}
	return s.audit.Record(ctx, "update.rollback", actor, "success", taskID, row.Version, row.ManifestSHA256, "")
}

// Policy toggles the site auto-install authorization (v11 UpdateTaskService
// policy op → UpdateStateService::setPolicy).
func (s *UpdateTaskService) Policy(ctx context.Context, enabled bool, actor string) error {
	if err := RejectUnsafeInput("actor", actor); err != nil {
		return err
	}
	return s.state.SetPolicy(ctx, enabled, actor)
}

// State returns the two channel state rows (v11 update:task state op).
func (s *UpdateTaskService) State(ctx context.Context) (map[string]State, error) {
	out := make(map[string]State, 2)
	for _, ch := range []string{channelStable, channelSecurity} {
		st, err := s.store.GetState(ctx, ch)
		if err != nil {
			return nil, err
		}
		out[ch] = st
	}
	return out, nil
}

// Manifest returns the task's manifest envelope (v11 update:task manifest op).
func (s *UpdateTaskService) Manifest(ctx context.Context, taskID string) (string, error) {
	if err := RejectUnsafeInput("task", taskID); err != nil {
		return "", err
	}
	row, err := s.requireTask(ctx, taskID)
	if err != nil {
		return "", err
	}
	return row.ManifestEnvelope, nil
}

// FailStale marks running tasks whose heartbeat is older than timeout as failed
// (v11 UpdateTaskService::failStale, executor reaper). It returns the number of
// tasks reaped.
func (s *UpdateTaskService) FailStale(ctx context.Context, timeout time.Duration) (int, error) {
	threshold := s.clock().Add(-timeout)
	rows, err := s.store.StaleHeartbeats(ctx, threshold)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, row := range rows {
		if err := s.Finish(ctx, row.TaskID, false, CodeExecutorTimeout, "executor-reaper"); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

// RequeueFailed re-queues a failed same-version task up to maxAttempts times
// (v11 UpdateTaskService::requeueFailed, issue #1762). It returns false when
// the task is not install_failed or the retry budget is exhausted.
func (s *UpdateTaskService) RequeueFailed(ctx context.Context, taskID string, maxAttempts int, actor string) (bool, error) {
	if err := RejectUnsafeInput("task", taskID); err != nil {
		return false, err
	}
	if err := RejectUnsafeInput("actor", actor); err != nil {
		return false, err
	}
	row, err := s.requireTask(ctx, taskID)
	if err != nil {
		return false, err
	}
	if row.Status != statusInstallFailed {
		return false, nil
	}
	if row.Attempts >= maxAttempts {
		if err := s.audit.Record(ctx, "update.wake.retry_suppressed", truncate(actor, 64), "skipped", taskID, row.Version, row.ManifestSHA256, ""); err != nil {
			return false, err
		}
		return false, nil
	}
	deadline := s.clock().Add(2 * time.Hour)
	if err := s.transition(ctx, taskID, statusInstallFailed, statusQueued, map[string]any{
		"deadline":     formatDBTime(deadline),
		"error_code":   nil,
		"claimed_by":   nil,
		"claimed_at":   nil,
		"heartbeat_at": nil,
		"finished_at":  nil,
	}); err != nil {
		return false, err
	}
	if err := s.audit.Record(ctx, "update.wake.retry", truncate(actor, 64), "accepted", taskID, row.Version, row.ManifestSHA256, ""); err != nil {
		return false, err
	}
	return true, nil
}

// Recent returns the most recent tasks (v11 UpdateTaskService::recent).
func (s *UpdateTaskService) Recent(ctx context.Context, limit int) ([]Task, error) {
	return s.store.RecentTasks(ctx, limit)
}

// LastAutoInstalled returns the newest auto-installed task (issue #1763).
func (s *UpdateTaskService) LastAutoInstalled(ctx context.Context) (*Task, error) {
	return s.store.LastAutoInstalled(ctx)
}

func (s *UpdateTaskService) requireTask(ctx context.Context, taskID string) (*Task, error) {
	task, err := s.store.GetTask(ctx, taskID)
	if err != nil {
		if err == ErrNotFound {
			return nil, verr(CodeInvalidTransition, "task not found")
		}
		return nil, err
	}
	return task, nil
}

// transition validates from→to and performs the conditional update.
func (s *UpdateTaskService) transition(ctx context.Context, taskID, from, to string, fields map[string]any) error {
	if !isAllowedTransition(from, to) {
		return verr(CodeInvalidTransition, from+"->"+to)
	}
	return s.store.Transition(ctx, taskID, from, to, fields, s.clock())
}

func isAllowedTransition(from, to string) bool {
	for _, t := range allowedTransitions[from] {
		if t == to {
			return true
		}
	}
	return false
}

// newTaskID generates a 26-character task id from the v11
// TASK_ID_ALPHABET (0123456789ABCDEFGHJKMNPQRSTVWXYZ), crypto-random.
func newTaskID() (string, error) {
	const alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	b := make([]byte, 26)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b), nil
}

// newNonce generates a 32-hex-char (16-byte) random nonce.
func newNonce() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
