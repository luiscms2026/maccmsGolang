package siteimport

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sites"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newTestDB opens a temp-file SQLite database and auto-migrates the `site` and
// `domain` tables from the sites models. All data is synthetic and the file
// lives in t.TempDir().
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "siteimport.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	if err := db.AutoMigrate(&sites.Site{}, &sites.Domain{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	return db
}

func newTestStore(t *testing.T) Store { return NewStore(newTestDB(t)) }

func int64p(v int64) *int64 { return &v }

func mustCreateSite(t *testing.T, store Store, s sites.Site) sites.Site {
	t.Helper()
	created, err := store.CreateSite(context.Background(), &s)
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	return *created
}

func mustBind(t *testing.T, store Store, domain, bindType string, siteID *int64) {
	t.Helper()
	if _, err := store.CreateDomain(context.Background(), &sites.Domain{
		Domain:   domain,
		BindType: bindType,
		BindID:   siteID,
		Status:   1,
		Sort:     0,
	}); err != nil {
		t.Fatalf("bind %s: %v", domain, err)
	}
}

// fakeInvalidator records Invalidate calls.
type fakeInvalidator struct {
	mu    sync.Mutex
	calls int
	err   error
}

func (f *fakeInvalidator) Invalidate(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return f.err
}

func (f *fakeInvalidator) Calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func repeatedLines(n int) string {
	return strings.TrimSuffix(strings.Repeat("x.example$Site\n", n), "\n")
}

func TestCheckUploadFile(t *testing.T) {
	cases := []struct {
		name      string
		extension string
		size      int64
		wantCode  string
	}{
		{"ok", "txt", MaxFileSize, ""},
		{"ok uppercase ext", "TXT", 1, ""},
		{"ok leading dot", ".txt", 1, ""},
		{"wrong ext", "php", 1, CodeUploadExtForbidden},
		{"oversize", "txt", MaxFileSize + 1, CodeUploadTooLarge},
		{"wrong ext and oversize -> ext first", "php", MaxFileSize + 1, CodeUploadExtForbidden},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := CheckUploadFile(c.extension, c.size)
			if got := Code(err); got != c.wantCode {
				t.Fatalf("CheckUploadFile(%q,%d) code = %q, want %q", c.extension, c.size, got, c.wantCode)
			}
		})
	}
}

func TestExport(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	svc := NewSiteImportExportService(store, nil)

	a := mustCreateSite(t, store, sites.Site{
		Name: "主站", Keywords: "kw1", Description: "d1",
		TemplateDir: "default", HTMLDir: "html", AdsDir: "ads",
		MapDir: "map", MobTemplateDir: "mobile", Status: 1, Sort: 0,
	})
	mustBind(t, store, "pc.example", bindTypeSite, &a.ID)
	mustBind(t, store, "wap.example", bindTypeMobile, &a.ID)

	// Second site, all-empty text fields, no bound domains.
	mustCreateSite(t, store, sites.Site{Name: "Second", Status: 1, Sort: 5})

	got, err := svc.Export(ctx)
	if err != nil {
		t.Fatalf("export: %v", err)
	}

	want := strings.Join([]string{
		"pc.example", "主站", "kw1", "d1", "default", "html", "ads", "map", "mobile", "wap.example",
	}, "$") + "\n" +
		strings.Join([]string{"", "Second", "", "", "", "", "", "", "", ""}, "$") + "\n"

	if got != want {
		t.Fatalf("export = %q, want %q", got, want)
	}
}

func TestPreviewReplaceListsDeletions(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	svc := NewSiteImportExportService(store, nil)

	a := mustCreateSite(t, store, sites.Site{Name: "SiteA", Status: 1, Sort: 0})
	mustBind(t, store, "a.example", bindTypeSite, &a.ID)
	mustBind(t, store, "awap.example", bindTypeMobile, &a.ID)
	b := mustCreateSite(t, store, sites.Site{Name: "SiteB", Status: 1, Sort: 0})
	mustBind(t, store, "b.example", bindTypeSite, &b.ID)

	res, err := svc.Preview(ctx, "b.example$B2", ModeReplace)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if res.Mode != ModeReplace || res.TotalLines != 1 {
		t.Fatalf("mode/total_lines = %q/%d, want replace/1", res.Mode, res.TotalLines)
	}
	if len(res.Deletions) != 1 {
		t.Fatalf("deletions = %d, want 1", len(res.Deletions))
	}
	d := res.Deletions[0]
	if d.SiteID != a.ID || d.Name != "SiteA" {
		t.Fatalf("deletion = %+v, want site %d SiteA", d, a.ID)
	}
	// bind_type ASC → mobile before site.
	if len(d.Domains) != 2 ||
		d.Domains[0] != (DomainBinding{"awap.example", "mobile"}) ||
		d.Domains[1] != (DomainBinding{"a.example", "site"}) {
		t.Fatalf("deletion domains = %+v", d.Domains)
	}

	// Preview must not write: site A still present.
	if found, _ := store.FindSite(ctx, a.ID); found == nil {
		t.Fatalf("preview deleted site A (must be read-only)")
	}
}

func TestPreviewMergeNoDeletions(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	svc := NewSiteImportExportService(store, nil)

	a := mustCreateSite(t, store, sites.Site{Name: "SiteA", Status: 1, Sort: 0})
	mustBind(t, store, "a.example", bindTypeSite, &a.ID)

	res, err := svc.Preview(ctx, "other.example$Other", ModeMerge)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if len(res.Deletions) != 0 {
		t.Fatalf("merge deletions = %d, want 0", len(res.Deletions))
	}
	if found, _ := store.FindSite(ctx, a.ID); found == nil {
		t.Fatalf("site A missing after merge preview")
	}
}

func TestPreviewAndImportRejectInvalidMode(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	svc := NewSiteImportExportService(store, nil)

	if _, err := svc.Preview(ctx, "x.example$X", "bogus"); !errors.Is(err, ErrValidationFailed) || Code(err) != CodeValidationFailed {
		t.Fatalf("preview invalid mode err = %v code=%q", err, Code(err))
	}
	if _, err := svc.Import(ctx, "x.example$X", "bogus"); !errors.Is(err, ErrValidationFailed) || Code(err) != CodeValidationFailed {
		t.Fatalf("import invalid mode err = %v code=%q", err, Code(err))
	}
}

func TestTooManyLines(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	svc := NewSiteImportExportService(store, nil)

	if _, err := svc.Preview(ctx, repeatedLines(MaxLines+1), ModeReplace); !errors.Is(err, ErrSiteImportTooManyLines) || Code(err) != CodeSiteImportTooManyLines {
		t.Fatalf("preview too-many-lines err = %v code=%q", err, Code(err))
	}
	if _, err := svc.Import(ctx, repeatedLines(MaxLines+1), ModeReplace); !errors.Is(err, ErrSiteImportTooManyLines) || Code(err) != CodeSiteImportTooManyLines {
		t.Fatalf("import too-many-lines err = %v code=%q", err, Code(err))
	}

	// Exactly MaxLines is allowed; 5000 identical lines dedupe to 1 row.
	res, err := svc.Preview(ctx, repeatedLines(MaxLines), ModeMerge)
	if err != nil {
		t.Fatalf("preview at MaxLines: %v", err)
	}
	if res.TotalLines != MaxLines || len(res.Rows) != 1 || len(res.DuplicateLines) != MaxLines-1 {
		t.Fatalf("at MaxLines: total=%d rows=%d dups=%d, want %d/1/%d",
			res.TotalLines, len(res.Rows), len(res.DuplicateLines), MaxLines, MaxLines-1)
	}
}

func TestPreviewConflictReasons(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	svc := NewSiteImportExportService(store, nil)

	// domain bound to a non-site target → occupied.
	mustBind(t, store, "occupied.example", "type", int64p(1))

	content := strings.Join([]string{
		"!!not a domain!!$Bad",                           // site_url_invalid
		"same.example$S$kw$d$t$h$ads$map$m$same.example", // same pc/wap
		"occupied.example$Occ",                           // site_url_domain_occupied
		"badname.example$$$$$$$$$",                       // empty name → validation_failed
	}, "\n")

	res, err := svc.Preview(ctx, content, ModeMerge)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if len(res.Rows) != 4 {
		t.Fatalf("rows = %d, want 4", len(res.Rows))
	}
	wantReasons := []string{
		reasonSiteURLInvalid,
		reasonSameDomain,
		reasonSiteURLDomainOccupied,
		CodeValidationFailed,
	}
	for i, want := range wantReasons {
		r := res.Rows[i]
		if r.Action != ActionConflict || r.ConflictReason == nil || *r.ConflictReason != want {
			t.Fatalf("row %d = action %q reason %v, want conflict/%q", i, r.Action, r.ConflictReason, want)
		}
		if r.SiteID != nil {
			t.Fatalf("row %d site_id = %v, want nil", i, *r.SiteID)
		}
	}
}

func TestImportCreateUpdateConflictSkip(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	inv := &fakeInvalidator{}
	svc := NewSiteImportExportService(store, inv)

	b := mustCreateSite(t, store, sites.Site{Name: "SiteB", Status: 1, Sort: 0})
	mustBind(t, store, "b.example", bindTypeSite, &b.ID)

	content := strings.Join([]string{
		"new.example$NewSite",
		"b.example$SiteB-updated",
		"!!bad!!$Skipped",
	}, "\n")

	res, err := svc.Import(ctx, content, ModeMerge)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if res.Created != 1 || res.Updated != 1 || res.Skipped != 1 || res.Deleted != 0 {
		t.Fatalf("counts = created:%d updated:%d skipped:%d deleted:%d, want 1/1/1/0",
			res.Created, res.Updated, res.Skipped, res.Deleted)
	}
	if len(res.Conflicts) != 1 || res.Conflicts[0].Reason != reasonSiteURLInvalid || res.Conflicts[0].Line != 3 {
		t.Fatalf("conflicts = %+v", res.Conflicts)
	}

	// created site + its PC binding.
	nd, err := store.FindDomainByName(ctx, "new.example")
	if err != nil || nd == nil {
		t.Fatalf("new.example domain = %v, %v", nd, err)
	}
	if nd.BindType != bindTypeSite || nd.BindID == nil {
		t.Fatalf("new.example binding = %+v", nd)
	}
	ns, err := store.FindSite(ctx, *nd.BindID)
	if err != nil || ns == nil || ns.Name != "NewSite" {
		t.Fatalf("new site = %+v, %v (want name NewSite)", ns, err)
	}

	// updated site.
	bs, err := store.FindSite(ctx, b.ID)
	if err != nil || bs == nil || bs.Name != "SiteB-updated" {
		t.Fatalf("updated site B = %+v, %v (want name SiteB-updated)", bs, err)
	}

	if inv.Calls() != 1 {
		t.Fatalf("invalidate calls = %d, want 1", inv.Calls())
	}
}

func TestImportReplaceDeletesUnmentioned(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	svc := NewSiteImportExportService(store, nil)

	a := mustCreateSite(t, store, sites.Site{Name: "SiteA", Status: 1, Sort: 0})
	mustBind(t, store, "a.example", bindTypeSite, &a.ID)
	mustBind(t, store, "awap.example", bindTypeMobile, &a.ID)
	b := mustCreateSite(t, store, sites.Site{Name: "SiteB", Status: 1, Sort: 0})
	mustBind(t, store, "b.example", bindTypeSite, &b.ID)

	res, err := svc.Import(ctx, "b.example$SiteB-updated", ModeReplace)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if res.Deleted != 1 || res.Updated != 1 {
		t.Fatalf("deleted/updated = %d/%d, want 1/1", res.Deleted, res.Updated)
	}
	if len(res.Deletions) != 1 || res.Deletions[0].SiteID != a.ID {
		t.Fatalf("deletions = %+v", res.Deletions)
	}

	// Site A and its bound domains are gone (same transaction).
	if found, _ := store.FindSite(ctx, a.ID); found != nil {
		t.Fatalf("site A survived replace delete")
	}
	if d, _ := store.FindDomainByName(ctx, "a.example"); d != nil {
		t.Fatalf("a.example survived replace delete")
	}
	if d, _ := store.FindDomainByName(ctx, "awap.example"); d != nil {
		t.Fatalf("awap.example survived replace delete")
	}
	// Site B kept and updated.
	bs, _ := store.FindSite(ctx, b.ID)
	if bs == nil || bs.Name != "SiteB-updated" {
		t.Fatalf("site B = %+v, want updated", bs)
	}
}

func TestImportMergeKeepsUnmentioned(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	svc := NewSiteImportExportService(store, nil)

	a := mustCreateSite(t, store, sites.Site{Name: "SiteA", Status: 1, Sort: 0})
	mustBind(t, store, "a.example", bindTypeSite, &a.ID)

	res, err := svc.Import(ctx, "other.example$Other", ModeMerge)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if res.Deleted != 0 {
		t.Fatalf("merge deleted = %d, want 0", res.Deleted)
	}
	if found, _ := store.FindSite(ctx, a.ID); found == nil {
		t.Fatalf("site A missing after merge import")
	}
}

// lyingStore lies about one domain's existence during plan(), forcing a create
// whose domain-binding insert then hits the real uk_domain unique index.
type lyingStore struct {
	Store
	lieDomain string
}

func (l *lyingStore) FindDomainByName(ctx context.Context, name string) (*sites.Domain, error) {
	if name == l.lieDomain {
		return nil, nil
	}
	return l.Store.FindDomainByName(ctx, name)
}

func TestImportRollbackOnFailure(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	real := NewStore(db)

	// occupied.example already bound to a non-site target; plan() is lied to,
	// so import attempts to re-create it and must hit the unique index.
	if err := db.Create(&sites.Domain{Domain: "occupied.example", BindType: "type", BindID: int64p(1), Status: 1, Sort: 0}).Error; err != nil {
		t.Fatalf("seed occupied domain: %v", err)
	}

	store := &lyingStore{Store: real, lieDomain: "occupied.example"}
	svc := NewSiteImportExportService(store, nil)

	_, err := svc.Import(ctx, "new1.example$Site1\noccupied.example$Site2", ModeReplace)
	if !errors.Is(err, sites.ErrDomainDuplicate) {
		t.Fatalf("import err = %v, want sites.ErrDomainDuplicate", err)
	}

	// The whole batch rolled back: no partial site or new1.example row.
	var siteCount int64
	if err := db.Model(&sites.Site{}).Count(&siteCount).Error; err != nil {
		t.Fatalf("count sites: %v", err)
	}
	if siteCount != 0 {
		t.Fatalf("site count after failed import = %d, want 0 (rollback)", siteCount)
	}
	var new1 int64
	db.Model(&sites.Domain{}).Where("domain = ?", "new1.example").Count(&new1)
	if new1 != 0 {
		t.Fatalf("new1.example survived failed import, want 0 (rollback)")
	}
	var occ int64
	db.Model(&sites.Domain{}).Where("domain = ?", "occupied.example").Count(&occ)
	if occ != 1 {
		t.Fatalf("occupied.example count = %d, want 1 (untouched)", occ)
	}
}

// TestD05 is the domain acceptance entry for the site import/export slice
// (docs/AGENTS.md requires a TestDxx entry). It maps the three v11 trace
// entries this task covers onto the detailed scenario tests below, so
// `go test -run '^TestD05$'` exercises every acceptance assertion without a
// no-op parent:
//
//	V14792  POST /admin/sites/import/preview  (parse/validate, deletions, upload shape, mode)
//	V14848  POST /admin/sites/import          (upsert+delete transaction, rollback, line cap)
//	V14906  GET  /admin/sites/export          (10-segment text)
func TestD05(t *testing.T) {
	t.Run("V14792", func(t *testing.T) {
		TestPreviewReplaceListsDeletions(t)
		TestPreviewMergeNoDeletions(t)
		TestPreviewConflictReasons(t)
		TestPreviewResultJSONShape(t)
		TestCheckUploadFile(t)
		TestPreviewAndImportRejectInvalidMode(t)
	})
	t.Run("V14848", func(t *testing.T) {
		TestImportCreateUpdateConflictSkip(t)
		TestImportReplaceDeletesUnmentioned(t)
		TestImportMergeKeepsUnmentioned(t)
		TestImportRollbackOnFailure(t)
		TestTooManyLines(t)
		TestPreviewAndImportRejectInvalidMode(t)
	})
	t.Run("V14906", func(t *testing.T) {
		TestExport(t)
	})
}

func TestPreviewResultJSONShape(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	svc := NewSiteImportExportService(store, nil)

	b := mustCreateSite(t, store, sites.Site{Name: "SiteB", Status: 1, Sort: 0})
	mustBind(t, store, "b.example", bindTypeSite, &b.ID)

	res, err := svc.Preview(ctx, "new.example$New\nb.example$B2\n!!bad!!$X", ModeReplace)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if len(res.Rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(res.Rows))
	}
	if res.Rows[0].Action != ActionCreate || res.Rows[0].SiteID != nil || res.Rows[0].ConflictReason != nil {
		t.Fatalf("row0 = %+v, want create with null site_id/reason", res.Rows[0])
	}
	if res.Rows[1].Action != ActionUpdate || res.Rows[1].SiteID == nil || *res.Rows[1].SiteID != b.ID {
		t.Fatalf("row1 = %+v, want update with site_id=%d", res.Rows[1], b.ID)
	}
	if res.Rows[2].Action != ActionConflict || res.Rows[2].ConflictReason == nil || *res.Rows[2].ConflictReason != reasonSiteURLInvalid {
		t.Fatalf("row2 = %+v, want conflict/site_url_invalid", res.Rows[2])
	}

	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(raw)
	for _, key := range []string{`"mode"`, `"total_lines"`, `"rows"`, `"duplicate_lines"`, `"deletions"`, `"site_url"`, `"site_id"`, `"conflict_reason"`} {
		if !strings.Contains(s, key) {
			t.Fatalf("marshaled JSON missing %s: %s", key, s)
		}
	}
	if !strings.Contains(s, `"site_id":null`) {
		t.Fatalf("create/conflict rows must emit null site_id: %s", s)
	}
	if !strings.Contains(s, `"conflict_reason":null`) {
		t.Fatalf("non-conflict rows must emit null conflict_reason: %s", s)
	}
}
