package meiliadmin

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/meilisync"
)

// SampleQueryFallback is the last-resort selfcheck sample word (v11
// MeiliAdminService::SAMPLE_QUERY_FALLBACK).
const SampleQueryFallback = "测试"

// SetupFilterTestQuery is the setup filter-search试跑 word (v11
// MeiliAdminService::SETUP_FILTER_TEST_QUERY).
const SetupFilterTestQuery = "软件"

// SetupWaitSeconds is the default settings-task wait (v11 SETUP_WAIT_SECONDS).
const SetupWaitSeconds = 30

// Config is the `meili` scope snapshot the admin service needs beyond the
// naming/transport concerns (v11 ConfigService::get('meili')): the enabled
// switch and the echo-able transport fields for the selfcheck cfg summary.
type Config struct {
	Enabled   bool
	Scheme    string
	Host      string
	Port      int
	Timeout   int // seconds
	SSLVerify bool
}

// ConfigProvider returns the meili config snapshot. It must be cheap and must
// not panic.
type ConfigProvider func() Config

// HotWords returns the configured hot words (legacy.search_hot) so selfcheck
// can pick the first as its sample query (v11 SearchService::configHotWords).
type HotWords func(ctx context.Context) []string

// Logger is the minimal logging boundary (v11 Log::record(..., 'error')).
type Logger interface {
	Errorf(format string, args ...any)
}

// nopLogger is the nil-logger fallback.
type nopLogger struct{}

func (nopLogger) Errorf(string, ...any) {}

// Health is the status/selfcheck connectivity probe result.
type Health struct {
	OK      bool
	Message string
}

// SettingsCheck is the verifySettings outcome (v11 MeiliAdminService::
// verifySettings): which required searchable/filterable attributes are missing.
type SettingsCheck struct {
	OK                bool
	MissingFilterable []string
	MissingSearchable []string
}

// StatusResult is the status endpoint body (v11 MeiliAdminService::status).
type StatusResult struct {
	Enabled          bool
	IndexUID         string
	Health           Health
	Stats            *Stats
	OrphanIndexCount *int
	Reindexing       bool
	SettingsCheck    *SettingsCheck
	APIKey           KeyInfo
}

// SelfcheckCfg is the selfcheck configuration summary (v11
// MeiliAdminService::selfcheck's cfg).
type SelfcheckCfg struct {
	Enabled      bool
	Scheme       string
	Host         string
	Port         int
	IndexUID     string
	Timeout      int
	SSLVerify    bool
	APIKeySource string
}

// IndexStats is the selfcheck index-stats probe.
type IndexStats struct {
	OK                bool
	NumberOfDocuments int
	IsIndexing        bool
	Error             string
}

// ChineseVariants is the selfcheck fixed-sample simplified/traditional pair
// (v11 `ChineseVariants::s2t('软件')` / `ChineseVariants::t2s('軟件')`).
type ChineseVariants struct {
	SampleS2T string
	SampleT2S string
}

// SearchCheck is one selfcheck/setup search试跑 outcome.
type SearchCheck struct {
	OK                 bool
	Filter             string
	EstimatedTotalHits int
	Hits               []SearchHit
	Error              string
}

// SelfcheckResult is the selfcheck endpoint body (v11 MeiliAdminService::selfcheck).
type SelfcheckResult struct {
	Cfg             SelfcheckCfg
	Health          Health
	SettingsCheck   *SettingsCheck
	IndexStats      IndexStats
	ChineseVariants ChineseVariants
	SampleQuery     string
	SampleSearch    SearchCheck
	FilteredSearch  SearchCheck
}

// SetupStep is one setup step's outcome (v11 MeiliAdminService::setup's steps).
type SetupStep struct {
	Name string
	OK   bool
	// ensure_index
	Created bool
	// update_settings
	TaskUID int
	// wait_task
	Status string
	// verify_settings
	MissingFilterable []string
	MissingSearchable []string
	// filter_search_test / error steps
	Filter             string
	EstimatedTotalHits int
	Hits               []SearchHit
	Error              string
}

// SetupResult is the setup endpoint body (v11 MeiliAdminService::setup).
type SetupResult struct {
	OK      bool
	Message string
	Steps   []SetupStep
}

// ClearResult is the clear endpoint body (v11 MeiliAdminService::clear).
type ClearResult struct {
	IndexUID string
	Cleared  bool
}

// Service is the Meili backend-ops orchestrator (v11 MeiliAdminService). It
// owns no state that must outlive a request beyond the injected dependencies.
type Service struct {
	naming   *meilisync.MeiliIndexNaming
	client   Client
	reindex  *ReindexService
	orphan   *OrphanIndexService
	lock     *MeiliOperationLock
	config   ConfigProvider
	settings meilisync.MeiliIndexSettings
	variants meilisync.VariantsFunc
	hotWords HotWords
	logger   Logger

	now   func() time.Time
	sleep func(time.Duration)
}

// Deps holds the Service dependencies.
type Deps struct {
	Naming  *meilisync.MeiliIndexNaming
	Client  Client
	Reindex *ReindexService
	Orphan  *OrphanIndexService
	Lock    *MeiliOperationLock
	Config  ConfigProvider
	// HotWords supplies the selfcheck sample-word fallback chain (first hot word
	// → SampleQueryFallback). nil → always the fallback.
	HotWords HotWords
	// Variants supplies the selfcheck simplified/traditional sample pair. nil →
	// empty variants.
	Variants meilisync.VariantsFunc
	Logger   Logger
}

// Option customizes a Service (clock/sleep overrides for tests).
type Option func(*Service)

// WithClock overrides the wall clock (setup wait-task deadline). Tests use it
// for deterministic timeout.
func WithClock(now func() time.Time) Option {
	return func(s *Service) { s.now = now }
}

// WithSleep overrides the sleep between wait-task polls (tests).
func WithSleep(sleep func(time.Duration)) Option {
	return func(s *Service) { s.sleep = sleep }
}

// New returns a Service. Nil dependencies fail safely: a nil config means
// "disabled" (setup/selfcheck short-circuit), a nil hot-words/logger fall back
// to no-op, and a nil lock makes reindex/clear return the 409 contention code
// on every call (fail-closed, never a false "already ran").
func New(d Deps, opts ...Option) *Service {
	s := &Service{
		naming:   d.Naming,
		client:   d.Client,
		reindex:  d.Reindex,
		orphan:   d.Orphan,
		lock:     d.Lock,
		config:   d.Config,
		variants: d.Variants,
		hotWords: d.HotWords,
		logger:   d.Logger,
		now:      time.Now,
		sleep:    time.Sleep,
	}
	for _, o := range opts {
		o(s)
	}
	if s.config == nil {
		s.config = func() Config { return Config{} }
	}
	if s.logger == nil {
		s.logger = nopLogger{}
	}
	if s.lock == nil {
		// Fail-closed: without a lock the destructive reindex/clear must never
		// run, so a nil lock presents as permanently contended (→ 409), never as
		// "lock acquired, run anyway".
		s.lock = NewLock(contendedLockStore{})
	}
	return s
}

// contendedLockStore is the nil-lock fallback: SetNX never acquires, so every
// reindex/clear fails closed with ErrMeiliOperationInProgress instead of
// running a destructive clear+rebuild without cross-process mutual exclusion.
type contendedLockStore struct{}

func (contendedLockStore) SetNX(context.Context, string, string, time.Duration) (bool, error) {
	return false, nil
}
func (contendedLockStore) CompareAndDelete(context.Context, string, string) (bool, error) {
	return false, nil
}
func (contendedLockStore) Exists(context.Context, string) (bool, error) {
	return false, nil
}

// Status returns the connectivity/status summary (v11 MeiliAdminService::status).
// It is a self-check, so an unreachable Meili is reflected in health.ok=false
// (and null stats/settings/orphan-count) rather than an error; only a Valkey
// failure reading the lock's reindexing flag surfaces an error.
func (s *Service) Status(ctx context.Context) (StatusResult, error) {
	uid := s.naming.ContentIndexUid()

	health := Health{OK: true}
	if err := s.client.Version(ctx); err != nil {
		health = Health{OK: false, Message: err.Error()}
	}

	var stats *Stats
	if health.OK {
		if st, err := s.client.Stats(ctx, uid); err == nil {
			stats = &st
		}
	}

	var orphanCount *int
	if health.OK {
		if n, err := s.orphan.CountOrphans(ctx); err == nil {
			orphanCount = &n
		}
	}

	var settingsCheck *SettingsCheck
	if health.OK {
		if settings, err := s.client.GetSettings(ctx, uid); err == nil {
			sc := s.verifySettings(settings)
			settingsCheck = &sc
		}
	}

	reindexing, err := s.lock.IsLocked(ctx)
	if err != nil {
		return StatusResult{}, err
	}

	return StatusResult{
		Enabled:          s.config().Enabled,
		IndexUID:         uid,
		Health:           health,
		Stats:            stats,
		OrphanIndexCount: orphanCount,
		Reindexing:       reindexing,
		SettingsCheck:    settingsCheck,
		APIKey:           s.client.KeyInfo(),
	}, nil
}

// Selfcheck runs the read-only self-check (v11 MeiliAdminService::selfcheck):
// config summary, connectivity, settings read-back, index stats, a fixed
// simplified/traditional sample pair, and two sample searches (raw + published
// filter). It never modifies the index and never returns an error — failures
// are in-band diagnostic fields.
func (s *Service) Selfcheck(ctx context.Context, wd string) SelfcheckResult {
	cfg := s.config()
	uid := s.naming.ContentIndexUid()
	sample := strings.TrimSpace(wd)
	if sample == "" {
		if words := s.firstHotWord(ctx); words != "" {
			sample = words
		} else {
			sample = SampleQueryFallback
		}
	}
	filter := fmt.Sprintf("mid = %d AND status = 1", meilisync.MidVod)

	result := SelfcheckResult{
		Cfg: SelfcheckCfg{
			Enabled:      cfg.Enabled,
			Scheme:       cfg.Scheme,
			Host:         cfg.Host,
			Port:         cfg.Port,
			IndexUID:     uid,
			Timeout:      cfg.Timeout,
			SSLVerify:    cfg.SSLVerify,
			APIKeySource: s.client.KeyInfo().Source,
		},
		Health: Health{OK: false, Message: "disabled"},
		IndexStats: IndexStats{
			Error: "",
		},
		ChineseVariants: ChineseVariants{
			SampleS2T: s.variantOf("软件", false),
			SampleT2S: s.variantOf("軟件", true),
		},
		SampleQuery:    sample,
		SampleSearch:   SearchCheck{},
		FilteredSearch: SearchCheck{Filter: filter},
	}

	if !cfg.Enabled {
		return result
	}

	if err := s.client.Version(ctx); err != nil {
		result.Health = Health{OK: false, Message: err.Error()}
	} else {
		result.Health = Health{OK: true}
	}

	if settings, err := s.client.GetSettings(ctx, uid); err == nil {
		sc := s.verifySettings(settings)
		result.SettingsCheck = &sc
	}

	if st, err := s.client.Stats(ctx, uid); err == nil {
		result.IndexStats = IndexStats{OK: true, NumberOfDocuments: st.NumberOfDocuments, IsIndexing: st.IsIndexing}
	} else {
		result.IndexStats.Error = err.Error()
	}

	result.SampleSearch = s.trySearch(ctx, uid, SearchParams{Q: sample, Limit: 5})
	result.FilteredSearch = s.trySearch(ctx, uid, SearchParams{Q: sample, Filter: filter, Limit: 5})
	result.FilteredSearch.Filter = filter

	return result
}

// Setup bootstraps the index (v11 MeiliAdminService::setup): ensure index →
// push settings → wait task → read back settings → verify → filter-search试跑,
// returning each step's outcome. It never deletes, clears or ingests documents,
// and never returns an error — a failure stops at that step with ok=false.
func (s *Service) Setup(ctx context.Context) SetupResult {
	if !s.config().Enabled {
		return SetupResult{OK: false, Message: "disabled", Steps: []SetupStep{}}
	}

	uid := s.naming.ContentIndexUid()
	var steps []SetupStep

	// ensure_index
	exists, err := s.client.IndexExists(ctx, uid)
	if err != nil {
		steps = append(steps, SetupStep{Name: "ensure_index", OK: false, Error: err.Error()})
		return SetupResult{OK: false, Message: "ensure index failed", Steps: steps}
	}
	if !exists {
		if err := s.client.EnsureIndex(ctx, uid, "id"); err != nil {
			steps = append(steps, SetupStep{Name: "ensure_index", OK: false, Error: err.Error()})
			return SetupResult{OK: false, Message: "ensure index failed", Steps: steps}
		}
	}
	steps = append(steps, SetupStep{Name: "ensure_index", OK: true, Created: !exists})

	// update_settings
	taskUID, err := s.client.UpdateSettings(ctx, uid, s.settings.ToArray())
	if err != nil {
		steps = append(steps, SetupStep{Name: "update_settings", OK: false, Error: err.Error()})
		return SetupResult{OK: false, Message: "update settings failed", Steps: steps}
	}
	steps = append(steps, SetupStep{Name: "update_settings", OK: true, TaskUID: taskUID})

	// wait_task
	waitStep := s.waitForTask(ctx, taskUID, SetupWaitSeconds)
	steps = append(steps, waitStep)
	if !waitStep.OK {
		return SetupResult{OK: false, Message: "settings task failed or timeout", Steps: steps}
	}

	// get_settings
	settings, err := s.client.GetSettings(ctx, uid)
	if err != nil {
		steps = append(steps, SetupStep{Name: "get_settings", OK: false, Error: err.Error()})
		return SetupResult{OK: false, Message: "get settings failed", Steps: steps}
	}
	steps = append(steps, SetupStep{Name: "get_settings", OK: true})

	// verify_settings
	vc := s.verifySettings(settings)
	steps = append(steps, SetupStep{
		Name:              "verify_settings",
		OK:                vc.OK,
		MissingFilterable: vc.MissingFilterable,
		MissingSearchable: vc.MissingSearchable,
	})
	if !vc.OK {
		return SetupResult{OK: false, Message: "settings verification failed", Steps: steps}
	}

	// filter_search_test
	filter := fmt.Sprintf("mid = %d AND status = 1", meilisync.MidVod)
	tc := s.trySearch(ctx, uid, SearchParams{Q: SetupFilterTestQuery, Filter: filter, Limit: 1})
	tc.Filter = filter
	steps = append(steps, SetupStep{
		Name:               "filter_search_test",
		OK:                 tc.OK,
		Filter:             tc.Filter,
		EstimatedTotalHits: tc.EstimatedTotalHits,
		Hits:               tc.Hits,
		Error:              tc.Error,
	})

	return SetupResult{OK: true, Message: "ok", Steps: steps}
}

// Reindex acquires the operation lock and runs the full reindex (v11
// MeiliAdminService::reindex). A contended lock maps to
// ErrMeiliOperationInProgress (409); any failure during the run maps to
// ErrMeiliUnreachable (503, unified message, host never leaked). The lock is
// always released, best-effort.
func (s *Service) Reindex(ctx context.Context, batchSize int) (ReindexResult, error) {
	token, err := s.lock.Acquire(ctx)
	if err != nil {
		return ReindexResult{}, err
	}
	if token == "" {
		return ReindexResult{}, ErrMeiliOperationInProgress
	}
	defer s.release(ctx, token)

	result, err := s.reindex.Run(ctx, batchSize)
	if err != nil {
		s.logger.Errorf("后台触发全量重建初始化索引失败：%v", err)
		return ReindexResult{}, withCause(ErrMeiliUnreachable, err)
	}
	return result, nil
}

// Clear acquires the operation lock and deletes all documents in the active
// index (v11 MeiliAdminService::clear). Failure mapping is the same as Reindex.
func (s *Service) Clear(ctx context.Context) (ClearResult, error) {
	token, err := s.lock.Acquire(ctx)
	if err != nil {
		return ClearResult{}, err
	}
	if token == "" {
		return ClearResult{}, ErrMeiliOperationInProgress
	}
	defer s.release(ctx, token)

	uid := s.naming.ContentIndexUid()
	if err := s.client.DeleteAllDocuments(ctx, uid); err != nil {
		s.logger.Errorf("后台清空索引失败：%v", err)
		return ClearResult{}, withCause(ErrMeiliUnreachable, err)
	}
	return ClearResult{IndexUID: uid, Cleared: true}, nil
}

// ListOrphanIndexes lists the orphan indices (v11 MeiliAdminService::
// listOrphanIndexes). A Meili failure maps to ErrMeiliUnreachable (503).
func (s *Service) ListOrphanIndexes(ctx context.Context) ([]Index, error) {
	orphans, err := s.orphan.ListOrphans(ctx)
	if err != nil {
		s.logger.Errorf("列出孤儿索引失败：%v", err)
		return nil, withCause(ErrMeiliUnreachable, err)
	}
	return orphans, nil
}

// DeleteOrphanIndexes deletes the given orphan uids (v11 MeiliAdminService::
// deleteOrphanIndexes). A Meili failure maps to ErrMeiliUnreachable (503).
func (s *Service) DeleteOrphanIndexes(ctx context.Context, uids []string) (DeleteOrphansResult, error) {
	result, err := s.orphan.DeleteOrphans(ctx, uids)
	if err != nil {
		s.logger.Errorf("清理孤儿索引失败：%v", err)
		return DeleteOrphansResult{}, withCause(ErrMeiliUnreachable, err)
	}
	return result, nil
}

// release releases the lock best-effort; a release failure is logged but must
// never mask the operation's result.
func (s *Service) release(ctx context.Context, token string) {
	if _, err := s.lock.Release(ctx, token); err != nil {
		s.logger.Errorf("Meili 操作锁释放失败：%v", err)
	}
}

// verifySettings compares the read-back settings against the v11-declared
// searchable/filterable attribute lists (v11 MeiliAdminService::verifySettings).
// searchableAttributes == ["*"] means "all fields searchable" (no missing).
func (s *Service) verifySettings(settings Settings) SettingsCheck {
	filterable := settings.FilterableAttributes
	searchable := settings.SearchableAttributes

	var missingSearchable []string
	if !containsString(searchable, "*") {
		missingSearchable = diffStrings(s.settings.SearchableAttributes(), searchable)
	}
	missingFilterable := diffStrings(s.settings.FilterableAttributes(), filterable)

	return SettingsCheck{
		OK:                len(missingFilterable) == 0 && len(missingSearchable) == 0,
		MissingFilterable: missingFilterable,
		MissingSearchable: missingSearchable,
	}
}

// waitForTask polls a task to succeeded/failed/canceled or timeout (v11
// MeiliAdminService::waitForTask). taskUID <= 0 is skipped.
func (s *Service) waitForTask(ctx context.Context, taskUID, maxWaitSeconds int) SetupStep {
	if taskUID <= 0 {
		return SetupStep{Name: "wait_task", OK: true, Status: "skipped"}
	}
	deadline := s.now().Add(time.Duration(maxWaitSeconds) * time.Second)
	for s.now().Before(deadline) {
		status, err := s.client.GetTask(ctx, taskUID)
		if err != nil {
			return SetupStep{Name: "wait_task", OK: false, Status: "error"}
		}
		switch status {
		case "succeeded":
			return SetupStep{Name: "wait_task", OK: true, Status: status}
		case "failed", "canceled":
			return SetupStep{Name: "wait_task", OK: false, Status: status}
		}
		s.sleep(200 * time.Millisecond)
	}
	return SetupStep{Name: "wait_task", OK: false, Status: "timeout"}
}

// trySearch runs one selfcheck/setup search and folds failures into the result
// (v11 MeiliAdminService::trySearch).
func (s *Service) trySearch(ctx context.Context, uid string, params SearchParams) SearchCheck {
	res, err := s.client.Search(ctx, uid, params)
	if err != nil {
		return SearchCheck{OK: false, Hits: []SearchHit{}, Error: err.Error()}
	}
	return SearchCheck{OK: true, EstimatedTotalHits: res.EstimatedTotalHits, Hits: res.Hits}
}

// firstHotWord returns the first configured hot word, or "" when none/nil.
func (s *Service) firstHotWord(ctx context.Context) string {
	if s.hotWords == nil {
		return ""
	}
	words := s.hotWords(ctx)
	if len(words) == 0 {
		return ""
	}
	return strings.TrimSpace(words[0])
}

// variantOf applies the variants func (simplified/traditional), or "" when not
// wired.
func (s *Service) variantOf(text string, toSimplified bool) string {
	if s.variants == nil {
		return ""
	}
	return s.variants(text, toSimplified)
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// diffStrings returns the elements of want that are not in have, preserving
// want's order (v11 array_diff($want, $have)).
func diffStrings(want, have []string) []string {
	haveSet := make(map[string]struct{}, len(have))
	for _, v := range have {
		haveSet[v] = struct{}{}
	}
	out := make([]string, 0, len(want))
	for _, v := range want {
		if _, ok := haveSet[v]; !ok {
			out = append(out, v)
		}
	}
	return out
}
