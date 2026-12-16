package publiccategory

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// openTestDB opens a temp-file SQLite database and AutoMigrates the minimal
// read model this package's GormStore maps. The production live_category table
// is created by the integrator's migration path; here the model's own mapping
// is exercised against a real SQLite table.
func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "livecat.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&categoryModel{}); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	return db
}

// seedCategory inserts a live_category row with explicit values.
func seedCategory(t *testing.T, db *gorm.DB, id uint32, name, en, pic string, sort uint16, status uint8) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO live_category (id, name, en, pic, sort, status) VALUES (?, ?, ?, ?, ?, ?)`,
		id, name, en, pic, sort, status,
	).Error; err != nil {
		t.Fatalf("seed category %d: %v", id, err)
	}
}

// TestGormStoreListRaw verifies the GormStore returns every row (no visibility
// filter — that is the Service's job) with the six read columns mapped.
func TestGormStoreListRaw(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	seedCategory(t, db, 1, "央视", "cctv", "https://e/1.png", 30, 1)
	seedCategory(t, db, 2, "停用", "off", "https://e/2.png", 10, 0)

	rows, err := NewGormStore(db).List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("List returned %d rows, want 2 (store must not filter status)", len(rows))
	}
	// The raw rows carry sort/status; visibility/ordering are the service's.
	byID := map[uint32]CategoryRow{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	if r := byID[1]; r.Name != "央视" || r.En != "cctv" || r.Pic != "https://e/1.png" || r.Sort != 30 || r.Status != 1 {
		t.Fatalf("row 1 = %+v, want 央视/cctv/sort30/status1", r)
	}
	if r := byID[2]; r.Status != 0 || r.Sort != 10 {
		t.Fatalf("row 2 = %+v, want status0/sort10", r)
	}
}

// TestServiceOverGormStore drives the full Service over the GORM adapter:
// disabled categories are filtered, enabled ones are ordered sort ASC/id ASC,
// and the public items are trimmed to id/name/en/pic.
func TestServiceOverGormStore(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	seedCategory(t, db, 4, "港澳台", "gat", "https://e/4.png", 50, 1)
	seedCategory(t, db, 1, "央视", "cctv", "https://e/1.png", 10, 1)
	seedCategory(t, db, 3, "地方", "df", "https://e/3.png", 10, 1)
	seedCategory(t, db, 2, "停用", "off", "https://e/2.png", 0, 0)

	svc := New(NewGormStore(db), nil)

	page, err := svc.List(ctx, ListQuery{Page: 1, PerPage: 20})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if page.Total != 3 {
		t.Fatalf("total = %d, want 3 (disabled excluded)", page.Total)
	}
	if want := []uint32{1, 3, 4}; !reflect.DeepEqual(idsOf(page.Items), want) {
		t.Fatalf("ids = %v, want %v (sort ASC, id ASC)", idsOf(page.Items), want)
	}
	if page.Items[0].Name != "央视" || page.Items[0].En != "cctv" || page.Items[0].Pic != "https://e/1.png" {
		t.Fatalf("item[0] = %+v, want 央视/cctv/pic", page.Items[0])
	}
}
