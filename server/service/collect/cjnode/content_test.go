package cjnode

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

// recordingQueue records the jobs a dispatch method pushed.
type recordingQueue struct {
	urls     []int64
	urlList  []string
	contents []int64
	autoPub  []bool
	publish  []int64
}

func (q *recordingQueue) PushURL(nodeID int64, listURL string) {
	q.urls = append(q.urls, nodeID)
	q.urlList = append(q.urlList, listURL)
}
func (q *recordingQueue) PushContent(contentID int64, autoPublish bool) {
	q.contents = append(q.contents, contentID)
	q.autoPub = append(q.autoPub, autoPublish)
}
func (q *recordingQueue) PushPublish(contentID int64) { q.publish = append(q.publish, contentID) }

func newContentSvc(t *testing.T, queue Queue) (*ContentService, *MemoryStore) {
	t.Helper()
	store := NewMemoryStore()
	return NewContentService(store, queue), store
}

func seedNode(t *testing.T, store *MemoryStore, sourceType int, urlPage string, start, end, parNum int) int64 {
	t.Helper()
	store.SeedNode(Node{
		ID:            1,
		Name:          "n",
		Mid:           1,
		SourceCharset: "UTF-8",
		SourceType:    sourceType,
		URLPage:       urlPage,
		PagesizeStart: start,
		PagesizeEnd:   end,
		ParNum:        parNum,
	})
	return 1
}

// TestStartURLFetchDispatchesAllListPageJobs pins the startUrlFetch fan-out:
// one cj.url job per list page, computed by cj.BuildListPageURLs (numbered /
// multi / single).
func TestStartURLFetchDispatchesAllListPageJobs(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name       string
		sourceType int
		urlPage    string
		start, end int
		parNum     int
		want       []string
	}{
		{
			name: "numbered", sourceType: 1, urlPage: "http://src.example/(*)",
			start: 1, end: 3, parNum: 1,
			want: []string{"http://src.example/1", "http://src.example/2", "http://src.example/3"},
		},
		{
			name: "multi", sourceType: 2, urlPage: "http://a.example\r\nhttp://b.example\r\n",
			want: []string{"http://a.example", "http://b.example"},
		},
		{
			name: "single", sourceType: 3, urlPage: "http://only.example/list",
			want: []string{"http://only.example/list"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			q := &recordingQueue{}
			svc, store := newContentSvc(t, q)
			seedNode(t, store, c.sourceType, c.urlPage, c.start, c.end, c.parNum)

			n, err := svc.StartURLFetch(ctx, 1)
			if err != nil {
				t.Fatalf("StartURLFetch: %v", err)
			}
			if n != len(c.want) {
				t.Fatalf("StartURLFetch = %d jobs, want %d", n, len(c.want))
			}
			if !reflect.DeepEqual(q.urlList, c.want) {
				t.Fatalf("dispatched URLs = %q, want %q", q.urlList, c.want)
			}
		})
	}

	// Missing node -> ErrNotFound.
	svc, _ := newContentSvc(t, nil)
	if _, err := svc.StartURLFetch(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("StartURLFetch(missing) err = %v, want ErrNotFound", err)
	}
}

// TestIngestURLMD5Dedupe pins the cj_history md5 fingerprint dedupe: the same
// URL is only ever written to cj_content once.
func TestIngestURLMD5Dedupe(t *testing.T) {
	ctx := context.Background()
	svc, store := newContentSvc(t, nil)
	seedNode(t, store, 3, "http://only.example/list", 1, 1, 1)

	ok, err := svc.IngestURL(ctx, 1, "http://src.example/1.html", "one")
	if err != nil || !ok {
		t.Fatalf("IngestURL(first) = (%v, %v), want (true, nil)", ok, err)
	}
	// Same URL again (even with a different title): fingerprint hit, no insert.
	ok, err = svc.IngestURL(ctx, 1, "http://src.example/1.html", "one (dup)")
	if err != nil || ok {
		t.Fatalf("IngestURL(dup) = (%v, %v), want (false, nil)", ok, err)
	}
	// A different URL is a new fingerprint.
	ok, err = svc.IngestURL(ctx, 1, "http://src.example/2.html", "two")
	if err != nil || !ok {
		t.Fatalf("IngestURL(different) = (%v, %v), want (true, nil)", ok, err)
	}

	// Only two content rows exist for the node.
	rows, total, err := store.ListContent(ctx, 1, nil, 1, 100)
	if err != nil {
		t.Fatalf("ListContent: %v", err)
	}
	if total != 2 {
		t.Fatalf("cj_content total = %d, want 2 (md5 dedupe failed)", total)
	}
	var urls []string
	for _, r := range rows {
		urls = append(urls, r.URL)
	}
	if !reflect.DeepEqual(urls, []string{"http://src.example/2.html", "http://src.example/1.html"}) {
		t.Fatalf("content URLs = %q, want [2.html 1.html]", urls)
	}

	// Empty url/title is skipped (no error, no insert).
	ok, err = svc.IngestURL(ctx, 1, "", "")
	if err != nil || ok {
		t.Fatalf("IngestURL(empty) = (%v, %v), want (false, nil)", ok, err)
	}
}

// TestStartContentFetchDispatchesPendingContent pins the stage-two dispatch:
// only status=1 rows are selected and pushed as cj.content jobs.
func TestStartContentFetchDispatchesPendingContent(t *testing.T) {
	ctx := context.Background()
	q := &recordingQueue{}
	svc, store := newContentSvc(t, q)
	seedNode(t, store, 3, "http://only.example/list", 1, 1, 1)

	// Stage three rows: two pending-content, one already advanced (status=2).
	store.SeedContent(ContentRow{ID: 10, NodeID: 1, Status: StatusPendingContent, URL: "http://a"})
	store.SeedContent(ContentRow{ID: 11, NodeID: 1, Status: StatusPendingPublish, URL: "http://b"})
	store.SeedContent(ContentRow{ID: 12, NodeID: 1, Status: StatusPendingContent, URL: "http://c"})

	n, err := svc.StartContentFetch(ctx, 1, nil, false)
	if err != nil {
		t.Fatalf("StartContentFetch: %v", err)
	}
	if n != 2 {
		t.Fatalf("StartContentFetch = %d jobs, want 2", n)
	}
	if !reflect.DeepEqual(q.contents, []int64{10, 12}) {
		t.Fatalf("content jobs = %v, want [10 12]", q.contents)
	}
	if len(q.autoPub) != 2 || q.autoPub[0] || q.autoPub[1] {
		t.Fatalf("autoPub = %v, want all false", q.autoPub)
	}
}

// TestAdvanceContentConditional pins the stage-two 1→2 conditional update: the
// first call applies, a re-delivery (or a row not in status 1) is a no-op.
func TestAdvanceContentConditional(t *testing.T) {
	ctx := context.Background()
	svc, store := newContentSvc(t, nil)
	seedNode(t, store, 3, "http://only.example/list", 1, 1, 1)
	store.SeedContent(ContentRow{ID: 10, NodeID: 1, Status: StatusPendingContent, URL: "http://a"})

	data := map[string]any{"title": "t", "content": "c"}
	ok, err := svc.AdvanceContent(ctx, 10, data)
	if err != nil || !ok {
		t.Fatalf("AdvanceContent(first) = (%v, %v), want (true, nil)", ok, err)
	}
	row, _ := store.FindContent(ctx, 10)
	if row.Status != StatusPendingPublish || row.Data["title"] != "t" {
		t.Fatalf("AdvanceContent did not advance: %+v", row)
	}

	// Re-delivery: no-op.
	ok, err = svc.AdvanceContent(ctx, 10, data)
	if err != nil || ok {
		t.Fatalf("AdvanceContent(replay) = (%v, %v), want (false, nil)", ok, err)
	}
	// Missing row: no-op.
	ok, err = svc.AdvanceContent(ctx, 999, data)
	if err != nil || ok {
		t.Fatalf("AdvanceContent(missing) = (%v, %v), want (false, nil)", ok, err)
	}
}

// TestCompleteContentConditional pins the stage-three 2→3 conditional update.
func TestCompleteContentConditional(t *testing.T) {
	ctx := context.Background()
	svc, store := newContentSvc(t, nil)
	seedNode(t, store, 3, "http://only.example/list", 1, 1, 1)
	store.SeedContent(ContentRow{ID: 10, NodeID: 1, Status: StatusPendingPublish, URL: "http://a"})

	ok, err := svc.CompleteContent(ctx, 10)
	if err != nil || !ok {
		t.Fatalf("CompleteContent(first) = (%v, %v), want (true, nil)", ok, err)
	}
	row, _ := store.FindContent(ctx, 10)
	if row.Status != StatusPublished {
		t.Fatalf("CompleteContent did not publish: %+v", row)
	}

	ok, err = svc.CompleteContent(ctx, 10)
	if err != nil || ok {
		t.Fatalf("CompleteContent(replay) = (%v, %v), want (false, nil)", ok, err)
	}
}

// TestStartPublishSilentlyIgnoresMissingIDs pins G06's third assertion: a batch
// containing a non-existent id publishes the other pending-publish rows
// normally instead of failing the whole batch.
func TestStartPublishSilentlyIgnoresMissingIDs(t *testing.T) {
	ctx := context.Background()
	q := &recordingQueue{}
	svc, store := newContentSvc(t, q)
	seedNode(t, store, 3, "http://only.example/list", 1, 1, 1)

	// Rows: 10 pending-publish, 11 pending-publish, 12 pending-content (wrong
	// state), 13 pending-publish but owned by another node.
	store.SeedContent(ContentRow{ID: 10, NodeID: 1, Status: StatusPendingPublish, URL: "http://a"})
	store.SeedContent(ContentRow{ID: 11, NodeID: 1, Status: StatusPendingPublish, URL: "http://b"})
	store.SeedContent(ContentRow{ID: 12, NodeID: 1, Status: StatusPendingContent, URL: "http://c"})
	store.SeedContent(ContentRow{ID: 13, NodeID: 2, Status: StatusPendingPublish, URL: "http://d"})

	n, err := svc.StartPublish(ctx, 1, []int64{10, 11, 12, 13, 999})
	if err != nil {
		t.Fatalf("StartPublish: %v", err)
	}
	// Only 10 and 11 match (pending-publish, owned by node 1); 12 (wrong
	// status), 13 (other node) and 999 (missing) are silently ignored.
	if n != 2 {
		t.Fatalf("StartPublish = %d jobs, want 2", n)
	}
	if !reflect.DeepEqual(q.publish, []int64{10, 11}) {
		t.Fatalf("publish jobs = %v, want [10 11]", q.publish)
	}
}

// TestStartPublishValidation pins the id-list bounds: empty and over-500 lists
// are 422, non-positive ids are 422, and a missing node is 404.
func TestStartPublishValidation(t *testing.T) {
	ctx := context.Background()
	svc, store := newContentSvc(t, nil)
	seedNode(t, store, 3, "http://only.example/list", 1, 1, 1)

	if _, err := svc.StartPublish(ctx, 1, nil); !errors.Is(err, ErrValidation) {
		t.Fatalf("StartPublish(empty) err = %v, want ErrValidation", err)
	}
	big := make([]int64, 501)
	for i := range big {
		big[i] = int64(i + 1)
	}
	if _, err := svc.StartPublish(ctx, 1, big); !errors.Is(err, ErrValidation) {
		t.Fatalf("StartPublish(>500) err = %v, want ErrValidation", err)
	}
	if _, err := svc.StartPublish(ctx, 1, []int64{0, 1}); !errors.Is(err, ErrValidation) {
		t.Fatalf("StartPublish(non-positive) err = %v, want ErrValidation", err)
	}
	if _, err := svc.StartPublish(ctx, 999, []int64{1}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("StartPublish(missing node) err = %v, want ErrNotFound", err)
	}
}

// TestStartPublishAllCursorPaginates pins the stage-three "全部入库" cursor loop
// (v11 startPublishAll): every status=2 row is dispatched exactly once.
func TestStartPublishAllCursorPaginates(t *testing.T) {
	ctx := context.Background()
	q := &recordingQueue{}
	svc, store := newContentSvc(t, q)
	seedNode(t, store, 3, "http://only.example/list", 1, 1, 1)

	for i := 1; i <= 250; i++ {
		store.SeedContent(ContentRow{ID: int64(i), NodeID: 1, Status: StatusPendingPublish, URL: "http://x"})
	}
	store.SeedContent(ContentRow{ID: 300, NodeID: 1, Status: StatusPendingContent, URL: "http://y"})

	n, err := svc.StartPublishAll(ctx, 1)
	if err != nil {
		t.Fatalf("StartPublishAll: %v", err)
	}
	if n != 250 {
		t.Fatalf("StartPublishAll = %d jobs, want 250", n)
	}
	if len(q.publish) != 250 {
		t.Fatalf("publish jobs = %d, want 250", len(q.publish))
	}
	// Ascending order, no gaps, no duplicates.
	for i, id := range q.publish {
		if id != int64(i+1) {
			t.Fatalf("publish[%d] = %d, want %d", i, id, i+1)
		}
	}
}

// TestDeleteContentCascadesHistory pins the content-delete history cascade: a
// deleted content URL becomes re-collectable.
func TestDeleteContentCascadesHistory(t *testing.T) {
	ctx := context.Background()
	svc, store := newContentSvc(t, nil)
	seedNode(t, store, 3, "http://only.example/list", 1, 1, 1)

	store.SeedContent(ContentRow{ID: 10, NodeID: 1, Status: StatusPendingContent, URL: "http://a.example/1"})
	store.SeedContent(ContentRow{ID: 11, NodeID: 1, Status: StatusPendingContent, URL: "http://a.example/2"})
	store.SeedHistory("http://a.example/1")
	store.SeedHistory("http://a.example/2")

	// Delete only id 10; its fingerprint is freed, id 11's remains.
	n, err := svc.DeleteContent(ctx, 1, []int64{10}, false)
	if err != nil || n != 1 {
		t.Fatalf("DeleteContent = (%d, %v), want (1, nil)", n, err)
	}
	ok, _ := store.InsertURLIfNew(ctx, 1, "http://a.example/1", "again")
	if !ok {
		t.Fatalf("deleted URL 1 not re-collectable (history not cascaded)")
	}
	ok, _ = store.InsertURLIfNew(ctx, 1, "http://a.example/2", "again")
	if ok {
		t.Fatalf("undeleted URL 2 was freed (history over-deleted)")
	}
}

// TestThreeStageEndToEnd drives the full synthetic pipeline: url fetch (dedupe)
// → content fetch (advance) → publish (dispatch + complete), verifying the
// three-stage conditional transitions hold together.
func TestThreeStageEndToEnd(t *testing.T) {
	ctx := context.Background()
	q := &recordingQueue{}
	svc, store := newContentSvc(t, q)
	seedNode(t, store, 1, "http://src.example/(*)", 1, 2, 1)

	// Stage one: fan out both list pages.
	if n, err := svc.StartURLFetch(ctx, 1); err != nil || n != 2 {
		t.Fatalf("StartURLFetch = (%d, %v), want (2, nil)", n, err)
	}
	// Simulate the UrlJob finding two detail URLs, one duplicate across pages.
	for _, u := range []string{"http://src.example/d/1", "http://src.example/d/2", "http://src.example/d/1"} {
		if _, err := svc.IngestURL(ctx, 1, u, "t"); err != nil {
			t.Fatalf("IngestURL: %v", err)
		}
	}

	// Stage two: fetch content for the two unique rows.
	if n, err := svc.StartContentFetch(ctx, 1, nil, false); err != nil || n != 2 {
		t.Fatalf("StartContentFetch = (%d, %v), want (2, nil)", n, err)
	}
	for _, id := range q.contents {
		if ok, err := svc.AdvanceContent(ctx, id, map[string]any{"title": "t", "content": "c"}); err != nil || !ok {
			t.Fatalf("AdvanceContent(%d) = (%v, %v), want (true, nil)", id, ok, err)
		}
	}

	// Stage three: publish both (one id plus a non-existent id in the batch).
	n, err := svc.StartPublish(ctx, 1, []int64{q.contents[0], q.contents[1], 9999})
	if err != nil || n != 2 {
		t.Fatalf("StartPublish = (%d, %v), want (2, nil)", n, err)
	}
	for _, id := range q.publish {
		if ok, err := svc.CompleteContent(ctx, id); err != nil || !ok {
			t.Fatalf("CompleteContent(%d) = (%v, %v), want (true, nil)", id, ok, err)
		}
	}

	// Both rows are now published; the dedupe still holds (2 rows).
	rows, total, _ := store.ListContent(ctx, 1, nil, 1, 100)
	if total != 2 {
		t.Fatalf("final content total = %d, want 2", total)
	}
	for _, r := range rows {
		if r.Status != StatusPublished {
			t.Fatalf("row %d status = %d, want published(3)", r.ID, r.Status)
		}
	}
}
