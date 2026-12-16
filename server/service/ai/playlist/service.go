package playlist

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// Config is the resolved `ai` config entries the worker-side slice reads. Only
// the vision model is consulted (image mode); the request-side switch/caps
// (playlist_enabled, playlist_max_items, playlist_concurrency) belong to the
// Create slice.
type Config struct {
	// VisionModel is ai.playlist_vision_model. Empty means the Completer falls
	// back to the default model (v11 complete()).
	VisionModel string
}

// ConfigProvider returns the resolved `ai` config, read fresh per call. A nil
// provider yields the zero Config (VisionModel empty).
type ConfigProvider func() Config

// Service implements the worker-side D14 playlist-generation slice (v11
// MemberPlaylistService's Generate / Cancel / ReclaimStaleQueued / Refund /
// MayResume / view).
type Service struct {
	repo      Repository
	quota     Quota
	completer Completer
	recaller  Recaller
	exclude   ExcludeSource
	annex     AnnexReader
	config    ConfigProvider
	now       func() time.Time
}

// New returns a Service backed by repo. Nil collaborators are replaced with
// no-ops so the slice stays exercisable in tests: a nil quota never refunds, a
// nil completer returns empty text, a nil recaller returns an empty result, a
// nil exclude returns no exclusions, a nil annex reports image_missing, and a
// nil config yields the zero Config. Production wires the real memberquota
// service, the ai driver, the catalog recall, the recent-play reader, the annex
// object-store reader and the resolved ai config.
func New(repo Repository, quota Quota, completer Completer, recaller Recaller, exclude ExcludeSource, annex AnnexReader, config ConfigProvider) *Service {
	if quota == nil {
		quota = noopQuota{}
	}
	if completer == nil {
		completer = noopCompleter{}
	}
	if recaller == nil {
		recaller = noopRecaller{}
	}
	if exclude == nil {
		exclude = noopExclude{}
	}
	if annex == nil {
		annex = noopAnnex{}
	}
	if config == nil {
		config = func() Config { return Config{} }
	}
	return &Service{
		repo:      repo,
		quota:     quota,
		completer: completer,
		recaller:  recaller,
		exclude:   exclude,
		annex:     annex,
		config:    config,
		now:       time.Now,
	}
}

// SetNow overrides the service clock (used for cancel / reclaim timestamps and
// the stale-queued threshold; test hook).
func (s *Service) SetNow(now func() time.Time) {
	if now != nil {
		s.now = now
	}
}

func (s *Service) nowString() string {
	return s.now().In(siteLocation).Format(DateTimeLayout)
}

// Generate runs the four-stage machine for taskID and returns the curated
// playlist. It returns (nil, nil) when the task was canceled mid-flight (the
// queue consumer must discard the job without writing a result); a
// *GenerationError for deterministic failures (missing_row / image_missing /
// image_description_empty / no_match / generation_failed); and any other error
// (network/repository/completer/recaller plumbing) unchanged for the consumer
// to classify and retry.
func (s *Service) Generate(ctx context.Context, taskID int64) (*Result, error) {
	row, err := s.repo.FindByTaskID(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ErrMissingRow
	}

	theme := row.Theme
	count := max(1, row.ItemCount)
	typeIDs := parseTypeIDs(row.TypeIDs)

	// understand
	ok, err := s.enterStage(ctx, taskID, StageUnderstand)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, nil
	}
	description := ""
	if row.Mode == ModeImage {
		description, err = s.describeImage(ctx, row.AnnexID)
		if err != nil {
			return nil, err
		}
	}
	plan, err := s.understand(ctx, theme, description)
	if err != nil {
		return nil, err
	}

	// recall
	ok, err = s.enterStage(ctx, taskID, StageRecall)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, nil
	}
	limit := min(36, max(count*2, 16))
	excludeIDs, err := s.recentPlayExcludeIDs(ctx, row.UserID, typeIDs)
	if err != nil {
		return nil, err
	}
	recall, err := s.recaller.Recall(ctx, RecallRequest{
		Query:    plan.Query,
		Keywords: plan.Keywords,
		Limit:    limit,
		Filter:   RecallFilter{ExcludeIDs: excludeIDs, TypeIDs: typeIDs, Year: plan.Year, Area: plan.Area, Language: plan.Language, Genre: plan.Genre},
	})
	if err != nil {
		return nil, err
	}
	if len(recall.Cards) == 0 && (plan.Year > 0 || plan.Area != "" || plan.Language != "" || plan.Genre != "") {
		// The model's structured conditions may be too strict: retry once with
		// only the caller's type range and exclusion list (v11 generate()).
		recall, err = s.recaller.Recall(ctx, RecallRequest{
			Query:    plan.Query,
			Keywords: plan.Keywords,
			Limit:    limit,
			Filter:   RecallFilter{ExcludeIDs: excludeIDs, TypeIDs: typeIDs},
		})
		if err != nil {
			return nil, err
		}
	}
	if len(recall.Cards) == 0 {
		return nil, ErrNoMatch
	}

	// rank (progress-only: recall already returns ranked cards)
	ok, err = s.enterStage(ctx, taskID, StageRank)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, nil
	}
	writeCap := min(WriteCandidateMax, max(count*2, 16))
	candidates := recall.Cards
	if len(candidates) > writeCap {
		candidates = candidates[:writeCap]
	}

	// write
	ok, err = s.enterStage(ctx, taskID, StageWrite)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, nil
	}
	writeTheme := theme
	if writeTheme == "" {
		writeTheme = description
	}
	written, err := s.write(ctx, writeTheme, candidates, count)
	if err != nil {
		return nil, err
	}

	return &Result{Title: written.Title, Items: written.Items, CandidateCount: recall.CandidateCount}, nil
}

// Cancel implements POST /api/ai/playlists/generations/{id}/cancel (v11
// cancel(), :160): a queued/running task is conditionally failed with
// error=canceled, its canceled_at is stamped and the creation-time quota charge
// is refunded; a task already terminal yields ErrNotCancelable (409) and a
// foreign/missing task ErrNotFound (404).
func (s *Service) Cancel(ctx context.Context, userID, taskID int64) (View, error) {
	row, err := s.repo.FindOwned(ctx, userID, taskID)
	if err != nil {
		return View{}, err
	}
	if row == nil {
		return View{}, ErrNotFound
	}

	now := s.nowString()
	ok, err := s.repo.CancelActive(ctx, taskID, now)
	if err != nil {
		return View{}, err
	}
	if !ok {
		return View{}, ErrNotCancelable
	}
	if _, err := s.refund(ctx, taskID); err != nil {
		return View{}, err
	}

	return s.Show(ctx, userID, taskID)
}

// Show implements GET /api/ai/playlists/generations/{id} (v11 show(), :143):
// read-only, only the caller's own rows; a foreign or missing id is not_found.
func (s *Service) Show(ctx context.Context, userID, taskID int64) (View, error) {
	row, err := s.repo.FindOwned(ctx, userID, taskID)
	if err != nil {
		return View{}, err
	}
	if row == nil {
		return View{}, ErrNotFound
	}
	return viewFromRow(*row), nil
}

// ReclaimStaleQueued recovers queued tasks left behind by a crashed worker (v11
// reclaimStaleQueued(), issue #2234): every queued task whose ai_task.updated_at
// is strictly older than LeaseSeconds is conditionally failed with
// error=stale_queued and refunded. The conditional update keeps the reclaim
// idempotent — a task already claimed or reclaimed is skipped. It returns the
// number of tasks actually reclaimed.
func (s *Service) ReclaimStaleQueued(ctx context.Context, userID int64) (int, error) {
	threshold := s.now().Add(-LeaseSeconds * time.Second).In(siteLocation).Format(DateTimeLayout)
	rows, err := s.repo.ListStaleQueued(ctx, userID, threshold)
	if err != nil {
		return 0, err
	}

	now := s.nowString()
	reclaimed := 0
	for _, r := range rows {
		ok, err := s.repo.ReclaimStale(ctx, r.TaskID, now)
		if err != nil {
			return reclaimed, err
		}
		if !ok {
			continue
		}
		if _, err := s.refundLedger(ctx, r.LedgerID); err != nil {
			return reclaimed, err
		}
		reclaimed++
	}
	return reclaimed, nil
}

// Refund resolves the task's ledger_id and refunds it through the quota service
// (v11 refund()). The "refund at most once" guarantee lives in the quota
// service's conditional update (status 1 → 2); a missing row (or quota
// disabled, ledger_id=0) yields (false, nil) without touching anything.
func (s *Service) Refund(ctx context.Context, taskID int64) (bool, error) {
	return s.refund(ctx, taskID)
}

func (s *Service) refund(ctx context.Context, taskID int64) (bool, error) {
	ledgerID, err := s.repo.LedgerID(ctx, taskID)
	if err != nil {
		return false, err
	}
	return s.refundLedger(ctx, ledgerID)
}

func (s *Service) refundLedger(ctx context.Context, ledgerID int64) (bool, error) {
	if ledgerID <= 0 {
		return false, nil
	}
	return s.quota.Refund(ctx, ledgerID)
}

// MayResume mirrors v11 mayResume(): a processing task may be resumed after a
// re-delivery when it has recorded retryable attempts, or when its updated_at
// is unparsable or older than LeaseSeconds (the worker's lease expired). It is
// a pure function so the queue consumer can test it without a Service.
func MayResume(attempts int, updatedAt string, now time.Time) bool {
	if attempts > 0 {
		return true
	}
	t, err := time.ParseInLocation(DateTimeLayout, updatedAt, siteLocation)
	if err != nil {
		return true
	}
	return t.Before(now.Add(-LeaseSeconds * time.Second))
}

// enterStage checks the cancel guard and advances the stage column. It returns
// false when the task is no longer active (canceled or otherwise left the
// processing state), in which case Generate stops without another model call.
func (s *Service) enterStage(ctx context.Context, taskID int64, stage Stage) (bool, error) {
	active, err := s.repo.IsActive(ctx, taskID)
	if err != nil {
		return false, err
	}
	if !active {
		return false, nil
	}
	if err := s.repo.SetStage(ctx, taskID, stage); err != nil {
		return false, err
	}
	return true, nil
}

// understand turns the theme (plus image description) into structured search
// conditions with one model call; a midnight smart theme whose text already
// carries the search intent skips the call (v11 generate() + understand()).
func (s *Service) understand(ctx context.Context, theme, description string) (plan, error) {
	input := strings.TrimSpace(theme + imageNote(description))
	if description == "" && isMidnightSmartTheme(theme) && strings.Contains(theme, "用户近期搜索") {
		return planFromMidnightSmartTheme(theme), nil
	}
	text, err := s.complete(ctx, CompleteRequest{
		System: "You turn a playlist theme into search conditions for a video catalog. Reply with JSON only: " +
			`{"query": "short search text", "keywords": ["up to 8 related terms"], "genre": "", "year": 0, "area": "", "language": ""}. ` +
			"Leave a field empty (or 0) unless the theme clearly asks for it. Use the language of the theme.",
		Prompt: input,
		JSON:   true,
	})
	if err != nil {
		return plan{}, err
	}
	return parsePlan(text, input), nil
}

// describeImage renders the uploaded image through the vision model into a
// one-paragraph description (v11 describeImage()). A missing image is
// image_missing and an empty description is image_description_empty.
func (s *Service) describeImage(ctx context.Context, annexID int64) (string, error) {
	img, err := s.annex.ReadImage(ctx, annexID)
	if err != nil {
		return "", err
	}
	text, err := s.complete(ctx, CompleteRequest{
		Model:  s.config().VisionModel,
		System: "You describe images for a movie recommendation service.",
		Prompt: "Describe the mood, setting, era, colors and any genre cues of this image in one short paragraph, so it can be used to pick films.",
		Images: []string{"data:" + img.Mime + ";base64," + base64.StdEncoding.EncodeToString(img.Bytes)},
		JSON:   false,
	})
	if err != nil {
		return "", err
	}
	if text == "" {
		return "", ErrImageDescriptionEmpty
	}
	return truncateRunes(text, 1000), nil
}

// write asks the model to pick, order and justify up to count candidates, then
// intersects the returned ids with the candidate set (in-library only),
// de-duplicates and truncates (v11 write()). An empty intersection is
// generation_failed.
func (s *Service) write(ctx context.Context, theme string, candidates []Card, count int) (Result, error) {
	byID := make(map[int64]Card, len(candidates))
	lines := make([]string, 0, len(candidates))
	for _, c := range candidates {
		byID[c.ID] = c
		line := strconv.FormatInt(c.ID, 10) + " | " + c.Name
		if c.Actor != "" {
			line += " | " + truncateRunes(c.Actor, 60)
		}
		lines = append(lines, line)
	}

	text, err := s.complete(ctx, CompleteRequest{
		System: "You curate a playlist from a video catalog. Pick up to " + strconv.Itoa(count) +
			" titles from the candidate list that best fit the theme, best first. " +
			"Only use ids from the list. Reply with JSON only: {\"title\": \"playlist title\", \"items\": [{\"id\": 123, \"reason\": \"one sentence\"}]}. " +
			"Write the title and reasons in the language of the theme.",
		Prompt: "Theme: " + truncateRunes(theme, 1000) + "\nCandidates (id | title | cast):\n" + strings.Join(lines, "\n"),
		JSON:   true,
	})
	if err != nil {
		return Result{}, err
	}

	items := parseItems(text, byID, count)
	if len(items) == 0 {
		return Result{}, ErrGenerationFailed
	}

	title := parseTitle(text, theme)
	return Result{Title: title, Items: items}, nil
}

// complete performs one completion and trims the text (v11 complete()).
func (s *Service) complete(ctx context.Context, req CompleteRequest) (string, error) {
	text, err := s.completer.Complete(ctx, req)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(text), nil
}

// recentPlayExcludeIDs returns the recent-play exclusion list for the recall.
// It mirrors v11 recentPlayExcludeIds(): empty when userID <= 0 or typeIDs is
// empty; otherwise it delegates to ExcludeSource (which de-duplicates and caps
// at PlayExcludeMax).
func (s *Service) recentPlayExcludeIDs(ctx context.Context, userID int64, typeIDs []int64) ([]int64, error) {
	if userID <= 0 || len(typeIDs) == 0 {
		return nil, nil
	}
	return s.exclude.RecentPlayIDs(ctx, userID, typeIDs)
}

// parseItems parses the write completion's items list: ids must be in the
// candidate set and non-duplicated, truncated to count (v11 write()).
func parseItems(text string, byID map[int64]Card, count int) []Item {
	var raw map[string]any
	if err := json.Unmarshal([]byte(text), &raw); err != nil {
		raw = map[string]any{}
	}
	arr, ok := raw["items"].([]any)
	if !ok {
		return nil
	}

	seen := make(map[int64]bool, count)
	out := make([]Item, 0, count)
	for _, it := range arr {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		id := idFromAny(m["id"])
		if id <= 0 {
			continue
		}
		c, ok := byID[id]
		if !ok || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, Item{ID: c.ID, Name: c.Name, Actor: c.Actor, Reason: cleanAny(m["reason"], ReasonMax)})
		if len(out) >= count {
			break
		}
	}
	return out
}

// parseTitle parses the write completion's title, falling back to the theme
// (truncated) when empty (v11 write()).
func parseTitle(text, theme string) string {
	var raw map[string]any
	if err := json.Unmarshal([]byte(text), &raw); err != nil {
		raw = map[string]any{}
	}
	title := cleanAny(raw["title"], TitleMax)
	if title == "" {
		return truncateRunes(theme, TitleMax)
	}
	return title
}

// viewFromRow maps a join row to the public View (v11 view()).
func viewFromRow(row Row) View {
	v := View{
		ID:        row.TaskID,
		Status:    mapStatus(row.TaskStatus),
		Mode:      row.Mode,
		Theme:     row.Theme,
		Count:     max(0, row.ItemCount),
		TypeIDs:   parseTypeIDs(row.TypeIDs),
		CreatedAt: formatCreatedAt(row.CreatedAt),
	}
	if row.Stage != nil {
		st := *row.Stage
		v.Stage = &st
	}
	if row.CanceledAt != nil {
		v.Status = StatusCanceled
	}
	if row.CanceledAt == nil && row.TaskStatus == rawTaskFailed {
		// The provider's raw error may contain internals; only a coarse
		// classification is exposed (v11 view()).
		e := "generation_failed"
		if strings.Contains(row.TaskError, ReasonNoMatch) {
			e = ReasonNoMatch
		}
		v.Error = &e
	}
	if row.TaskStatus == rawTaskDone {
		if r, ok := parseResult(row.TaskResult); ok {
			v.Result = &r
		}
	}
	return v
}

// parseResult parses the ai_task.result JSON (v11 view()'s result decode).
func parseResult(result string) (ViewResult, bool) {
	if strings.TrimSpace(result) == "" {
		return ViewResult{}, false
	}
	var raw struct {
		Title string `json:"title"`
		Items []Item `json:"items"`
	}
	if err := json.Unmarshal([]byte(result), &raw); err != nil {
		return ViewResult{}, false
	}
	if raw.Items == nil {
		raw.Items = []Item{}
	}
	return ViewResult{Title: raw.Title, Items: raw.Items}, true
}

// noopQuota behaves as "quota disabled": Refund never refunds.
type noopQuota struct{}

func (noopQuota) Refund(context.Context, int64) (bool, error) { return false, nil }

// noopCompleter returns empty text.
type noopCompleter struct{}

func (noopCompleter) Complete(context.Context, CompleteRequest) (string, error) { return "", nil }

// noopRecaller returns an empty result.
type noopRecaller struct{}

func (noopRecaller) Recall(context.Context, RecallRequest) (RecallResult, error) {
	return RecallResult{}, nil
}

// noopExclude returns no exclusions.
type noopExclude struct{}

func (noopExclude) RecentPlayIDs(context.Context, int64, []int64) ([]int64, error) { return nil, nil }

// noopAnnex reports image_missing (no annex store wired).
type noopAnnex struct{}

func (noopAnnex) ReadImage(context.Context, int64) (ImageFile, error) {
	return ImageFile{}, ErrImageMissing
}
