package aivideo

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// TaskRow is the admin-facing task-list row (v11 rowForApi): WORKING is shown
// as RUNNING, and `url` is the public object URL (empty when there is no result
// or the store cannot resolve the key).
type TaskRow struct {
	TaskID    int64  `json:"task_id"`
	VodID     int32  `json:"vod_id"`
	VodName   string `json:"vod_name"`
	Subject   string `json:"subject"`
	Status    int8   `json:"status"`
	Progress  int8   `json:"progress"`
	Error     string `json:"error"`
	ResultKey string `json:"result_key"`
	URL       string `json:"url"`
	CreatedAt string `json:"created_at"`
}

// TaskList is the console task-list response (v11 list() data shape).
type TaskList struct {
	Items     []TaskRow `json:"items"`
	Total     int       `json:"total"`
	Page      int       `json:"page"`
	PageCount int       `json:"page_count"`
}

// PreviewResult is the script-preview response (v11 ScriptBuilder::preview).
type PreviewResult struct {
	Subject string   `json:"subject"`
	Script  string   `json:"script"`
	Terms   []string `json:"terms"`
	VodName string   `json:"vod_name"`
	Message string   `json:"message"`
}

// StatusResult is the edit-page entry status (v11 AivideoAdminService::status).
type StatusResult struct {
	Enabled    bool `json:"enabled"`
	Configured bool `json:"configured"`
}

// CronURLResult is the cron-address response (v11 cronUrl).
type CronURLResult struct {
	Token string `json:"token"`
	Path  string `json:"path"`
}

// WriteBack writes a finished result into the vod's play-source group and
// returns the old result keys that were displaced (for orphan reclamation). The
// concrete D02 write-back adapter is 待联调; a nil write-back is a no-op.
type WriteBack interface {
	WriteBack(ctx context.Context, vodID int64, key, playFrom string) (replaced []string, err error)
}

// TaskService is the aivideo task orchestration (v11 AivideoTaskService). It is
// stateless: config is read fresh per operation and all persistence/outbound
// work goes through the injected capabilities.
type TaskService struct {
	repo      Repository
	config    ConfigProvider
	client    Client
	store     ObjectStore
	lock      Lock
	writeBack WriteBack
	now       func() time.Time
	keyGen    func(objID int32) string
}

// Option configures a TaskService.
type Option func(*TaskService)

// WithLock injects the whole-round advance mutex (default: no lock, always
// unlocked round — the v11 degraded path).
func WithLock(l Lock) Option { return func(s *TaskService) { s.lock = l } }

// WithWriteBack injects the D02 write-back adapter (default: no-op, 待联调).
func WithWriteBack(w WriteBack) Option { return func(s *TaskService) { s.writeBack = w } }

// WithNow injects the clock (default: time.Now).
func WithNow(fn func() time.Time) Option { return func(s *TaskService) { s.now = fn } }

// WithKeyGen injects the result-key generator (default: upload/mpt/<date>/<md5>).
func WithKeyGen(fn func(objID int32) string) Option { return func(s *TaskService) { s.keyGen = fn } }

// New returns a TaskService backed by the given capabilities. A nil config
// yields DefaultConfig, a nil client yields the unconfigured MemoryClient, a
// nil store yields a fresh MemoryObjectStore, and a nil repo is the conservative
// empty MemoryRepo (disabled, no rows).
func New(repo Repository, config ConfigProvider, client Client, store ObjectStore, opts ...Option) *TaskService {
	if repo == nil {
		repo = NewMemoryRepo(nil)
	}
	if config == nil {
		config = ConfigFunc(func(context.Context) (Config, error) { return DefaultConfig(), nil })
	}
	if client == nil {
		client = NewMemoryClient()
	}
	if store == nil {
		store = NewMemoryObjectStore()
	}
	s := &TaskService{
		repo:   repo,
		config: config,
		client: client,
		store:  store,
		now:    time.Now,
		keyGen: defaultKeyGen,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Config returns the resolved plugin.aivideo config (read fresh per call).
func (s *TaskService) Config(ctx context.Context) (Config, error) { return s.config.Config(ctx) }

// IsEnabled reports whether the aivideo plugin is enabled (plugin.status == 2).
func (s *TaskService) IsEnabled(ctx context.Context) (bool, error) { return s.repo.IsEnabled(ctx) }

// SearchVods selects vods for the picker (v11 searchVods).
func (s *TaskService) SearchVods(ctx context.Context, keyword string) ([]VodHit, error) {
	keyword = plainText(keyword)
	if keyword == "" {
		return nil, fmt.Errorf("%w: keyword required", ErrFailed)
	}
	return s.repo.SearchVods(ctx, keyword, 20)
}

// Preview builds a script preview without persisting anything (v11 preview).
func (s *TaskService) Preview(ctx context.Context, vodID int64) (PreviewResult, error) {
	cfg, err := s.Config(ctx)
	if err != nil {
		return PreviewResult{}, err
	}
	return s.preview(ctx, vodID, cfg.ScriptMode)
}

// Status reports the edit-page entry status (v11 status()).
func (s *TaskService) Status(ctx context.Context) (StatusResult, error) {
	cfg, err := s.Config(ctx)
	if err != nil {
		return StatusResult{}, err
	}
	enabled, err := s.repo.IsEnabled(ctx)
	if err != nil {
		return StatusResult{}, err
	}
	return StatusResult{Enabled: enabled, Configured: cfg.Configured()}, nil
}

// CronURL returns the cron address (v11 cronUrl). The path is empty when no
// cron_token is configured.
func (s *TaskService) CronURL(ctx context.Context) (CronURLResult, error) {
	cfg, err := s.Config(ctx)
	if err != nil {
		return CronURLResult{}, err
	}
	if cfg.CronToken == "" {
		return CronURLResult{Token: "", Path: ""}, nil
	}
	return CronURLResult{Token: cfg.CronToken, Path: "/api/plugins/aivideo/cron?token=" + url.QueryEscape(cfg.CronToken)}, nil
}

// Create builds a task from the submitted fields and submits it to MPT (v11
// create → submit). It returns the new task id.
func (s *TaskService) Create(ctx context.Context, vodID, adminID int64, subject, script string, terms []string) (int64, error) {
	cfg, err := s.Config(ctx)
	if err != nil {
		return 0, err
	}
	if !cfg.Configured() {
		return 0, fmt.Errorf("%w: not configured", ErrFailed)
	}
	if cfg.AutoWriteback && cfg.PlayFrom == "" {
		return 0, fmt.Errorf("%w: bad play_from", ErrFailed)
	}

	vod, found, err := s.repo.LoadVod(ctx, vodID)
	if err != nil {
		return 0, err
	}
	if !found {
		return 0, fmt.Errorf("%w: vod not found", ErrFailed)
	}

	subject = plainText(subject)
	script = plainText(script)
	if subject == "" {
		name := strings.TrimSpace(vod.Name)
		sub := strings.TrimSpace(vod.Sub)
		if name != "" {
			if sub != "" {
				subject = name + sub
			} else {
				subject = name
			}
		}
	}
	if subject == "" {
		return 0, fmt.Errorf("%w: subject required", ErrFailed)
	}
	subject = truncate(subject, 200)
	script = truncate(script, 1000)

	termList := normalizeTerms(terms)

	payload := map[string]any{"video_subject": subject}
	if script != "" {
		payload["video_script"] = script
	}
	if len(termList) > 0 {
		payload["video_terms"] = termList
	}
	payload, err = applyConfigParams(payload, cfg)
	if err != nil {
		return 0, err
	}

	params, err := json.Marshal(payload)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", ErrFailed, err)
	}

	now := s.now()
	id, err := s.repo.InsertTask(ctx, &Task{
		Mid:       1,
		ObjID:     int32(vodID),
		ObjName:   truncate(strings.TrimSpace(vod.Name), 200),
		Subject:   subject,
		Script:    script,
		Terms:     strings.Join(termList, ","),
		Params:    string(params),
		Status:    StatusReady,
		AdminID:   int32(adminID),
		CreatedAt: now,
		UpdatedAt: now,
	})
	if err != nil {
		return 0, err
	}
	if _, err := s.Submit(ctx, id); err != nil {
		return 0, err
	}
	return id, nil
}

// Submit submits a READY (or retrying) task to MPT (v11 submit).
func (s *TaskService) Submit(ctx context.Context, taskID int64) (int64, error) {
	cfg, err := s.Config(ctx)
	if err != nil {
		return 0, err
	}
	task, err := s.repo.FindTask(ctx, taskID)
	if err != nil {
		return 0, err
	}
	if task == nil {
		return 0, fmt.Errorf("%w: task not found", ErrFailed)
	}

	var payload map[string]any
	if err := json.Unmarshal([]byte(task.Params), &payload); err != nil {
		return 0, fmt.Errorf("%w: task params", ErrFailed)
	}
	payload, err = applyConfigParams(payload, cfg)
	if err != nil {
		s.markFailed(ctx, taskID, err.Error())
		return 0, err
	}

	remoteID, err := s.client.Submit(ctx, payload)
	if err != nil {
		s.markFailed(ctx, taskID, safeMessage(err.Error()))
		return 0, fmt.Errorf("%w: %s", ErrFailed, safeMessage(err.Error()))
	}

	params, err := json.Marshal(payload)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", ErrFailed, err)
	}
	now := s.now()
	task.RemoteID = remoteID
	task.Status = StatusRunning
	task.Progress = 0
	task.Error = ""
	task.Params = string(params)
	task.SubmittedAt = &now
	task.UpdatedAt = now
	if err := s.repo.SaveTask(ctx, task); err != nil {
		return 0, err
	}
	return taskID, nil
}

// Retry resets a non-running task to READY and re-submits it (v11 retry).
func (s *TaskService) Retry(ctx context.Context, taskID int64) (int64, error) {
	task, err := s.repo.FindTask(ctx, taskID)
	if err != nil {
		return 0, err
	}
	if task == nil {
		return 0, fmt.Errorf("%w: task not found", ErrFailed)
	}
	if task.IsRunning() {
		return 0, fmt.Errorf("%w: %s", ErrTaskRunning, "task running")
	}
	won, err := s.repo.ResetReady(ctx, taskID, task.UpdatedAt)
	if err != nil {
		return 0, err
	}
	if !won {
		return 0, fmt.Errorf("%w: %s", ErrTaskRunning, "task running")
	}
	return s.Submit(ctx, taskID)
}

// Remove deletes a task and reclaims its result object if orphaned (v11 remove).
func (s *TaskService) Remove(ctx context.Context, taskID int64) error {
	task, err := s.repo.FindTask(ctx, taskID)
	if err != nil {
		return err
	}
	if task == nil {
		return fmt.Errorf("%w: task not found", ErrFailed)
	}
	deleted, err := s.repo.RemoveTask(ctx, taskID)
	if err != nil {
		return err
	}
	if !deleted {
		return fmt.Errorf("%w: %s", ErrTaskRunning, "task running")
	}
	s.deleteOrphans(ctx, map[string][]int32{task.ResultURL: {task.ObjID}})
	return nil
}

// RemoveMany deletes the given tasks (WORKING untouched) and reclaims orphaned
// results (v11 removeMany). It returns the number of rows actually deleted.
func (s *TaskService) RemoveMany(ctx context.Context, ids []int64) (int, error) {
	ids = dedupePositive(ids)
	if len(ids) == 0 {
		return 0, nil
	}
	files := map[string][]int32{}
	for _, id := range ids {
		t, err := s.repo.FindTask(ctx, id)
		if err != nil {
			return 0, err
		}
		if t == nil || t.Status == StatusWorking {
			continue
		}
		if key := strings.TrimSpace(t.ResultURL); key != "" {
			files[key] = append(files[key], t.ObjID)
		}
	}
	deleted, err := s.repo.RemoveMany(ctx, ids)
	if err != nil {
		return 0, err
	}
	if deleted > 0 {
		s.deleteOrphans(ctx, files)
	}
	return deleted, nil
}

// Cleanup removes DONE/FAILED tasks whose updated_at is older than days days
// (clamped 1..365, capped at 500 per call), reclaiming orphaned results (v11
// cleanup). It returns the number of rows deleted.
func (s *TaskService) Cleanup(ctx context.Context, days int) (int, error) {
	days = clamp(days, 1, 365)
	cutoff := s.now().Add(-time.Duration(days) * 24 * time.Hour)
	ids, err := s.repo.ListCleanupCandidates(ctx, cutoff, MaxCleanupBatch)
	if err != nil {
		return 0, err
	}
	return s.RemoveMany(ctx, ids)
}

// List returns the console task list (v11 list).
func (s *TaskService) List(ctx context.Context, page, taskID, vodID int) (TaskList, error) {
	items, total, page, pageCount, err := s.repo.ListTasks(ctx, page, PageSize, taskID, vodID)
	if err != nil {
		return TaskList{}, err
	}
	rows := make([]TaskRow, 0, len(items))
	for _, t := range items {
		rows = append(rows, rowForAPI(t, s.store))
	}
	return TaskList{Items: rows, Total: total, Page: page, PageCount: pageCount}, nil
}

// Ping probes the MoneyPrinterTurbo service (v11 ping). A nil error means the
// endpoint is reachable and the token is accepted.
func (s *TaskService) Ping(ctx context.Context) error {
	return s.client.Ping(ctx)
}

// Advance advances the oldest RUNNING tasks, subject to the whole-round lock
// and the per-task claim (v11 advance). It never returns an error for a busy
// round — that is reported as Busy=1 — and never panics.
func (s *TaskService) Advance(ctx context.Context, limit int) (AdvanceCounts, error) {
	if s.lock == nil {
		return s.advanceLocked(ctx, limit)
	}
	token, ok, err := s.lock.Acquire(ctx)
	if err != nil {
		// Lock store down: degrade to an unlocked round (v11 same); the
		// per-task claim still prevents double-processing a task.
		return s.advanceLocked(ctx, limit)
	}
	if !ok {
		return AdvanceCounts{Busy: 1}, nil
	}
	defer func() { _ = s.lock.Release(ctx, token) }()
	return s.advanceLocked(ctx, limit)
}

// advanceLocked runs one advance round assuming the lock is held (or degraded).
func (s *TaskService) advanceLocked(ctx context.Context, limit int) (AdvanceCounts, error) {
	cfg, err := s.Config(ctx)
	if err != nil {
		return AdvanceCounts{}, err
	}
	if limit <= 0 {
		limit = cfg.PollLimit
	}
	limit = clamp(limit, 1, 20)

	s.reclaimExpiredLeases(ctx)
	s.resubmitStaleReady(ctx, cfg)

	rows, err := s.repo.ListRunning(ctx, limit)
	if err != nil {
		return AdvanceCounts{}, err
	}

	counts := AdvanceCounts{}
	deadline := s.now().Add(AdvanceDeadline * time.Second)
	for _, task := range rows {
		if s.now().After(deadline) {
			counts.Deferred++
			counts.Pending++
			continue
		}
		counts.Checked++

		won, err := s.repo.ClaimRunning(ctx, task.ID, task.UpdatedAt)
		if err != nil {
			return AdvanceCounts{}, err
		}
		if !won {
			// Another claimant won this task; leave it for them.
			counts.Pending++
			continue
		}

		outcome := s.advanceOne(ctx, task, cfg)
		switch outcome {
		case "done":
			counts.Done++
		case "failed":
			counts.Failed++
		default:
			counts.Pending++
		}
	}
	return counts, nil
}

// advanceOne advances a single claimed (WORKING) task, returning the outcome
// bucket: "done", "failed" or "pending" (v11 advanceOne).
func (s *TaskService) advanceOne(ctx context.Context, task Task, cfg Config) string {
	id := task.ID
	if task.RemoteID == "" {
		s.markFailed(ctx, id, "no remote id")
		return "failed"
	}

	anchor := task.CreatedAt
	if task.SubmittedAt != nil && !task.SubmittedAt.IsZero() {
		anchor = *task.SubmittedAt
	}
	if s.now().Sub(anchor) > TaskTTL*time.Second {
		s.markFailed(ctx, id, "timeout")
		return "failed"
	}

	res, err := s.client.QueryTask(ctx, task.RemoteID)
	if err != nil {
		s.releaseLease(ctx, id, nil)
		return "pending"
	}
	if res.Failed {
		msg := res.Error
		if msg == "" {
			msg = "remote failed"
		}
		s.markFailed(ctx, id, msg)
		return "failed"
	}
	if res.Done {
		if s.finish(ctx, task, res.Path, cfg) {
			return "done"
		}
		return "failed"
	}
	s.releaseLease(ctx, id, intPtr(int8(clamp(res.Progress, 0, 100))))
	return "pending"
}

// finish downloads the result, writes it to object storage and marks the task
// DONE, then performs the write-back (v11 finish). A download/store failure
// fails the task and never writes the object.
func (s *TaskService) finish(ctx context.Context, task Task, relPath string, cfg Config) bool {
	id := task.ID
	data, err := s.client.Download(ctx, relPath)
	if err != nil {
		s.markFailed(ctx, id, safeMessage(err.Error()))
		return false
	}
	key := s.keyGen(task.ObjID)
	if err := s.store.Write(ctx, key, data); err != nil {
		s.markFailed(ctx, id, safeMessage(err.Error()))
		return false
	}

	now := s.now()
	task.ResultURL = key
	task.Progress = 100
	task.Status = StatusDone
	task.Error = ""
	task.UpdatedAt = now
	if err := s.repo.SaveTask(ctx, &task); err != nil {
		return false
	}

	if cfg.AutoWriteback && s.writeBack != nil {
		replaced, err := s.writeBack.WriteBack(ctx, int64(task.ObjID), key, cfg.PlayFrom)
		if err != nil {
			// Write-back failure does not roll back the task (v11 same); the
			// reason is recorded on the task's error column for the operator.
			markError := safeMessage(err.Error())
			cur, ferr := s.repo.FindTask(ctx, id)
			if ferr == nil && cur != nil {
				cur.Error = truncate(markError, 500)
				cur.UpdatedAt = s.now()
				_ = s.repo.SaveTask(ctx, cur)
			}
		} else {
			files := map[string][]int32{}
			for _, old := range replaced {
				old = strings.TrimLeft(strings.TrimSpace(old), "/")
				if old != "" && old != key {
					files[old] = append(files[old], task.ObjID)
				}
			}
			s.deleteOrphans(ctx, files)
		}
	}
	return true
}

// PurgeOrphanResults reaps result objects that no task and no vod play address
// references, in batches (v11 purgeOrphanResults). It first clears result_url
// on the tasks themselves so they do not count as referrers, then runs the
// orphan judgement. It returns the number of objects deleted.
func (s *TaskService) PurgeOrphanResults(ctx context.Context, max int) (int, error) {
	handled := 0
	for handled < max {
		rows, err := s.repo.ListWithResult(ctx, MaxPurgeBatch)
		if err != nil {
			return handled, err
		}
		if len(rows) == 0 {
			break
		}
		files := map[string][]int32{}
		ids := make([]int64, 0, len(rows))
		for _, r := range rows {
			key := strings.TrimSpace(r.ResultURL)
			if key == "" {
				continue
			}
			files[key] = append(files[key], r.ObjID)
			ids = append(ids, r.ID)
		}
		if err := s.repo.ClearResultURLs(ctx, ids); err != nil {
			return handled, err
		}
		handled += s.deleteOrphans(ctx, files)
	}
	return handled, nil
}

// deleteOrphans deletes result objects that no longer have any referrer (v11
// deleteOrphans): only upload/mpt/ keys without ".."; skipped when another task
// still references it or a related vod's play address contains it.
func (s *TaskService) deleteOrphans(ctx context.Context, files map[string][]int32) int {
	deleted := 0
	for key, vodIDs := range files {
		key = strings.TrimSpace(key)
		if key == "" || !strings.HasPrefix(key, "upload/mpt/") || strings.Contains(key, "..") {
			continue
		}
		inUse, err := s.repo.ResultURLInUse(ctx, key)
		if err != nil || inUse {
			continue
		}
		vodIDs = positive(vodIDs)
		if len(vodIDs) > 0 {
			refs, err := s.repo.VodPlayURLRefs(ctx, vodIDs, key)
			if err != nil || refs {
				continue
			}
		}
		if err := s.store.Delete(ctx, key); err != nil {
			// v11 logs a warning and keeps going; the object stays and can be
			// retried on a later round.
			continue
		}
		deleted++
	}
	return deleted
}

// reclaimExpiredLeases returns abandoned WORKING claims to RUNNING (v11).
func (s *TaskService) reclaimExpiredLeases(ctx context.Context) {
	_ = s.repo.ReclaimExpiredLeases(ctx, s.now().Add(-LeaseSeconds*time.Second))
}

// resubmitStaleReady re-submits at most one stale READY task per round (v11).
func (s *TaskService) resubmitStaleReady(ctx context.Context, cfg Config) {
	row, err := s.repo.OldestStaleReady(ctx, s.now().Add(-ReadyStaleSeconds*time.Second))
	if err != nil || row == nil {
		return
	}
	won, err := s.repo.ClaimStaleReady(ctx, row.ID, row.UpdatedAt)
	if err != nil || !won {
		return
	}
	if _, err := s.Submit(ctx, row.ID); err != nil {
		s.markFailed(ctx, row.ID, safeMessage(err.Error()))
	}
}

// releaseLease returns a claimed task to RUNNING (optionally updating progress).
func (s *TaskService) releaseLease(ctx context.Context, id int64, progress *int8) {
	t, err := s.repo.FindTask(ctx, id)
	if err != nil || t == nil {
		return
	}
	t.Status = StatusRunning
	if progress != nil {
		t.Progress = *progress
	}
	t.UpdatedAt = s.now()
	_ = s.repo.SaveTask(ctx, t)
}

// markFailed moves a task to FAILED with a sanitised, truncated error message.
func (s *TaskService) markFailed(ctx context.Context, id int64, msg string) {
	msg = truncate(safeMessage(msg), 200)
	t, err := s.repo.FindTask(ctx, id)
	if err != nil || t == nil {
		return
	}
	t.Status = StatusFailed
	t.Error = msg
	t.UpdatedAt = s.now()
	_ = s.repo.SaveTask(ctx, t)
}

// preview builds the script preview for the given mode (template/remote/llm).
func (s *TaskService) preview(ctx context.Context, vodID int64, mode string) (PreviewResult, error) {
	vod, found, err := s.repo.LoadVod(ctx, vodID)
	if err != nil {
		return PreviewResult{}, err
	}
	if !found {
		return PreviewResult{}, fmt.Errorf("%w: vod not found", ErrFailed)
	}
	return buildPreview(*vod, mode), nil
}

// rowForAPI converts a task to its admin-facing row (WORKING shown as RUNNING).
func rowForAPI(t Task, store ObjectStore) TaskRow {
	status := t.Status
	if status == StatusWorking {
		status = StatusRunning
	}
	url := ""
	if t.ResultURL != "" {
		url = store.URL(t.ResultURL)
	}
	return TaskRow{
		TaskID:    t.ID,
		VodID:     t.ObjID,
		VodName:   t.ObjName,
		Subject:   t.Subject,
		Status:    status,
		Progress:  t.Progress,
		Error:     t.Error,
		ResultKey: t.ResultURL,
		URL:       url,
		CreatedAt: t.CreatedAt.Format("2006-01-02 15:04:05"),
	}
}

// normalizeTerms parses the submitted terms (text or list), dedupes, truncates
// each to 60 runes and caps at 8 (v11 create()).
func normalizeTerms(terms []string) []string {
	out := make([]string, 0, len(terms))
	for _, term := range terms {
		term = plainText(term)
		term = truncate(term, 60)
		if term != "" && !containsStr(out, term) {
			out = append(out, term)
		}
		if len(out) >= 8 {
			break
		}
	}
	return out
}

// applyConfigParams re-applies the site settings onto the payload at submit
// time (v11 applyConfigParams): content fields (subject/script/terms) stay,
// aspect/voice/source/count/duration/concat/subtitle/bgm are overwritten from
// the current config, and video_materials is rebuilt for source=local.
func applyConfigParams(payload map[string]any, cfg Config) (map[string]any, error) {
	out := make(map[string]any, len(payload)+8)
	for k, v := range payload {
		out[k] = v
	}
	out["video_aspect"] = cfg.VideoAspect
	out["video_source"] = cfg.VideoSource
	out["video_count"] = cfg.VideoCount
	out["video_clip_duration"] = cfg.VideoClipDuration
	out["video_concat_mode"] = cfg.VideoConcatMode
	out["voice_name"] = cfg.VoiceName
	out["subtitle_enabled"] = cfg.SubtitleEnabled
	out["bgm_type"] = cfg.BgmType
	delete(out, "video_materials")
	if cfg.VideoSource == "local" {
		if len(cfg.LocalMaterials) == 0 {
			return nil, fmt.Errorf("%w: local materials required", ErrFailed)
		}
		mats := make([]map[string]any, 0, len(cfg.LocalMaterials))
		for _, name := range cfg.LocalMaterials {
			mats = append(mats, map[string]any{"provider": "local", "url": name, "duration": 0})
		}
		out["video_materials"] = mats
	}
	return out, nil
}

func defaultKeyGen(objID int32) string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	sum := md5.Sum(append(b[:], []byte(fmt.Sprintf("_%d", objID))...))
	return fmt.Sprintf("upload/mpt/%s/%x.mp4", time.Now().Format("20060102"), sum)
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func containsStr(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func dedupePositive(ids []int64) []int64 {
	seen := make(map[int64]bool, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func positive(ids []int32) []int32 {
	out := make([]int32, 0, len(ids))
	for _, id := range ids {
		if id > 0 {
			out = append(out, id)
		}
	}
	return out
}

func intPtr(v int8) *int8 { return &v }
