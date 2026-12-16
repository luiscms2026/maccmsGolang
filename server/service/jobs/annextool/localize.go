package annextool

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
)

// localizeMaxContentImages mirrors v11 MAX_CONTENT_IMAGES: at most this many
// remote <img> sources per content body are processed; the rest are skipped and
// counted.
const localizeMaxContentImages = 50

// ImageFetcher fetches a remote image by URL and returns its bytes plus the
// detected content type and extension. It is the SSRF-guarded boundary (v11
// RemoteImageFetcher via SafeHttpClient): a blocked / oversized / non-image /
// network failure is an error, and the localize service writes nothing on
// error.
type ImageFetcher interface {
	Fetch(ctx context.Context, url string) (data []byte, mime, ext string, err error)
}

// FailureStore records image-sync failures for the localize tool's skip/retry
// modes (v11 ImageSyncFailureRecorder / image_sync_failure).
type FailureStore interface {
	Record(ctx context.Context, mid int32, rid int64, field, url, reason string) error
	Clear(ctx context.Context, mid int32, rid int64, field string) error
	Has(ctx context.Context, mid int32, rid int64, field string) (bool, error)
	HasSince(ctx context.Context, mid int32, rid int64, field string, since time.Time) (bool, error)
}

// LocalizeView is one image_localize_task row (v11 detail shape).
type LocalizeView struct {
	ID            int64
	Status        Status
	MID           int32
	Field         string
	Scope         string
	Date          *string
	Mode          string
	Total         *int
	Processed     *int
	Succeeded     *int
	Failed        *int
	SkippedImages *int
	ErrorMessage  string
	RequestedBy   *int64
	CreatedAt     time.Time
	StartedAt     *time.Time
	FinishedAt    *time.Time
}

// LocalizeStore is the persistence boundary for the image_localize_task table.
type LocalizeStore interface {
	Create(ctx context.Context, mid int32, field, scope string, date *string, mode string, requestedBy int64, now time.Time) (LocalizeView, error)
	Claim(ctx context.Context, id int64, now time.Time) (ClaimOutcome, error)
	Restart(ctx context.Context, id int64, now time.Time) error
	SetTotal(ctx context.Context, id int64, total int, now time.Time) error
	UpdateProgress(ctx context.Context, id int64, processed, succeeded, failed, skippedImages int, now time.Time) error
	MarkDone(ctx context.Context, id int64, now time.Time) error
	MarkFailed(ctx context.Context, id int64, msg string, now time.Time) error
	Detail(ctx context.Context, id int64) (LocalizeView, error)
	List(ctx context.Context, page, perPage int) ([]LocalizeView, int64, error)
	HasActive(ctx context.Context) (bool, error)
}

// LocalizeService owns the remote-image localizer (v11 ImageLocalizeService):
// fetch a remote image, write it into the annex ledger via annex.Service.Create,
// then conditionally switch the content field from the remote URL to the local
// annex path. A fetch failure writes nothing (no object, no ledger row, no
// field switch).
type LocalizeService struct {
	fetcher    ImageFetcher
	annex      *annex.Service
	content    ContentStore
	store      LocalizeStore
	failures   FailureStore
	now        func() time.Time
	chunkSize  int
	maxContent int
}

// LocalizeOption configures a LocalizeService.
type LocalizeOption func(*LocalizeService)

// WithLocalizeNow injects the clock (default time.Now).
func WithLocalizeNow(fn func() time.Time) LocalizeOption {
	return func(s *LocalizeService) { s.now = fn }
}

// NewLocalizeService returns a LocalizeService over the given dependencies.
// failures may be nil, in which case a no-op recorder is used (all modes behave
// as "all").
func NewLocalizeService(fetcher ImageFetcher, annexSvc *annex.Service, content ContentStore, store LocalizeStore, failures FailureStore, opts ...LocalizeOption) *LocalizeService {
	s := &LocalizeService{
		fetcher:    fetcher,
		annex:      annexSvc,
		content:    content,
		store:      store,
		failures:   failures,
		now:        time.Now,
		chunkSize:  toolChunkSize,
		maxContent: localizeMaxContentImages,
	}
	if s.failures == nil {
		s.failures = noopFailures{}
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Trigger registers a queued localize task (v11 trigger): mid must be in the
// v10 whitelist, the other params are shape-validated, and at most one task may
// be queued/running at a time.
func (s *LocalizeService) Trigger(ctx context.Context, mid int32, field, scope, date, mode string, requestedBy int64) (LocalizeView, error) {
	if !isLocalizeSupported(mid) {
		return LocalizeView{}, ErrValidation
	}
	if field != "pic" && field != "content" {
		return LocalizeView{}, ErrValidation
	}
	if scope != "all" && scope != "date" {
		return LocalizeView{}, ErrValidation
	}
	switch mode {
	case "all", "skip_failed", "skip_today_failed", "retry_failed":
	default:
		return LocalizeView{}, ErrValidation
	}

	active, err := s.store.HasActive(ctx)
	if err != nil {
		return LocalizeView{}, err
	}
	if active {
		return LocalizeView{}, ErrLocalizeAlreadyRunning
	}

	var dp *string
	if date != "" {
		dp = &date
	}
	return s.store.Create(ctx, mid, field, scope, dp, mode, requestedBy, s.now())
}

// Claim claims a queued localize task.
func (s *LocalizeService) Claim(ctx context.Context, id int64) (ClaimOutcome, error) {
	return s.store.Claim(ctx, id, s.now())
}

// Restart refreshes a running task's started_at (crash recovery: localize is
// safe to re-run, every write-back is a conditional update).
func (s *LocalizeService) Restart(ctx context.Context, id int64) error {
	return s.store.Restart(ctx, id, s.now())
}

// MarkDone marks a running task done.
func (s *LocalizeService) MarkDone(ctx context.Context, id int64) error {
	return s.store.MarkDone(ctx, id, s.now())
}

// MarkFailed marks a queued/running task failed.
func (s *LocalizeService) MarkFailed(ctx context.Context, id int64, msg string) error {
	return s.store.MarkFailed(ctx, id, msg, s.now())
}

// Detail returns a task row.
func (s *LocalizeService) Detail(ctx context.Context, id int64) (LocalizeView, error) {
	return s.store.Detail(ctx, id)
}

// List returns a page of localize tasks, newest first.
func (s *LocalizeService) List(ctx context.Context, page, perPage int) ([]LocalizeView, int64, error) {
	return s.store.List(ctx, page, perPage)
}

// Execute runs a localize task: candidate content rows by id in chunks, each
// row fetch → annex.Create → conditional field switch, with per-chunk progress.
func (s *LocalizeService) Execute(ctx context.Context, id int64) error {
	task, err := s.store.Detail(ctx, id)
	if err != nil {
		return err
	}
	table := tableForMid(task.MID)
	if table == "" {
		return fmt.Errorf("annextool: localize mid %d not in whitelist", task.MID)
	}

	candidates, err := s.candidates(ctx, task, table)
	if err != nil {
		return err
	}
	if err := s.store.SetTotal(ctx, id, len(candidates), s.now()); err != nil {
		return err
	}

	processed, succeeded, failed, skippedImages := 0, 0, 0, 0
	for _, chunk := range chunkContentRows(candidates, s.chunkSize) {
		for _, r := range chunk {
			rid := r.ID
			var ok bool
			var sk int
			if task.Field == "pic" {
				ok, err = s.processPic(ctx, table, task.MID, rid, r.Pics["pic"])
			} else {
				ok, sk, err = s.processContent(ctx, table, task.MID, rid, r.Content)
				skippedImages += sk
			}
			if err != nil {
				return err
			}
			processed++
			if ok {
				succeeded++
			} else {
				failed++
			}
		}
		if err := s.store.UpdateProgress(ctx, id, processed, succeeded, failed, skippedImages, s.now()); err != nil {
			return err
		}
	}
	return nil
}

// candidates selects the content rows for a localize run (id order): remote
// URL match, scope=date filter, and the mode's skip/retry filter.
func (s *LocalizeService) candidates(ctx context.Context, task LocalizeView, table string) ([]ContentRow, error) {
	rows, err := s.content.Rows(ctx, table)
	if err != nil {
		return nil, err
	}
	var out []ContentRow
	for _, r := range rows {
		if !isRemoteCandidate(r, task.Field) {
			continue
		}
		if task.Scope == "date" && task.Date != nil && *task.Date != "" && !sameDate(r.UpdatedAt, *task.Date) {
			continue
		}
		switch task.Mode {
		case "retry_failed":
			has, err := s.failures.Has(ctx, task.MID, r.ID, task.Field)
			if err != nil {
				return nil, err
			}
			if !has {
				continue
			}
		case "skip_failed":
			has, err := s.failures.Has(ctx, task.MID, r.ID, task.Field)
			if err != nil {
				return nil, err
			}
			if has {
				continue
			}
		case "skip_today_failed":
			has, err := s.failures.HasSince(ctx, task.MID, r.ID, task.Field, startOfDay(s.now()))
			if err != nil {
				return nil, err
			}
			if has {
				continue
			}
		}
		out = append(out, r)
	}
	return out, nil
}

// processPic handles field=pic: fetch, annex.Create, then conditionally switch
// pic from the remote URL to the annex path (only when it still holds the URL).
// A fetch failure records the failure and writes nothing.
func (s *LocalizeService) processPic(ctx context.Context, table string, mid int32, rid int64, currentURL string) (bool, error) {
	if !strings.HasPrefix(currentURL, "http://") && !strings.HasPrefix(currentURL, "https://") {
		return true, nil
	}
	data, mime, ext, err := s.fetcher.Fetch(ctx, currentURL)
	if err != nil {
		_ = s.failures.Record(ctx, mid, rid, "pic", currentURL, err.Error())
		return false, nil
	}
	rec, err := s.annex.Create(ctx, annex.NewInput{MIME: mime, Ext: ext, MID: mid, RID: rid}, data)
	if err != nil {
		return false, err
	}
	applied, err := s.content.UpdateField(ctx, table, rid, "pic", currentURL, rec.Path)
	if err != nil {
		return false, err
	}
	_ = s.failures.Clear(ctx, mid, rid, "pic")
	return applied, nil
}

// processContent handles field=content: download each remote <img> source (up
// to maxContent, the rest skipped), then conditionally switch the whole body
// once. The last failed URL is recorded; if the body changed concurrently the
// write-back is dropped (counted failed) without overwriting.
func (s *LocalizeService) processContent(ctx context.Context, table string, mid int32, rid int64, content string) (bool, int, error) {
	urls := remoteImgSrcs(content)
	skippedImages := 0
	if len(urls) > s.maxContent {
		skippedImages = len(urls) - s.maxContent
		urls = urls[:s.maxContent]
	}
	if len(urls) == 0 {
		return true, skippedImages, nil
	}

	newContent := content
	anyFailed := false
	failedURL := ""
	for _, url := range urls {
		data, mime, ext, err := s.fetcher.Fetch(ctx, url)
		if err != nil {
			anyFailed = true
			failedURL = url
			continue
		}
		rec, err := s.annex.Create(ctx, annex.NewInput{MIME: mime, Ext: ext, MID: mid, RID: rid}, data)
		if err != nil {
			return false, skippedImages, err
		}
		newContent = strings.ReplaceAll(newContent, url, rec.Path)
	}

	if anyFailed && failedURL != "" {
		_ = s.failures.Record(ctx, mid, rid, "content", failedURL, "fetch_failed")
	} else {
		_ = s.failures.Clear(ctx, mid, rid, "content")
	}

	if newContent != content {
		applied, err := s.content.UpdateField(ctx, table, rid, "content", content, newContent)
		if err != nil {
			return false, skippedImages, err
		}
		if !applied {
			return false, skippedImages, nil
		}
	}
	return !anyFailed, skippedImages, nil
}

// isRemoteCandidate reports whether a content row is a localize candidate for
// the given field (v11 collectCandidateIds): pic must be an http(s) URL;
// content must contain an <img> and an http(s) URL.
func isRemoteCandidate(r ContentRow, field string) bool {
	if field == "pic" {
		v := r.Pics["pic"]
		return strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://")
	}
	return strings.Contains(r.Content, "<img") &&
		(strings.Contains(r.Content, "http://") || strings.Contains(r.Content, "https://"))
}

// remoteImgSrcs returns the unique http(s) <img> sources in a content body, in
// order of first appearance.
func remoteImgSrcs(content string) []string {
	srcs := imgSrcs(content)
	seen := make(map[string]struct{}, len(srcs))
	var out []string
	for _, u := range srcs {
		if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			continue
		}
		if _, ok := seen[u]; ok {
			continue
		}
		seen[u] = struct{}{}
		out = append(out, u)
	}
	return out
}

// sameDate reports whether t's date equals the YYYY-MM-DD string.
func sameDate(t time.Time, date string) bool {
	if t.IsZero() {
		return false
	}
	return t.Format("2006-01-02") == date
}

// startOfDay returns the start of t's local day (v11 skip_today_failed uses
// DATE(failed_at) = today).
func startOfDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

// chunkContentRows splits rows into chunks of size.
func chunkContentRows(rows []ContentRow, size int) [][]ContentRow {
	if size <= 0 {
		size = toolChunkSize
	}
	var out [][]ContentRow
	for i := 0; i < len(rows); i += size {
		end := i + size
		if end > len(rows) {
			end = len(rows)
		}
		out = append(out, rows[i:end])
	}
	return out
}

// noopFailures is the default FailureStore when none is injected: nothing is
// recorded, nothing is reported failed, so skip/retry modes behave as "all".
type noopFailures struct{}

func (noopFailures) Record(context.Context, int32, int64, string, string, string) error {
	return nil
}
func (noopFailures) Clear(context.Context, int32, int64, string) error { return nil }
func (noopFailures) Has(context.Context, int32, int64, string) (bool, error) {
	return false, nil
}
func (noopFailures) HasSince(context.Context, int32, int64, string, time.Time) (bool, error) {
	return false, nil
}

// MemoryLocalizeStore is an in-memory LocalizeStore for tests and local dev.
type MemoryLocalizeStore struct {
	mu   sync.Mutex
	rows map[int64]*LocalizeView
	next int64
}

// NewMemoryLocalizeStore returns an empty in-memory localize store.
func NewMemoryLocalizeStore() *MemoryLocalizeStore {
	return &MemoryLocalizeStore{rows: make(map[int64]*LocalizeView), next: 1}
}

// Create implements LocalizeStore.
func (m *MemoryLocalizeStore) Create(_ context.Context, mid int32, field, scope string, date *string, mode string, requestedBy int64, now time.Time) (LocalizeView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.next
	m.next++
	v := LocalizeView{
		ID: id, Status: StatusQueued, MID: mid, Field: field, Scope: scope,
		Date: date, Mode: mode, RequestedBy: &requestedBy, CreatedAt: now,
	}
	m.rows[id] = &v
	return v, nil
}

// Claim implements LocalizeStore.
func (m *MemoryLocalizeStore) Claim(_ context.Context, id int64, now time.Time) (ClaimOutcome, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.rows[id]
	if !ok {
		return AlreadyFinished, nil
	}
	if t.Status == StatusQueued {
		t.Status = StatusRunning
		t.StartedAt = &now
		return ClaimedFresh, nil
	}
	if t.Status == StatusRunning {
		return RecoveredFromCrash, nil
	}
	return AlreadyFinished, nil
}

// Restart implements LocalizeStore.
func (m *MemoryLocalizeStore) Restart(_ context.Context, id int64, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t, ok := m.rows[id]; ok && t.Status == StatusRunning {
		t.StartedAt = &now
	}
	return nil
}

// SetTotal implements LocalizeStore.
func (m *MemoryLocalizeStore) SetTotal(_ context.Context, id int64, total int, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t, ok := m.rows[id]; ok {
		t.Total = &total
	}
	return nil
}

// UpdateProgress implements LocalizeStore.
func (m *MemoryLocalizeStore) UpdateProgress(_ context.Context, id int64, processed, succeeded, failed, skippedImages int, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t, ok := m.rows[id]; ok && t.Status == StatusRunning {
		t.Processed = &processed
		t.Succeeded = &succeeded
		t.Failed = &failed
		t.SkippedImages = &skippedImages
	}
	return nil
}

// MarkDone implements LocalizeStore.
func (m *MemoryLocalizeStore) MarkDone(_ context.Context, id int64, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t, ok := m.rows[id]; ok && t.Status == StatusRunning {
		t.Status = StatusDone
		t.FinishedAt = &now
	}
	return nil
}

// MarkFailed implements LocalizeStore.
func (m *MemoryLocalizeStore) MarkFailed(_ context.Context, id int64, msg string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t, ok := m.rows[id]; ok && t.Status.Active() {
		t.Status = StatusFailed
		t.ErrorMessage = msg
		t.FinishedAt = &now
	}
	return nil
}

// Detail implements LocalizeStore.
func (m *MemoryLocalizeStore) Detail(_ context.Context, id int64) (LocalizeView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.rows[id]
	if !ok {
		return LocalizeView{}, ErrNotFound
	}
	return *t, nil
}

// List implements LocalizeStore.
func (m *MemoryLocalizeStore) List(_ context.Context, page, perPage int) ([]LocalizeView, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	ids := make([]int64, 0, len(m.rows))
	for id := range m.rows {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] > ids[j] })
	total := int64(len(ids))
	start := (page - 1) * perPage
	if start >= len(ids) {
		return []LocalizeView{}, total, nil
	}
	end := start + perPage
	if end > len(ids) {
		end = len(ids)
	}
	out := make([]LocalizeView, 0, end-start)
	for _, id := range ids[start:end] {
		out = append(out, *m.rows[id])
	}
	return out, total, nil
}

// HasActive implements LocalizeStore.
func (m *MemoryLocalizeStore) HasActive(_ context.Context) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.rows {
		if t.Status.Active() {
			return true, nil
		}
	}
	return false, nil
}

// Seed inserts (or overwrites) a task row with an explicit id (test helper).
func (m *MemoryLocalizeStore) Seed(id int64, v LocalizeView) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id >= m.next {
		m.next = id + 1
	}
	v.ID = id
	m.rows[id] = &v
}

// MemoryImageFetcher is an in-memory ImageFetcher for tests: URL → (bytes,
// mime, ext) with an optional per-call failure injection.
type MemoryImageFetcher struct {
	mu     sync.RWMutex
	images map[string]FetchedImage
	fail   map[string]error
}

// FetchedImage is one synthetic fetched image.
type FetchedImage struct {
	Data []byte
	MIME string
	Ext  string
}

// NewMemoryImageFetcher returns an empty in-memory fetcher.
func NewMemoryImageFetcher() *MemoryImageFetcher {
	return &MemoryImageFetcher{images: make(map[string]FetchedImage), fail: make(map[string]error)}
}

// Set maps a URL to its fetched image (test helper).
func (m *MemoryImageFetcher) Set(url string, img FetchedImage) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.images[url] = img
}

// SetFail makes a URL fail with err (test helper).
func (m *MemoryImageFetcher) SetFail(url string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fail[url] = err
}

// Fetch implements ImageFetcher.
func (m *MemoryImageFetcher) Fetch(_ context.Context, url string) ([]byte, string, string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if err, ok := m.fail[url]; ok {
		return nil, "", "", err
	}
	img, ok := m.images[url]
	if !ok {
		return nil, "", "", fmt.Errorf("annextool: fetch %s: not found", url)
	}
	return img.Data, img.MIME, img.Ext, nil
}

// MemoryFailures is an in-memory FailureStore for tests: (mid,rid,field) → url.
type MemoryFailures struct {
	mu   sync.RWMutex
	rows map[string]string
}

// NewMemoryFailures returns an empty in-memory failure store.
func NewMemoryFailures() *MemoryFailures {
	return &MemoryFailures{rows: make(map[string]string)}
}

func failureKey(mid int32, rid int64, field string) string {
	return fmt.Sprintf("%d|%d|%s", mid, rid, field)
}

// Record implements FailureStore.
func (m *MemoryFailures) Record(_ context.Context, mid int32, rid int64, field, url, _ string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows[failureKey(mid, rid, field)] = url
	return nil
}

// Clear implements FailureStore.
func (m *MemoryFailures) Clear(_ context.Context, mid int32, rid int64, field string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.rows, failureKey(mid, rid, field))
	return nil
}

// Has implements FailureStore.
func (m *MemoryFailures) Has(_ context.Context, mid int32, rid int64, field string) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.rows[failureKey(mid, rid, field)]
	return ok, nil
}

// HasSince implements FailureStore. The memory store records no timestamp, so
// any recorded failure is treated as "since" (conservative for tests).
func (m *MemoryFailures) HasSince(_ context.Context, mid int32, rid int64, field string, _ time.Time) (bool, error) {
	return m.Has(context.Background(), mid, rid, field)
}
