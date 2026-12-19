package extsync

import (
	"context"
	"errors"
	"testing"
	"time"
)

// fakeProvider is an in-memory Provider that counts fetch calls and returns a
// programmed result or error.
type fakeProvider struct {
	code       string
	label      string
	items      []Item
	err        error
	fetchCalls int
}

func (f *fakeProvider) Code() string  { return f.code }
func (f *fakeProvider) Label() string { return f.label }
func (f *fakeProvider) FetchRecent(_ context.Context, _ FetchOptions) ([]Item, error) {
	f.fetchCalls++
	if f.err != nil {
		return nil, f.err
	}
	return f.items, nil
}

func fixedClockNow(y, mo, d, h, mi, s int) func() time.Time {
	return func() time.Time { return time.Date(y, time.Month(mo), d, h, mi, s, 0, time.UTC) }
}

func testItems(n int) []Item {
	out := make([]Item, n)
	for i := range out {
		k := string(rune('a' + i))
		out[i] = Item{Key: k, URL: "https://example.com/" + k}
	}
	return out
}

func logForCode(logs []LogRow, code string) *LogRow {
	for i := range logs {
		if logs[i].ProviderCode == code {
			return &logs[i]
		}
	}
	return nil
}

func TestRunDueJobsNoDueJobs(t *testing.T) {
	registry := NewMemoryRegistry()
	repo := NewMemoryRepository()
	repo.Now = fixedClockNow(2026, 1, 2, 3, 4, 5)
	r := New(registry, repo, 600)

	res, err := r.RunDueJobs(context.Background(), "")
	if err != nil {
		t.Fatalf("RunDueJobs() error = %v, want nil", err)
	}
	if res.Total != 0 || res.Success != 0 || res.Msg != "no due jobs" {
		t.Fatalf("RunDueJobs() = %+v, want {0 0 no due jobs}", res)
	}
	if len(repo.Logs()) != 0 {
		t.Fatalf("logs = %d, want 0", len(repo.Logs()))
	}
}

func TestRunDueJobsOccupiedCodeNoOutbound(t *testing.T) {
	registry := NewMemoryRegistry()
	tmdb := &fakeProvider{code: "tmdb", label: "TMDB"}
	registry.Add(tmdb, map[string]any{"base_url": "https://api.tmdb.org"})

	repo := NewMemoryRepository()
	repo.Now = fixedClockNow(2026, 1, 2, 3, 4, 5)
	// The code is already taken by an 8E resource station (type api), and a
	// federation job for it already exists and is due.
	repo.SeedProvider("tmdb", "TMDB 8E 站", "api", true)
	repo.SeedSyncJob("tmdb", 300, 0)

	r := New(registry, repo, 600)
	res, err := r.RunDueJobs(context.Background(), "")
	if err != nil {
		t.Fatalf("RunDueJobs() error = %v, want nil", err)
	}
	if res.Total != 1 || res.Success != 0 || res.Msg != "ok" {
		t.Fatalf("RunDueJobs() = %+v, want {1 0 ok}", res)
	}
	if tmdb.fetchCalls != 0 {
		t.Fatalf("fetchCalls = %d, want 0 (occupied code must not go outbound)", tmdb.fetchCalls)
	}
	if repo.ItemCount("tmdb") != 0 {
		t.Fatalf("items = %d, want 0 (occupied code must not write items)", repo.ItemCount("tmdb"))
	}
	if job := repo.JobByCode("tmdb"); job == nil || job.Retry != 1 {
		t.Fatalf("retry = %v, want 1", job)
	}
	log := logForCode(repo.Logs(), "tmdb")
	if log == nil || log.OK || log.Msg != "provider code in use" {
		t.Fatalf("log = %+v, want ok=false msg=%q", log, "provider code in use")
	}
	// The 8E row must not be overwritten.
	if got := repo.ProviderType("tmdb"); got != "api" {
		t.Fatalf("provider type = %q, want api (8E row must be left untouched)", got)
	}
}

func TestRunDueJobsProviderNotEnabled(t *testing.T) {
	registry := NewMemoryRegistry()
	repo := NewMemoryRepository()
	repo.Now = fixedClockNow(2026, 1, 2, 3, 4, 5)
	// A federation job exists for a code that is not in the enabled registry.
	repo.SeedSyncJob("imdb", 300, 2)

	r := New(registry, repo, 600)
	res, err := r.RunDueJobs(context.Background(), "")
	if err != nil {
		t.Fatalf("RunDueJobs() error = %v, want nil", err)
	}
	if res.Total != 1 || res.Success != 0 || res.Msg != "ok" {
		t.Fatalf("RunDueJobs() = %+v, want {1 0 ok}", res)
	}
	if job := repo.JobByCode("imdb"); job == nil || job.Retry != 3 {
		t.Fatalf("retry = %v, want 3 (retry+1)", job)
	}
	log := logForCode(repo.Logs(), "imdb")
	if log == nil || log.OK || log.Msg != "provider not enabled" {
		t.Fatalf("log = %+v, want ok=false msg=%q", log, "provider not enabled")
	}
}

func TestRunDueJobsFetchErrorDoesNotInterruptOthers(t *testing.T) {
	registry := NewMemoryRegistry()
	tmdb := &fakeProvider{code: "tmdb", label: "TMDB", err: errors.New("upstream timeout")}
	douban := &fakeProvider{code: "douban", label: "豆瓣", items: testItems(2)}
	registry.Add(tmdb, nil)
	registry.Add(douban, nil)

	repo := NewMemoryRepository()
	repo.Now = fixedClockNow(2026, 1, 2, 3, 4, 5)
	repo.SeedSyncJob("tmdb", 300, 0)
	repo.SeedSyncJob("douban", 300, 0)

	r := New(registry, repo, 600)
	res, err := r.RunDueJobs(context.Background(), "")
	if err != nil {
		t.Fatalf("RunDueJobs() error = %v, want nil", err)
	}
	if res.Total != 2 || res.Success != 1 || res.Msg != "ok" {
		t.Fatalf("RunDueJobs() = %+v, want {2 1 ok}", res)
	}

	if job := repo.JobByCode("tmdb"); job == nil || job.Retry != 1 {
		t.Fatalf("tmdb retry = %v, want 1", job)
	}
	if log := logForCode(repo.Logs(), "tmdb"); log == nil || log.OK || log.Msg != "upstream timeout" {
		t.Fatalf("tmdb log = %+v, want ok=false msg=%q", log, "upstream timeout")
	}

	if job := repo.JobByCode("douban"); job == nil || job.Retry != 0 {
		t.Fatalf("douban retry = %v, want 0", job)
	}
	if log := logForCode(repo.Logs(), "douban"); log == nil || !log.OK || log.Msg != "sync ok" || log.Total != 2 || log.Success != 2 {
		t.Fatalf("douban log = %+v, want ok=true msg=sync ok total=2 success=2", log)
	}
	if repo.ItemCount("douban") != 2 {
		t.Fatalf("douban items = %d, want 2", repo.ItemCount("douban"))
	}
}

func TestRunDueJobsReplayNoIncrement(t *testing.T) {
	registry := NewMemoryRegistry()
	douban := &fakeProvider{code: "douban", label: "豆瓣", items: testItems(1)}
	registry.Add(douban, map[string]any{"recent_url": "https://douban.example/recent"})

	repo := NewMemoryRepository()
	repo.Now = fixedClockNow(2026, 1, 2, 3, 4, 5)
	r := New(registry, repo, 600)

	first, err := r.RunDueJobs(context.Background(), "")
	if err != nil {
		t.Fatalf("first RunDueJobs() error = %v, want nil", err)
	}
	if first.Total != 1 || first.Success != 1 || first.Msg != "ok" {
		t.Fatalf("first RunDueJobs() = %+v, want {1 1 ok}", first)
	}
	itemsAfterFirst := repo.ItemCount("douban")
	logsAfterFirst := len(repo.Logs())

	second, err := r.RunDueJobs(context.Background(), "")
	if err != nil {
		t.Fatalf("second RunDueJobs() error = %v, want nil", err)
	}
	if second.Total != 0 || second.Success != 0 || second.Msg != "no due jobs" {
		t.Fatalf("second RunDueJobs() = %+v, want {0 0 no due jobs}", second)
	}
	if repo.ItemCount("douban") != itemsAfterFirst {
		t.Fatalf("items = %d, want %d (replay must not increment)", repo.ItemCount("douban"), itemsAfterFirst)
	}
	if len(repo.Logs()) != logsAfterFirst {
		t.Fatalf("logs = %d, want %d (replay must not add logs)", len(repo.Logs()), logsAfterFirst)
	}
	if douban.fetchCalls != 1 {
		t.Fatalf("fetchCalls = %d, want 1 (replay must not re-fetch)", douban.fetchCalls)
	}
}

func TestRunDueJobsIntervalClamp(t *testing.T) {
	registry := NewMemoryRegistry()
	douban := &fakeProvider{code: "douban", label: "豆瓣", items: testItems(1)}
	registry.Add(douban, nil)
	repo := NewMemoryRepository()
	repo.Now = fixedClockNow(2026, 1, 2, 3, 4, 5)

	r := New(registry, repo, 60) // below MinIntervalSec
	if _, err := r.RunDueJobs(context.Background(), ""); err != nil {
		t.Fatalf("RunDueJobs() error = %v, want nil", err)
	}
	if job := repo.JobByCode("douban"); job == nil || job.IntervalSec != 300 {
		t.Fatalf("interval_sec = %v, want 300 (clamped)", job)
	}

	repo2 := NewMemoryRepository()
	repo2.Now = fixedClockNow(2026, 1, 2, 3, 4, 5)
	registry2 := NewMemoryRegistry()
	registry2.Add(&fakeProvider{code: "douban", label: "豆瓣", items: testItems(1)}, nil)
	r2 := New(registry2, repo2, 900)
	if _, err := r2.RunDueJobs(context.Background(), ""); err != nil {
		t.Fatalf("RunDueJobs() error = %v, want nil", err)
	}
	if job := repo2.JobByCode("douban"); job == nil || job.IntervalSec != 900 {
		t.Fatalf("interval_sec = %v, want 900", job)
	}
}

func TestRunDueJobsProviderCodeFilter(t *testing.T) {
	registry := NewMemoryRegistry()
	tmdb := &fakeProvider{code: "tmdb", label: "TMDB", items: testItems(1)}
	douban := &fakeProvider{code: "douban", label: "豆瓣", items: testItems(1)}
	registry.Add(tmdb, nil)
	registry.Add(douban, nil)

	repo := NewMemoryRepository()
	repo.Now = fixedClockNow(2026, 1, 2, 3, 4, 5)
	repo.SeedSyncJob("tmdb", 300, 0)
	repo.SeedSyncJob("douban", 300, 0)

	r := New(registry, repo, 600)
	res, err := r.RunDueJobs(context.Background(), "tmdb")
	if err != nil {
		t.Fatalf("RunDueJobs() error = %v, want nil", err)
	}
	if res.Total != 1 || res.Success != 1 {
		t.Fatalf("RunDueJobs() = %+v, want {1 1 ok}", res)
	}
	if tmdb.fetchCalls != 1 {
		t.Fatalf("tmdb fetchCalls = %d, want 1", tmdb.fetchCalls)
	}
	if douban.fetchCalls != 0 {
		t.Fatalf("douban fetchCalls = %d, want 0 (filtered out)", douban.fetchCalls)
	}
	if job := repo.JobByCode("douban"); job == nil || job.Retry != 0 {
		t.Fatalf("douban retry = %v, want 0 (not processed)", job)
	}
	if logForCode(repo.Logs(), "douban") != nil {
		t.Fatal("douban must not have a log (filtered out)")
	}
}

func TestMemoryRepositorySaveItemsSkipsInvalid(t *testing.T) {
	repo := NewMemoryRepository()
	repo.Now = fixedClockNow(2026, 1, 2, 3, 4, 5)
	saved, err := repo.SaveItems(context.Background(), "tmdb", []Item{
		{Key: "k1", URL: "https://example.com/1"}, // valid
		{Key: "", URL: "https://example.com/2"},   // no key -> skip
		{Key: "k3", URL: "javascript:alert(1)"},   // non-http -> skip
		{Key: "k4", URL: "example.com/4"},         // no scheme -> skip
	})
	if err != nil {
		t.Fatalf("SaveItems() error = %v, want nil", err)
	}
	if saved != 1 {
		t.Fatalf("SaveItems() = %d, want 1", saved)
	}
	if repo.ItemCount("tmdb") != 1 {
		t.Fatalf("ItemCount = %d, want 1", repo.ItemCount("tmdb"))
	}
}

func TestMemoryRepositoryUpdateJobScheduleClampsRetry(t *testing.T) {
	repo := NewMemoryRepository()
	repo.Now = fixedClockNow(2026, 1, 2, 3, 4, 5)
	id := repo.SeedSyncJob("tmdb", 300, 255)
	if err := repo.UpdateJobSchedule(context.Background(), id, 300, 256); err != nil {
		t.Fatalf("UpdateJobSchedule() error = %v, want nil", err)
	}
	if job := repo.JobByCode("tmdb"); job == nil || job.Retry != 255 {
		t.Fatalf("retry = %v, want 255 (clamped)", job)
	}
	if err := repo.UpdateJobSchedule(context.Background(), id, 300, -5); err != nil {
		t.Fatalf("UpdateJobSchedule() error = %v, want nil", err)
	}
	if job := repo.JobByCode("tmdb"); job == nil || job.Retry != 0 {
		t.Fatalf("retry = %v, want 0 (clamped)", job)
	}
}
