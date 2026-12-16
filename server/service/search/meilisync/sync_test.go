package meilisync

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// ——— test fakes ———

type fakeRows struct {
	byMid map[int][]Row
	err   error
}

func (f *fakeRows) RowsByIDs(_ context.Context, mid int, ids []int) ([]Row, error) {
	if f.err != nil {
		return nil, f.err
	}
	want := make(map[int]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	var out []Row
	for _, r := range f.byMid[mid] {
		if want[intOf(r["id"])] {
			out = append(out, r)
		}
	}
	return out, nil
}

type fakeClient struct {
	mu sync.Mutex

	addCalls int
	addUID   string
	addDocs  [][]map[string]any

	delCalls int
	delUID   string
	delIDs   [][]string

	addErr error
	delErr error
}

func (c *fakeClient) AddOrUpdateDocuments(_ context.Context, uid string, docs []map[string]any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.addCalls++
	c.addUID = uid
	c.addDocs = append(c.addDocs, docs)
	return c.addErr
}

func (c *fakeClient) DeleteDocuments(_ context.Context, uid string, ids []string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.delCalls++
	c.delUID = uid
	c.delIDs = append(c.delIDs, ids)
	return c.delErr
}

func (c *fakeClient) addCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.addCalls
}

func (c *fakeClient) delCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.delCalls
}

type recordingLogger struct {
	mu     sync.Mutex
	errors []string
}

func (l *recordingLogger) Errorf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.errors = append(l.errors, fmt.Sprintf(format, args...))
}

func (l *recordingLogger) errorCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.errors)
}

func (l *recordingLogger) hasErrorContaining(sub string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, e := range l.errors {
		if strings.Contains(e, sub) {
			return true
		}
	}
	return false
}

func newTestSync(cfg Config, rows *fakeRows, client *fakeClient, logger Logger) *MeiliSyncService {
	mapper := NewDocumentMapper(WithVariants(testVariants), WithPinyin(testPinyin))
	naming := NewIndexNaming(func() Config { return cfg })
	return NewSyncService(func() Config { return cfg }, naming, client, mapper, rows, logger)
}

func visibleRow(id, status int, recycled *time.Time) Row {
	return Row{"id": id, "name": "电影", "status": status, "recycled_at": recycled}
}

// ——— tests ———

// The core acceptance: an unreachable Meili must never make SyncMany throw.
func TestSyncManyUnreachableClientDoesNotThrow(t *testing.T) {
	client := &fakeClient{addErr: errors.New("connection refused")}
	logger := &recordingLogger{}
	svc := newTestSync(Config{Enabled: true, SyncOnSave: true}, &fakeRows{byMid: map[int][]Row{
		MidVod: {visibleRow(1, 1, nil)},
	}}, client, logger)

	// Must return normally (no panic, no error).
	svc.SyncMany(context.Background(), MidVod, []int{1})

	if client.addCount() != 1 {
		t.Fatalf("AddOrUpdateDocuments calls = %d, want 1 (attempted before failing)", client.addCount())
	}
	if !logger.hasErrorContaining("meili 增量同步失败") {
		t.Fatalf("expected failure to be logged, got %v", logger.errors)
	}
}

func TestSyncManyDisabledIsNoOp(t *testing.T) {
	client := &fakeClient{}
	logger := &recordingLogger{}
	svc := newTestSync(Config{Enabled: false}, &fakeRows{byMid: map[int][]Row{
		MidVod: {visibleRow(1, 1, nil)},
	}}, client, logger)

	svc.SyncMany(context.Background(), MidVod, []int{1})

	if client.addCount() != 0 || client.delCount() != 0 {
		t.Fatalf("disabled sync must not touch the client (add=%d del=%d)", client.addCount(), client.delCount())
	}
	if logger.errorCount() != 0 {
		t.Fatalf("disabled sync must not log, got %v", logger.errors)
	}
}

func TestSyncManyEmptyIDsIsNoOp(t *testing.T) {
	client := &fakeClient{}
	svc := newTestSync(Config{Enabled: true, SyncOnSave: true}, &fakeRows{byMid: map[int][]Row{}}, client, &recordingLogger{})

	svc.SyncMany(context.Background(), MidVod, nil)
	svc.SyncMany(context.Background(), MidVod, []int{})

	if client.addCount() != 0 || client.delCount() != 0 {
		t.Fatalf("empty ids must be a no-op")
	}
}

func TestSyncManyUpsertsVisibleDeletesInvisibleAndMissing(t *testing.T) {
	recycled := time.Now()
	rows := &fakeRows{byMid: map[int][]Row{
		MidVod: {
			visibleRow(1, 1, nil), // visible → upsert
			visibleRow(2, 0, nil), // delisted → delete
			{"id": 3, "name": "回收", "status": 1, "recycled_at": recycled}, // recycled → delete
		},
	}}
	client := &fakeClient{}
	svc := newTestSync(Config{Enabled: true, SyncOnSave: true}, rows, client, &recordingLogger{})

	// id 4 is missing from rows (physically deleted) → delete.
	svc.SyncMany(context.Background(), MidVod, []int{1, 2, 3, 4})

	if client.addCount() != 1 {
		t.Fatalf("AddOrUpdateDocuments calls = %d, want 1", client.addCount())
	}
	if client.addUID != "content_default" {
		t.Fatalf("add uid = %q, want content_default", client.addUID)
	}
	if len(client.addDocs[0]) != 1 {
		t.Fatalf("upsert doc count = %d, want 1", len(client.addDocs[0]))
	}
	if got := client.addDocs[0][0]["rid"]; got != 1 {
		t.Fatalf("upsert rid = %v, want 1", got)
	}

	if client.delCount() != 1 {
		t.Fatalf("DeleteDocuments calls = %d, want 1", client.delCount())
	}
	wantDel := []string{"1_2", "1_3", "1_4"}
	if !reflect.DeepEqual(client.delIDs[0], wantDel) {
		t.Fatalf("delete ids = %v, want %v", client.delIDs[0], wantDel)
	}
}

func TestSyncManySyncOnSaveFalseOnlyDeletesMissing(t *testing.T) {
	recycled := time.Now()
	rows := &fakeRows{byMid: map[int][]Row{
		MidVod: {
			visibleRow(1, 1, nil),
			visibleRow(2, 0, nil),
			{"id": 3, "name": "回收", "status": 1, "recycled_at": recycled},
		},
	}}
	client := &fakeClient{}
	svc := newTestSync(Config{Enabled: true, SyncOnSave: false}, rows, client, &recordingLogger{})

	// id 4 missing → delete; ids 1,2,3 all present so neither upsert nor delete.
	svc.SyncMany(context.Background(), MidVod, []int{1, 2, 3, 4})

	if client.addCount() != 0 {
		t.Fatalf("sync_on_save=false must not upsert, got %d", client.addCount())
	}
	if client.delCount() != 1 {
		t.Fatalf("DeleteDocuments calls = %d, want 1", client.delCount())
	}
	if !reflect.DeepEqual(client.delIDs[0], []string{"1_4"}) {
		t.Fatalf("delete ids = %v, want [1_4]", client.delIDs[0])
	}
}

func TestSyncManyDedupsIDs(t *testing.T) {
	rows := &fakeRows{byMid: map[int][]Row{MidVod: {visibleRow(1, 1, nil)}}}
	client := &fakeClient{}
	svc := newTestSync(Config{Enabled: true, SyncOnSave: true}, rows, client, &recordingLogger{})

	svc.SyncMany(context.Background(), MidVod, []int{1, 1, 1})

	if client.addCount() != 1 {
		t.Fatalf("AddOrUpdateDocuments calls = %d, want 1", client.addCount())
	}
	if len(client.addDocs[0]) != 1 {
		t.Fatalf("duplicate ids must be deduped, upsert doc count = %d", len(client.addDocs[0]))
	}
}

func TestSyncManyRowFetchFailureLogged(t *testing.T) {
	rows := &fakeRows{err: errors.New("db down")}
	client := &fakeClient{}
	logger := &recordingLogger{}
	svc := newTestSync(Config{Enabled: true, SyncOnSave: true}, rows, client, logger)

	svc.SyncMany(context.Background(), MidVod, []int{1})

	if client.addCount() != 0 || client.delCount() != 0 {
		t.Fatalf("row fetch failure must not touch the client")
	}
	if !logger.hasErrorContaining("meili 增量同步失败") {
		t.Fatalf("expected row-fetch failure to be logged, got %v", logger.errors)
	}
}

func TestSyncManyDeleteFailureLogged(t *testing.T) {
	rows := &fakeRows{byMid: map[int][]Row{MidVod: {visibleRow(1, 0, nil)}}}
	client := &fakeClient{delErr: errors.New("delete refused")}
	logger := &recordingLogger{}
	svc := newTestSync(Config{Enabled: true, SyncOnSave: true}, rows, client, logger)

	svc.SyncMany(context.Background(), MidVod, []int{1})

	if !logger.hasErrorContaining("meili 增量同步失败") {
		t.Fatalf("expected delete failure to be logged, got %v", logger.errors)
	}
}

func TestSyncManyConfigProviderPanicIsCaught(t *testing.T) {
	client := &fakeClient{}
	logger := &recordingLogger{}
	mapper := NewDocumentMapper()
	naming := NewIndexNaming(func() Config { return Config{Enabled: true, SyncOnSave: true} })
	svc := NewSyncService(func() Config { panic("config boom") }, naming, client, mapper, &fakeRows{byMid: map[int][]Row{}}, logger)

	svc.SyncMany(context.Background(), MidVod, []int{1})

	if !logger.hasErrorContaining("panic") {
		t.Fatalf("expected panic to be recovered and logged, got %v", logger.errors)
	}
	if client.addCount() != 0 && client.delCount() != 0 {
		t.Fatalf("no client call expected after config panic")
	}
}

func TestSyncOneDelegates(t *testing.T) {
	rows := &fakeRows{byMid: map[int][]Row{MidVod: {visibleRow(1, 1, nil)}}}
	client := &fakeClient{}
	svc := newTestSync(Config{Enabled: true, SyncOnSave: true}, rows, client, &recordingLogger{})

	svc.SyncOne(context.Background(), MidVod, 1)

	if client.addCount() != 1 {
		t.Fatalf("SyncOne should upsert exactly once, got %d", client.addCount())
	}
}
