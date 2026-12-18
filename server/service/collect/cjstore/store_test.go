// Package cjstore_test exercises the D10 CJ GORM adapters against an isolated
// SQLite file (synthetic data only, no external service). It wires the
// already-verified cjnode NodeStore/ContentStore state machine to the real
// GORM adapter and asserts the contract the adapter must hold:
//
//   - AutoMigrate over the three models produces the cj_node / cj_content /
//     cj_history schema (PKs, secondary indexes) and is idempotent;
//   - the three conditional content operations (InsertURLIfNew md5 dedupe,
//     AdvanceContent 1→2, CompleteContent 2→3) are single atomic guarded
//     operations, so at-least-once re-delivery is idempotent;
//   - node delete cascades cj_content + cj_history fingerprints in one
//     transaction, and content delete cascades its fingerprints;
//   - driving cjnode.NodeService / cjnode.ContentService over GormStore
//     reproduces the D10 G06 acceptance assertions and the domain round-trips.
package cjstore_test

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/cjnode"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/cjstore"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func intPtr(v int) *int       { return &v }
func strPtr(v string) *string { return &v }

// openDB opens a temp-file SQLite database with the same transaction pragmas
// the other adapter tests use (immediate write lock + busy timeout) so the
// concurrency test exercises real cross-connection serialization.
func openDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "cj.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		TranslateError: true,
		Logger:         logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(8)
	return db
}

func openMigratedDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := openDB(t)
	if err := db.AutoMigrate(cjstore.Models()...); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	return db
}

// validNodeWrite returns a minimal valid numbered-node create payload.
func validNodeWrite() cjnode.NodeWrite {
	return cjnode.NodeWrite{
		Name:        strPtr("test node"),
		Mid:         intPtr(1),
		SourceType:  intPtr(1),
		URLPage:     strPtr("http://src.example/list/(*).html"),
		PagesizeEnd: intPtr(3),
	}
}

// recQueue records the CJ jobs a dispatch method pushed.
type recQueue struct {
	urls     []int64
	urlList  []string
	contents []int64
	autoPub  []bool
	publish  []int64
}

func (q *recQueue) PushURL(nodeID int64, listURL string) {
	q.urls = append(q.urls, nodeID)
	q.urlList = append(q.urlList, listURL)
}
func (q *recQueue) PushContent(contentID int64, autoPublish bool) {
	q.contents = append(q.contents, contentID)
	q.autoPub = append(q.autoPub, autoPublish)
}
func (q *recQueue) PushPublish(contentID int64) { q.publish = append(q.publish, contentID) }

// seedNode creates a node through the service and returns its id.
func seedNode(t *testing.T, svc *cjnode.NodeService, w cjnode.NodeWrite) int64 {
	t.Helper()
	n, err := svc.Create(context.Background(), w)
	if err != nil {
		t.Fatalf("seed node: %v", err)
	}
	return n.ID
}

// TestAutoMigrateSchemaContract pins the migration contract: the three tables
// and their secondary indexes exist after AutoMigrate, the migration is
// idempotent, and cj_history.md5 is the primary key (a duplicate md5 insert is
// a key violation).
func TestAutoMigrateSchemaContract(t *testing.T) {
	db := openDB(t)
	for i := 0; i < 2; i++ {
		if err := db.AutoMigrate(cjstore.Models()...); err != nil {
			t.Fatalf("AutoMigrate (pass %d): %v", i+1, err)
		}
	}

	for _, tbl := range []string{"cj_node", "cj_content", "cj_history"} {
		if !db.Migrator().HasTable(tbl) {
			t.Fatalf("table %q missing after AutoMigrate", tbl)
		}
	}
	if !db.Migrator().HasIndex(&cjstore.CjNodeModel{}, "idx_cjn_mid") {
		t.Fatalf("cj_node idx_cjn_mid missing")
	}
	if !db.Migrator().HasIndex(&cjstore.CjContentModel{}, "idx_cjc_node_status") {
		t.Fatalf("cj_content idx_cjc_node_status missing")
	}

	// md5 is the primary key: a second insert of the same fingerprint is a
	// duplicated-key violation (TranslateError maps it to gorm.ErrDuplicatedKey).
	if err := db.Create(&cjstore.CjHistoryModel{Md5: "abc"}).Error; err != nil {
		t.Fatalf("first history insert: %v", err)
	}
	err := db.Create(&cjstore.CjHistoryModel{Md5: "abc"}).Error
	if !errors.Is(err, gorm.ErrDuplicatedKey) {
		t.Fatalf("duplicate md5 insert err = %v, want gorm.ErrDuplicatedKey", err)
	}
}

// TestNodeCreateDetailRoundTrip drives NodeService over GormStore and pins that
// create → detail round-trips every field (including the JSON columns) through
// the SQLite table.
func TestNodeCreateDetailRoundTrip(t *testing.T) {
	db := openMigratedDB(t)
	svc := cjnode.NewNodeService(cjstore.NewGormStore(db))
	ctx := context.Background()

	n, err := svc.Create(ctx, validNodeWrite())
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if n.ID == 0 {
		t.Fatalf("Create returned zero id")
	}
	if n.Mid != 1 || n.SourceType != 1 || n.SourceCharset != "UTF-8" {
		t.Fatalf("Create defaults wrong: %+v", n)
	}
	if n.PagesizeStart != 1 || n.ParNum != 1 {
		t.Fatalf("Create numeric defaults wrong: %+v", n)
	}
	if n.ProgramConfig.Map["name"] != "title" || n.ProgramConfig.Map["content"] != "content" {
		t.Fatalf("default program_config wrong: %+v", n.ProgramConfig)
	}

	got, err := svc.Detail(ctx, n.ID)
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}
	if !reflect.DeepEqual(got, n) {
		t.Fatalf("Detail = %+v, want %+v", got, n)
	}

	if _, err := svc.Detail(ctx, 9999); !errors.Is(err, cjnode.ErrNotFound) {
		t.Fatalf("Detail(missing) err = %v, want ErrNotFound", err)
	}
}

// TestNodeUpdatePartial pins the partial-update semantics over GormStore: only
// the present fields change and the JSON columns round-trip (including the
// play_url list<string> shape).
func TestNodeUpdatePartial(t *testing.T) {
	db := openMigratedDB(t)
	svc := cjnode.NewNodeService(cjstore.NewGormStore(db))
	ctx := context.Background()

	created, err := svc.Create(ctx, validNodeWrite())
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	renamed := "renamed node"
	pc := &cjnode.ProgramConfig{
		Map: map[string]any{
			"name":     "title",
			"play_url": []string{"p1", "p2"},
		},
		Convert: map[string][]string{"title": {"trim", "date"}},
	}
	updated, err := svc.Update(ctx, created.ID, cjnode.NodeWrite{
		Name:          &renamed,
		ProgramConfig: pc,
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.Name != renamed {
		t.Fatalf("updated Name = %q, want %q", updated.Name, renamed)
	}
	// Untouched fields keep their stored values.
	if updated.Mid != 1 || updated.SourceType != 1 || updated.URLPage != "http://src.example/list/(*).html" {
		t.Fatalf("untouched fields changed: %+v", updated)
	}
	// play_url list<string> survives the JSON column round trip.
	arr, ok := updated.ProgramConfig.Map["play_url"].([]string)
	if !ok || !reflect.DeepEqual(arr, []string{"p1", "p2"}) {
		t.Fatalf("play_url after round trip = %#v (type %T), want []string{p1 p2}", updated.ProgramConfig.Map["play_url"], updated.ProgramConfig.Map["play_url"])
	}
	if !reflect.DeepEqual(updated.ProgramConfig.Convert["title"], []string{"trim", "date"}) {
		t.Fatalf("convert round trip = %v", updated.ProgramConfig.Convert)
	}

	if _, err := svc.Update(ctx, 9999, cjnode.NodeWrite{Name: &renamed}); !errors.Is(err, cjnode.ErrNotFound) {
		t.Fatalf("Update(missing) err = %v, want ErrNotFound", err)
	}
}

// TestNodeListOrder pins newest-first (id desc) ordering and total.
func TestNodeListOrder(t *testing.T) {
	db := openMigratedDB(t)
	svc := cjnode.NewNodeService(cjstore.NewGormStore(db))
	ctx := context.Background()

	var ids []int64
	for _, name := range []string{"a", "b", "c"} {
		w := validNodeWrite()
		w.Name = strPtr(name)
		id := seedNode(t, svc, w)
		ids = append(ids, id)
	}

	page, err := svc.List(ctx, 1, 2)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if page.Total != 3 {
		t.Fatalf("List total = %d, want 3", page.Total)
	}
	if len(page.Items) != 2 {
		t.Fatalf("List page size = %d, want 2", len(page.Items))
	}
	// id desc: c, b.
	if page.Items[0].ID != ids[2] || page.Items[1].ID != ids[1] {
		t.Fatalf("List order = [%d %d], want [%d %d]", page.Items[0].ID, page.Items[1].ID, ids[2], ids[1])
	}
}

// TestInsertURLIfNewMD5Dedupe pins the cj_history fingerprint dedupe over
// GormStore: the same URL inserts one cj_content row and one cj_history row.
func TestInsertURLIfNewMD5Dedupe(t *testing.T) {
	db := openMigratedDB(t)
	svc := cjnode.NewContentService(cjstore.NewGormStore(db), nil)
	ctx := context.Background()

	svcNode := cjnode.NewNodeService(cjstore.NewGormStore(db))
	nodeID := seedNode(t, svcNode, validNodeWrite())

	ok, err := svc.IngestURL(ctx, nodeID, "http://src.example/1.html", "one")
	if err != nil || !ok {
		t.Fatalf("IngestURL(first) = (%v, %v), want (true, nil)", ok, err)
	}
	ok, err = svc.IngestURL(ctx, nodeID, "http://src.example/1.html", "one (dup)")
	if err != nil || ok {
		t.Fatalf("IngestURL(md5 hit) = (%v, %v), want (false, nil)", ok, err)
	}

	var contentCount, historyCount int64
	if err := db.Model(&cjstore.CjContentModel{}).Count(&contentCount).Error; err != nil {
		t.Fatalf("count content: %v", err)
	}
	if err := db.Model(&cjstore.CjHistoryModel{}).Count(&historyCount).Error; err != nil {
		t.Fatalf("count history: %v", err)
	}
	if contentCount != 1 {
		t.Fatalf("cj_content rows = %d, want 1 (md5 hit duplicated the URL)", contentCount)
	}
	if historyCount != 1 {
		t.Fatalf("cj_history rows = %d, want 1", historyCount)
	}
}

// TestThreeStageConditional pins the 1→2→3 conditional updates over GormStore:
// first application wins, re-delivery (or a wrong-state row) is a no-op.
func TestThreeStageConditional(t *testing.T) {
	db := openMigratedDB(t)
	store := cjstore.NewGormStore(db)
	svc := cjnode.NewContentService(store, nil)
	ctx := context.Background()

	svcNode := cjnode.NewNodeService(store)
	nodeID := seedNode(t, svcNode, validNodeWrite())

	ok, err := svc.IngestURL(ctx, nodeID, "http://src.example/1.html", "one")
	if err != nil || !ok {
		t.Fatalf("IngestURL = (%v, %v), want (true, nil)", ok, err)
	}
	ids, err := store.ListContentIDs(ctx, nodeID, cjnode.StatusPendingContent, 10)
	if err != nil || len(ids) != 1 {
		t.Fatalf("ListContentIDs = (%v, %v), want 1 id", ids, err)
	}
	id := ids[0]

	// 1→2 applies once.
	data := map[string]any{"title": "t", "content": "c"}
	ok, err = svc.AdvanceContent(ctx, id, data)
	if err != nil || !ok {
		t.Fatalf("AdvanceContent(first) = (%v, %v), want (true, nil)", ok, err)
	}
	row, _ := store.FindContent(ctx, id)
	if row.Status != cjnode.StatusPendingPublish || row.Data["title"] != "t" {
		t.Fatalf("AdvanceContent did not advance: %+v", row)
	}
	ok, err = svc.AdvanceContent(ctx, id, data)
	if err != nil || ok {
		t.Fatalf("AdvanceContent(replay) = (%v, %v), want (false, nil)", ok, err)
	}

	// 2→3 applies once; a wrong-state (1) row never skips the 2→3 guard.
	ok, err = svc.CompleteContent(ctx, id)
	if err != nil || !ok {
		t.Fatalf("CompleteContent(first) = (%v, %v), want (true, nil)", ok, err)
	}
	ok, err = svc.CompleteContent(ctx, id)
	if err != nil || ok {
		t.Fatalf("CompleteContent(replay) = (%v, %v), want (false, nil)", ok, err)
	}
}

// TestNodeDeleteCascade pins the node-delete cascade over GormStore: deleting a
// node removes its cj_content rows and their cj_history fingerprints in one
// transaction, and a second delete is ErrNotFound.
func TestNodeDeleteCascade(t *testing.T) {
	db := openMigratedDB(t)
	store := cjstore.NewGormStore(db)
	nodeSvc := cjnode.NewNodeService(store)
	contentSvc := cjnode.NewContentService(store, nil)
	ctx := context.Background()

	nodeID := seedNode(t, nodeSvc, validNodeWrite())
	if _, err := contentSvc.IngestURL(ctx, nodeID, "http://src.example/1.html", "one"); err != nil {
		t.Fatalf("IngestURL: %v", err)
	}
	if _, err := contentSvc.IngestURL(ctx, nodeID, "http://src.example/2.html", "two"); err != nil {
		t.Fatalf("IngestURL: %v", err)
	}

	if err := nodeSvc.Delete(ctx, nodeID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	var contentCount, historyCount int64
	db.Model(&cjstore.CjContentModel{}).Where("node_id = ?", nodeID).Count(&contentCount)
	db.Model(&cjstore.CjHistoryModel{}).Count(&historyCount)
	if contentCount != 0 {
		t.Fatalf("cj_content rows after node delete = %d, want 0", contentCount)
	}
	if historyCount != 0 {
		t.Fatalf("cj_history rows after node delete = %d, want 0 (cascade missed)", historyCount)
	}
	if err := nodeSvc.Delete(ctx, nodeID); !errors.Is(err, cjnode.ErrNotFound) {
		t.Fatalf("Delete(again) err = %v, want ErrNotFound", err)
	}
}

// TestDeleteContentCascade pins the content-delete history cascade: deleting a
// content row frees its URL (re-collectable) but not unrelated fingerprints.
func TestDeleteContentCascade(t *testing.T) {
	db := openMigratedDB(t)
	store := cjstore.NewGormStore(db)
	nodeSvc := cjnode.NewNodeService(store)
	contentSvc := cjnode.NewContentService(store, nil)
	ctx := context.Background()

	nodeID := seedNode(t, nodeSvc, validNodeWrite())
	if _, err := contentSvc.IngestURL(ctx, nodeID, "http://a.example/1", "one"); err != nil {
		t.Fatalf("IngestURL 1: %v", err)
	}
	if _, err := contentSvc.IngestURL(ctx, nodeID, "http://a.example/2", "two"); err != nil {
		t.Fatalf("IngestURL 2: %v", err)
	}
	ids, _ := store.ListContentIDs(ctx, nodeID, cjnode.StatusPendingContent, 10)
	if len(ids) != 2 {
		t.Fatalf("content ids = %v, want 2", ids)
	}

	n, err := contentSvc.DeleteContent(ctx, nodeID, ids[:1], false)
	if err != nil || n != 1 {
		t.Fatalf("DeleteContent = (%d, %v), want (1, nil)", n, err)
	}

	// The deleted URL is freed, the other is still fingerprinted.
	ok, _ := contentSvc.IngestURL(ctx, nodeID, "http://a.example/1", "again")
	if !ok {
		t.Fatalf("deleted URL not re-collectable (history not cascaded)")
	}
	ok, _ = contentSvc.IngestURL(ctx, nodeID, "http://a.example/2", "again")
	if ok {
		t.Fatalf("undeleted URL freed (history over-deleted)")
	}

	// all=true clears the remainder (the re-ingested URL 1 row plus URL 2).
	n, err = contentSvc.DeleteContent(ctx, nodeID, nil, true)
	if err != nil || n != 2 {
		t.Fatalf("DeleteContent(all) = (%d, %v), want (2, nil)", n, err)
	}
	var remain int64
	db.Model(&cjstore.CjContentModel{}).Where("node_id = ?", nodeID).Count(&remain)
	if remain != 0 {
		t.Fatalf("content rows after all delete = %d, want 0", remain)
	}
	var historyRemain int64
	db.Model(&cjstore.CjHistoryModel{}).Count(&historyRemain)
	if historyRemain != 0 {
		t.Fatalf("history rows after all delete = %d, want 0", historyRemain)
	}
}

// TestGormStoreD10G06 reproduces the D10 G06 acceptance assertions over the
// GORM adapter: an over-limit numbered node is rejected at save, an md5-hit URL
// is not duplicated into cj_content, and a batch publish silently ignores a
// missing / foreign / wrong-state id.
func TestGormStoreD10G06(t *testing.T) {
	db := openMigratedDB(t)
	store := cjstore.NewGormStore(db)
	ctx := context.Background()

	t.Run("list_pages_over_limit_save_422", func(t *testing.T) {
		svc := cjnode.NewNodeService(store)
		w := validNodeWrite()
		w.SourceType = intPtr(1)
		w.PagesizeStart = intPtr(1)
		w.PagesizeEnd = intPtr(cjnode.MaxListPages + 1)
		w.ParNum = intPtr(1)
		if _, err := svc.Create(ctx, w); !errors.Is(err, cjnode.ErrListPagesOverLimit) {
			t.Fatalf("Create(over limit) err = %v, want ErrListPagesOverLimit", err)
		}
		var total int64
		db.Model(&cjstore.CjNodeModel{}).Count(&total)
		if total != 0 {
			t.Fatalf("over-limit create persisted %d row(s), want 0", total)
		}
	})

	t.Run("md5_hit_no_duplicate_cj_content", func(t *testing.T) {
		nodeSvc := cjnode.NewNodeService(store)
		contentSvc := cjnode.NewContentService(store, nil)
		nodeID := seedNode(t, nodeSvc, validNodeWrite())
		ok, _ := contentSvc.IngestURL(ctx, nodeID, "http://src.example/1.html", "one")
		if !ok {
			t.Fatalf("first IngestURL not inserted")
		}
		ok, _ = contentSvc.IngestURL(ctx, nodeID, "http://src.example/1.html", "dup")
		if ok {
			t.Fatalf("md5 hit re-inserted the URL")
		}
		var total int64
		db.Model(&cjstore.CjContentModel{}).Where("node_id = ?", nodeID).Count(&total)
		if total != 1 {
			t.Fatalf("cj_content total = %d, want 1", total)
		}
	})

	t.Run("batch_publish_ignores_missing_id", func(t *testing.T) {
		q := &recQueue{}
		nodeSvc := cjnode.NewNodeService(store)
		contentSvc := cjnode.NewContentService(store, q)
		nodeID := seedNode(t, nodeSvc, validNodeWrite())

		// Two pending-publish rows owned by the node, one wrong-state and one
		// foreign row.
		db.Create(&cjstore.CjContentModel{NodeID: nodeID, Status: cjnode.StatusPendingPublish, URL: "http://a", Title: "a"})
		db.Create(&cjstore.CjContentModel{NodeID: nodeID, Status: cjnode.StatusPendingPublish, URL: "http://b", Title: "b"})
		db.Create(&cjstore.CjContentModel{NodeID: nodeID, Status: cjnode.StatusPendingContent, URL: "http://c", Title: "c"})
		db.Create(&cjstore.CjContentModel{NodeID: nodeID + 999, Status: cjnode.StatusPendingPublish, URL: "http://d", Title: "d"})

		var all []int64
		db.Model(&cjstore.CjContentModel{}).Where("node_id = ?", nodeID).Order("id ASC").Pluck("id", &all)

		n, err := contentSvc.StartPublish(ctx, nodeID, []int64{all[0], all[1], all[2], 999999})
		if err != nil {
			t.Fatalf("StartPublish: %v", err)
		}
		if n != 2 {
			t.Fatalf("StartPublish = %d jobs, want 2 (missing/foreign/wrong-state silently ignored)", n)
		}
		if !reflect.DeepEqual(q.publish, []int64{all[0], all[1]}) {
			t.Fatalf("publish jobs = %v, want %v", q.publish, []int64{all[0], all[1]})
		}
	})
}

// TestInsertURLIfNewConcurrent pins the md5-claim atomicity under real
// cross-connection concurrency: N goroutines inserting the same URL produce
// exactly one cj_content row and one cj_history row.
func TestInsertURLIfNewConcurrent(t *testing.T) {
	db := openMigratedDB(t)
	store := cjstore.NewGormStore(db)
	ctx := context.Background()

	nodeSvc := cjnode.NewNodeService(store)
	nodeID := seedNode(t, nodeSvc, validNodeWrite())

	const workers = 8
	var wg sync.WaitGroup
	results := make([]bool, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			// Each goroutine gets its own store over the shared db.
			ok, err := cjstore.NewGormStore(db).InsertURLIfNew(ctx, nodeID, "http://src.example/same.html", "same")
			if err != nil {
				t.Errorf("InsertURLIfNew (worker %d): %v", i, err)
				return
			}
			results[i] = ok
		}(i)
	}
	wg.Wait()

	successes := 0
	for _, ok := range results {
		if ok {
			successes++
		}
	}
	if successes != 1 {
		t.Fatalf("successful inserts = %d, want exactly 1", successes)
	}
	var contentCount, historyCount int64
	db.Model(&cjstore.CjContentModel{}).Where("node_id = ?", nodeID).Count(&contentCount)
	db.Model(&cjstore.CjHistoryModel{}).Count(&historyCount)
	if contentCount != 1 || historyCount != 1 {
		t.Fatalf("rows after concurrency = (content %d, history %d), want (1, 1)", contentCount, historyCount)
	}
}

// TestListContentFiltersAndOrder pins ListContent status filtering and
// newest-first ordering over GormStore.
func TestListContentFiltersAndOrder(t *testing.T) {
	db := openMigratedDB(t)
	store := cjstore.NewGormStore(db)
	nodeSvc := cjnode.NewNodeService(store)
	contentSvc := cjnode.NewContentService(store, nil)
	ctx := context.Background()

	nodeID := seedNode(t, nodeSvc, validNodeWrite())
	if _, err := contentSvc.IngestURL(ctx, nodeID, "http://a.example/1", "one"); err != nil {
		t.Fatalf("IngestURL 1: %v", err)
	}
	if _, err := contentSvc.IngestURL(ctx, nodeID, "http://a.example/2", "two"); err != nil {
		t.Fatalf("IngestURL 2: %v", err)
	}
	ids, _ := store.ListContentIDs(ctx, nodeID, cjnode.StatusPendingContent, 10)
	if _, err := store.AdvanceContent(ctx, ids[0], map[string]any{"title": "t"}); err != nil {
		t.Fatalf("AdvanceContent: %v", err)
	}

	page, err := contentSvc.ListContent(ctx, nodeID, nil, 1, 10)
	if err != nil {
		t.Fatalf("ListContent: %v", err)
	}
	if page.Total != 2 {
		t.Fatalf("ListContent total = %d, want 2", page.Total)
	}
	// newest-first: ids[1] (status 1) before ids[0] (status 2, advanced).
	if page.Items[0].ID != ids[1] || page.Items[1].ID != ids[0] {
		t.Fatalf("ListContent order = [%d %d], want [%d %d]", page.Items[0].ID, page.Items[1].ID, ids[1], ids[0])
	}
	if page.Items[0].Status != "pending_content" || page.Items[1].Status != "pending_publish" {
		t.Fatalf("status labels = [%s %s], want [pending_content pending_publish]", page.Items[0].Status, page.Items[1].Status)
	}

	onlyPending, err := contentSvc.ListContent(ctx, nodeID, intPtr(cjnode.StatusPendingPublish), 1, 10)
	if err != nil {
		t.Fatalf("ListContent(filtered): %v", err)
	}
	if onlyPending.Total != 1 || onlyPending.Items[0].ID != ids[0] {
		t.Fatalf("filtered total = %d, want 1 (id %d)", onlyPending.Total, ids[0])
	}
}
