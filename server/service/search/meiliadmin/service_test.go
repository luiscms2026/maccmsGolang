package meiliadmin

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/meilisync"
)

func vodRow(id int, name string) meilisync.Row {
	return meilisync.Row{"id": id, "name": name, "status": 1, "recycled_at": nil}
}

// ——— Status ———

func TestStatusReachable(t *testing.T) {
	client := &fakeClient{
		statsRes:    Stats{NumberOfDocuments: 7, IsIndexing: false},
		settingsRes: fullSettings(),
		indexes:     []Index{},
		keyInfo:     KeyInfo{Source: "config", Tail: "123456"},
	}
	src := newFakeSource()
	svc := newTestService(t, client, src)

	res, err := svc.Status(context.Background())
	if err != nil {
		t.Fatalf("Status error = %v, want nil", err)
	}
	if !res.Enabled {
		t.Fatalf("Enabled = false, want true")
	}
	if res.IndexUID != "content_zh-hans" {
		t.Fatalf("IndexUID = %q, want content_zh-hans", res.IndexUID)
	}
	if !res.Health.OK {
		t.Fatalf("Health.OK = false, want true")
	}
	if res.Stats == nil || res.Stats.NumberOfDocuments != 7 {
		t.Fatalf("Stats = %+v, want numberOfDocuments 7", res.Stats)
	}
	if res.OrphanIndexCount == nil || *res.OrphanIndexCount != 0 {
		t.Fatalf("OrphanIndexCount = %v, want 0", res.OrphanIndexCount)
	}
	if res.Reindexing {
		t.Fatalf("Reindexing = true, want false")
	}
	if res.SettingsCheck == nil || !res.SettingsCheck.OK {
		t.Fatalf("SettingsCheck = %+v, want ok", res.SettingsCheck)
	}
	if res.APIKey != (KeyInfo{Source: "config", Tail: "123456"}) {
		t.Fatalf("APIKey = %+v", res.APIKey)
	}
}

func TestStatusUnreachableIsSelfCheckNotError(t *testing.T) {
	client := &fakeClient{versionErr: errors.New("dial tcp 10.0.0.5:7700: connection refused")}
	src := newFakeSource()
	svc := newTestService(t, client, src)

	res, err := svc.Status(context.Background())
	if err != nil {
		t.Fatalf("Status error = %v, want nil (self-check reflects health.ok=false)", err)
	}
	if res.Health.OK {
		t.Fatalf("Health.OK = true, want false")
	}
	if res.Stats != nil {
		t.Fatalf("Stats = %+v, want nil (connectivity failed)", res.Stats)
	}
	if res.SettingsCheck != nil {
		t.Fatalf("SettingsCheck = %+v, want nil", res.SettingsCheck)
	}
	if res.OrphanIndexCount != nil {
		t.Fatalf("OrphanIndexCount = %v, want nil", res.OrphanIndexCount)
	}
	// The health.message is admin diagnostics (200 self-check), which may carry
	// the raw transport text — but the 503 error path must not.
	if !strings.Contains(res.Health.Message, "connection refused") {
		t.Fatalf("Health.Message = %q, want the raw diagnostic", res.Health.Message)
	}
}

func TestStatusReindexingReflectsLock(t *testing.T) {
	client := &fakeClient{statsRes: Stats{}, settingsRes: fullSettings(), indexes: []Index{}}
	src := newFakeSource()
	svc := newTestService(t, client, src)

	// Manually hold the lock (simulating a concurrent CLI reindex).
	held := svc.lock
	token, err := held.Acquire(context.Background())
	if err != nil || token == "" {
		t.Fatalf("test Acquire = %q, %v", token, err)
	}
	defer held.Release(context.Background(), token)

	res, err := svc.Status(context.Background())
	if err != nil {
		t.Fatalf("Status error = %v", err)
	}
	if !res.Reindexing {
		t.Fatalf("Reindexing = false, want true (lock held)")
	}
}

// ——— Selfcheck ———

func TestSelfcheckDisabledNoRequests(t *testing.T) {
	client := &fakeClient{}
	src := newFakeSource()
	svc := newTestService(t, client, src)
	svc.config = func() Config { return Config{Enabled: false} }

	res := svc.Selfcheck(context.Background(), "")
	if res.Health.OK || res.Health.Message != "disabled" {
		t.Fatalf("Health = %+v, want disabled", res.Health)
	}
	if client.versionCalls != 0 {
		t.Fatalf("versionCalls = %d, want 0 (disabled → no Meili requests)", client.versionCalls)
	}
}

func TestSelfcheckSampleQueryChain(t *testing.T) {
	client := &fakeClient{
		statsRes:    Stats{NumberOfDocuments: 7},
		settingsRes: fullSettings(),
		searchRes:   SearchResult{EstimatedTotalHits: 0, Hits: []SearchHit{}},
		keyInfo:     KeyInfo{Source: "env"},
	}
	src := newFakeSource()
	svc := newTestService(t, client, src)

	cases := []struct {
		name     string
		wd       string
		hotWords []string
		want     string
	}{
		{"wd_wins", "指定词", []string{"热词一"}, "指定词"},
		{"hot_word_fallback", "", []string{"热词一", "热词二"}, "热词一"},
		{"literal_fallback", "", []string{}, SampleQueryFallback},
		{"nil_hot_words_fallback", "", nil, SampleQueryFallback},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			svc.hotWords = func(context.Context) []string { return c.hotWords }
			res := svc.Selfcheck(context.Background(), c.wd)
			if res.SampleQuery != c.want {
				t.Fatalf("SampleQuery = %q, want %q", res.SampleQuery, c.want)
			}
			if !res.Health.OK {
				t.Fatalf("Health = %+v, want ok", res.Health)
			}
			if res.IndexStats.NumberOfDocuments != 7 {
				t.Fatalf("IndexStats.NumberOfDocuments = %d, want 7", res.IndexStats.NumberOfDocuments)
			}
			if res.FilteredSearch.Filter != "mid = 1 AND status = 1" {
				t.Fatalf("FilteredSearch.Filter = %q", res.FilteredSearch.Filter)
			}
			// Two searches per selfcheck (raw + filtered).
			if got := client.searchCallCount(); got != 2*1 && c.name == "wd_wins" {
				t.Fatalf("search calls = %d", got)
			}
		})
	}
}

func TestSelfcheckChineseVariants(t *testing.T) {
	client := &fakeClient{statsRes: Stats{}, settingsRes: fullSettings(), searchRes: SearchResult{}}
	src := newFakeSource()
	svc := newTestService(t, client, src)
	svc.variants = func(text string, toSimplified bool) string {
		if toSimplified {
			return map[string]string{"軟件": "软件"}[text]
		}
		return map[string]string{"软件": "軟件"}[text]
	}

	res := svc.Selfcheck(context.Background(), "")
	if res.ChineseVariants.SampleS2T != "軟件" {
		t.Fatalf("SampleS2T = %q, want 軟件", res.ChineseVariants.SampleS2T)
	}
	if res.ChineseVariants.SampleT2S != "软件" {
		t.Fatalf("SampleT2S = %q, want 软件", res.ChineseVariants.SampleT2S)
	}
}

// ——— Setup ———

func TestSetupDisabled(t *testing.T) {
	client := &fakeClient{}
	svc := newTestService(t, client, newFakeSource())
	svc.config = func() Config { return Config{Enabled: false} }

	res := svc.Setup(context.Background())
	if res.OK || res.Message != "disabled" || len(res.Steps) != 0 {
		t.Fatalf("Setup = %+v, want disabled with empty steps", res)
	}
	if client.versionCalls != 0 {
		t.Fatalf("no Meili requests expected when disabled")
	}
}

func TestSetupSuccessStepOrder(t *testing.T) {
	client := &fakeClient{
		indexExistsRes: false,
		updateTaskUID:  12,
		taskStatus:     "succeeded",
		settingsRes:    fullSettings(),
		searchRes:      SearchResult{EstimatedTotalHits: 0},
	}
	svc := newTestService(t, client, newFakeSource())

	res := svc.Setup(context.Background())
	if !res.OK || res.Message != "ok" {
		t.Fatalf("Setup = %+v, want ok", res)
	}
	wantNames := []string{"ensure_index", "update_settings", "wait_task", "get_settings", "verify_settings", "filter_search_test"}
	var names []string
	for _, s := range res.Steps {
		names = append(names, s.Name)
	}
	if !reflect.DeepEqual(names, wantNames) {
		t.Fatalf("step names = %v, want %v", names, wantNames)
	}
	if !res.Steps[0].Created {
		t.Fatalf("ensure_index.Created = false, want true (index absent)")
	}
	if res.Steps[1].TaskUID != 12 {
		t.Fatalf("update_settings.TaskUID = %d, want 12", res.Steps[1].TaskUID)
	}
	if res.Steps[2].Status != "succeeded" {
		t.Fatalf("wait_task.Status = %q", res.Steps[2].Status)
	}
}

func TestSetupSettingsTaskFailedStops(t *testing.T) {
	client := &fakeClient{
		indexExistsRes: true,
		updateTaskUID:  21,
		taskStatus:     "failed",
	}
	svc := newTestService(t, client, newFakeSource())

	res := svc.Setup(context.Background())
	if res.OK || res.Message != "settings task failed or timeout" {
		t.Fatalf("Setup = %+v", res)
	}
	if len(res.Steps) != 3 {
		t.Fatalf("steps = %d, want 3 (ensure_index, update_settings, wait_task)", len(res.Steps))
	}
	if res.Steps[0].Created {
		t.Fatalf("ensure_index.Created = true, want false (index already exists)")
	}
}

// ——— Reindex / Clear lock + 503 ———

func TestReindexSuccessProcessesModulesAndReleasesLock(t *testing.T) {
	client := &fakeClient{}
	src := newFakeSource()
	src.rows[meilisync.MidVod] = []meilisync.Row{vodRow(1, "A"), vodRow(2, "B")}
	svc := newTestService(t, client, src)

	res, err := svc.Reindex(context.Background(), DefaultBatchSize)
	if err != nil {
		t.Fatalf("Reindex error = %v, want nil", err)
	}
	if res.IndexUID != "content_zh-hans" {
		t.Fatalf("IndexUID = %q", res.IndexUID)
	}
	if res.TotalProcessed != 2 {
		t.Fatalf("TotalProcessed = %d, want 2", res.TotalProcessed)
	}
	if res.Interrupted {
		t.Fatalf("Interrupted = true, want false")
	}
	// Seven modules reported, even when only vod has rows.
	if len(res.Modules) != 7 {
		t.Fatalf("len(Modules) = %d, want 7", len(res.Modules))
	}
	if res.Modules[0].Table != "vod" || res.Modules[0].Processed != 2 {
		t.Fatalf("vod module = %+v", res.Modules[0])
	}
	// Lock released after success.
	locked, _ := svc.lock.IsLocked(context.Background())
	if locked {
		t.Fatalf("lock still held after Reindex")
	}
}

func TestReindexLockHeldReturns409(t *testing.T) {
	client := &fakeClient{}
	src := newFakeSource()
	svc := newTestService(t, client, src)

	held := svc.lock
	token, _ := held.Acquire(context.Background())

	_, err := svc.Reindex(context.Background(), DefaultBatchSize)
	if Code(err) != CodeMeiliOperationInProgress {
		t.Fatalf("Reindex error code = %q, want %q", Code(err), CodeMeiliOperationInProgress)
	}
	if HTTPStatus(err) != 409 {
		t.Fatalf("HTTPStatus = %d, want 409", HTTPStatus(err))
	}
	if !errors.Is(err, ErrMeiliOperationInProgress) {
		t.Fatalf("errors.Is(err, ErrMeiliOperationInProgress) = false")
	}

	_, err = svc.Clear(context.Background())
	if Code(err) != CodeMeiliOperationInProgress {
		t.Fatalf("Clear error code = %q, want %q", Code(err), CodeMeiliOperationInProgress)
	}

	// Still locked (contended calls must not release the holder's lock).
	locked, _ := held.IsLocked(context.Background())
	if !locked {
		t.Fatalf("lock was released by a contended call")
	}

	held.Release(context.Background(), token)
}

func TestReindexUnreachableReturns503UnifiedNoHostLeak(t *testing.T) {
	host := "10.13.37.9:7700"
	client := &fakeClient{ensureIndexErr: fmt.Errorf("dial tcp %s: connection refused", host)}
	src := newFakeSource()
	svc := newTestService(t, client, src)

	_, err := svc.Reindex(context.Background(), DefaultBatchSize)
	if Code(err) != CodeMeiliUnreachable {
		t.Fatalf("code = %q, want %q", Code(err), CodeMeiliUnreachable)
	}
	if HTTPStatus(err) != 503 {
		t.Fatalf("HTTPStatus = %d, want 503", HTTPStatus(err))
	}
	if !errors.Is(err, ErrMeiliUnreachable) {
		t.Fatalf("errors.Is(err, ErrMeiliUnreachable) = false")
	}
	msg := err.Error()
	if msg != MessageMeiliUnreachable {
		t.Fatalf("Error() = %q, want the unified message %q", msg, MessageMeiliUnreachable)
	}
	if strings.Contains(msg, host) || strings.Contains(msg, "10.13.37.9") {
		t.Fatalf("Error() leaks the host: %q", msg)
	}
	// The cause is still reachable for logging (not surfaced).
	if !strings.Contains(errors.Unwrap(err).Error(), host) {
		t.Fatalf("cause lost the transport detail (should be loggable)")
	}
	// Lock released even on failure.
	locked, _ := svc.lock.IsLocked(context.Background())
	if locked {
		t.Fatalf("lock still held after failed Reindex")
	}
}

func TestClearUnreachableReturns503(t *testing.T) {
	host := "meili-internal:7700"
	client := &fakeClient{deleteAllErr: fmt.Errorf("dial tcp %s: no such host", host)}
	svc := newTestService(t, client, newFakeSource())

	_, err := svc.Clear(context.Background())
	if Code(err) != CodeMeiliUnreachable {
		t.Fatalf("code = %q, want %q", Code(err), CodeMeiliUnreachable)
	}
	if strings.Contains(err.Error(), "meili-internal") {
		t.Fatalf("Clear error leaks host: %q", err.Error())
	}
}

func TestClearSuccess(t *testing.T) {
	client := &fakeClient{}
	svc := newTestService(t, client, newFakeSource())

	res, err := svc.Clear(context.Background())
	if err != nil {
		t.Fatalf("Clear error = %v", err)
	}
	if !res.Cleared || res.IndexUID != "content_zh-hans" {
		t.Fatalf("Clear = %+v", res)
	}
	if client.deleteAllCalls != 1 {
		t.Fatalf("deleteAllCalls = %d, want 1", client.deleteAllCalls)
	}
}

// TestReindexConcurrentOnlyOneAcquiresLock exercises the card's headline
// assertion: two concurrent reindexes → exactly one runs, the other is 409.
func TestReindexConcurrentOnlyOneAcquiresLock(t *testing.T) {
	client := &fakeClient{}
	src := newFakeSource()
	src.blockOnce = make(chan struct{})
	svc := newTestService(t, client, src)

	done := make(chan error, 1)
	go func() {
		_, err := svc.Reindex(context.Background(), DefaultBatchSize)
		done <- err
	}()

	// Wait until the first reindex holds the lock (its first VisibleCount is
	// blocked on blockOnce). Poll the lock until held, with a timeout.
	deadline := time.Now().Add(2 * time.Second)
	held := false
	for time.Now().Before(deadline) {
		ok, _ := svc.lock.IsLocked(context.Background())
		if ok {
			held = true
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !held {
		t.Fatalf("first reindex never acquired the lock")
	}

	// The second concurrent reindex must be 409.
	_, err2 := svc.Reindex(context.Background(), DefaultBatchSize)
	if Code(err2) != CodeMeiliOperationInProgress {
		t.Fatalf("concurrent reindex code = %q, want %q", Code(err2), CodeMeiliOperationInProgress)
	}

	// Release the gate; the first reindex completes successfully.
	close(src.blockOnce)
	if err1 := <-done; err1 != nil {
		t.Fatalf("first reindex error = %v, want nil", err1)
	}

	locked, _ := svc.lock.IsLocked(context.Background())
	if locked {
		t.Fatalf("lock still held after both reindexes finished")
	}
}

// ——— Orphan indexes ———

func TestListOrphanIndexesFamilyAndActiveExclusion(t *testing.T) {
	client := &fakeClient{indexes: []Index{
		{UID: "content_zh-hans", PrimaryKey: "id"}, // current active
		{UID: "content_en"},                        // orphan (family)
		{UID: "other_app_index"},                   // not our family
		{UID: "siteA_content_en"},                  // different prefix family
	}}
	src := newFakeSource()
	svc := newTestService(t, client, src)

	items, err := svc.ListOrphanIndexes(context.Background())
	if err != nil {
		t.Fatalf("ListOrphanIndexes error = %v", err)
	}
	var uids []string
	for _, i := range items {
		uids = append(uids, i.UID)
	}
	if !reflect.DeepEqual(uids, []string{"content_en"}) {
		t.Fatalf("orphan uids = %v, want [content_en]", uids)
	}
}

func TestListOrphanIndexesUnreachableReturns503(t *testing.T) {
	host := "10.0.0.7:7700"
	client := &fakeClient{listErr: fmt.Errorf("dial tcp %s: refused", host)}
	svc := newTestService(t, client, newFakeSource())

	_, err := svc.ListOrphanIndexes(context.Background())
	if Code(err) != CodeMeiliUnreachable {
		t.Fatalf("code = %q, want %q", Code(err), CodeMeiliUnreachable)
	}
	if strings.Contains(err.Error(), "10.0.0.7") {
		t.Fatalf("ListOrphanIndexes error leaks host: %q", err.Error())
	}
}

func TestDeleteOrphanIndexesSkipsAndDeletes(t *testing.T) {
	client := &fakeClient{indexes: []Index{
		{UID: "content_zh-hans"},
		{UID: "content_en"},
	}}
	src := newFakeSource()
	svc := newTestService(t, client, src)

	res, err := svc.DeleteOrphanIndexes(context.Background(), []string{
		"content_en",      // orphan → deleted
		"content_zh-hans", // current → skipped current_index
		"not-our-index",   // not family → skipped not_orphan
		"content_fr",      // family but absent → skipped not_found
	})
	if err != nil {
		t.Fatalf("DeleteOrphanIndexes error = %v", err)
	}
	if !reflect.DeepEqual(res.Deleted, []string{"content_en"}) {
		t.Fatalf("Deleted = %v, want [content_en]", res.Deleted)
	}
	want := map[string]string{
		"content_zh-hans": "current_index",
		"not-our-index":   "not_orphan",
		"content_fr":      "not_found",
	}
	if len(res.Skipped) != 3 {
		t.Fatalf("Skipped = %+v, want 3 entries", res.Skipped)
	}
	for _, s := range res.Skipped {
		if want[s.UID] != s.Reason {
			t.Fatalf("Skipped[%q] = %q, want %q", s.UID, s.Reason, want[s.UID])
		}
	}
	if !reflect.DeepEqual(client.deleted, []string{"content_en"}) {
		t.Fatalf("deleted uids = %v, want [content_en]", client.deleted)
	}
}

func TestOrphanFamilyWithPrefix(t *testing.T) {
	client := &fakeClient{indexes: []Index{
		{UID: "sitea_content_en"}, // current active (prefix siteA → sanitized sitea)
		{UID: "sitea_content_fr"}, // orphan (family)
		{UID: "content_en"},       // no prefix → not our family
	}}
	naming := meilisync.NewIndexNaming(func() meilisync.Config {
		return meilisync.Config{IndexPrefix: "siteA", DefaultLang: "en"}
	})
	orphan := NewOrphanIndexService(naming, client)

	items, err := orphan.ListOrphans(context.Background())
	if err != nil {
		t.Fatalf("ListOrphans error = %v", err)
	}
	var uids []string
	for _, i := range items {
		uids = append(uids, i.UID)
	}
	if !reflect.DeepEqual(uids, []string{"sitea_content_fr"}) {
		t.Fatalf("orphan uids = %v, want [sitea_content_fr]", uids)
	}
}

// TestNilLockFailsClosedReindexClear: a Service wired without a lock must fail
// closed with 409 rather than run a destructive clear+rebuild unprotected.
func TestNilLockFailsClosedReindexClear(t *testing.T) {
	svc := New(Deps{
		Naming: meilisync.NewIndexNaming(func() meilisync.Config {
			return meilisync.Config{DefaultLang: "zh-Hans"}
		}),
		Client: &fakeClient{},
		Reindex: NewReindexService(
			meilisync.NewIndexNaming(func() meilisync.Config { return meilisync.Config{DefaultLang: "zh-Hans"} }),
			&fakeClient{}, meilisync.NewDocumentMapper(), newFakeSource(), meilisync.MeiliIndexSettings{}),
		Orphan: NewOrphanIndexService(
			meilisync.NewIndexNaming(func() meilisync.Config { return meilisync.Config{DefaultLang: "zh-Hans"} }),
			&fakeClient{}),
		Lock:   nil,
		Config: func() Config { return Config{Enabled: true} },
	})

	_, err := svc.Reindex(context.Background(), DefaultBatchSize)
	if Code(err) != CodeMeiliOperationInProgress {
		t.Fatalf("Reindex with nil lock code = %q, want %q", Code(err), CodeMeiliOperationInProgress)
	}
	_, err = svc.Clear(context.Background())
	if Code(err) != CodeMeiliOperationInProgress {
		t.Fatalf("Clear with nil lock code = %q, want %q", Code(err), CodeMeiliOperationInProgress)
	}
}

// TestVerifySettingsMissingAttributes covers v11 verifySettings: the `*`
// searchable wildcard means "all fields", and a missing filterable/searchable
// attribute is reported.
func TestVerifySettingsMissingAttributes(t *testing.T) {
	svc := newTestService(t, &fakeClient{}, newFakeSource())

	missing := make([]string, 0, len(svc.settings.FilterableAttributes()))
	for _, a := range svc.settings.FilterableAttributes() {
		if a == "type_id" {
			continue
		}
		missing = append(missing, a)
	}

	sc := svc.verifySettings(Settings{
		SearchableAttributes: []string{"name", "sub"},
		FilterableAttributes: missing,
	})
	if sc.OK {
		t.Fatalf("SettingsCheck.OK = true, want false")
	}
	if !reflect.DeepEqual(sc.MissingFilterable, []string{"type_id"}) {
		t.Fatalf("MissingFilterable = %v, want [type_id]", sc.MissingFilterable)
	}
	if !containsString(sc.MissingSearchable, "en") {
		t.Fatalf("MissingSearchable = %v, want it to contain en", sc.MissingSearchable)
	}

	wildcard := svc.verifySettings(Settings{
		SearchableAttributes: []string{"*"},
		FilterableAttributes: append([]string(nil), svc.settings.FilterableAttributes()...),
	})
	if !wildcard.OK || len(wildcard.MissingSearchable) != 0 {
		t.Fatalf("wildcard settings check = %+v, want ok with no missing searchable", wildcard)
	}
}
