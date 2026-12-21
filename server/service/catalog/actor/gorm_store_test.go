package actor

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newTestDB opens a temp-file SQLite database and auto-migrates the actor /
// type tables from the GORM models. All data is synthetic and the file lives
// in t.TempDir(). SQLite stands in for the real MySQL 8.4 table here only to
// exercise the adapter's query/transaction shape; the owned DDL stays with
// server/service/schema/actor (MySQL).
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "actor.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&actorRow{}, &typeRow{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	return db
}

func seedType(t *testing.T, db *gorm.DB, id int32, mid int8, pid int32) {
	t.Helper()
	if err := db.Create(&typeRow{ID: id, Mid: mid, Pid: pid}).Error; err != nil {
		t.Fatalf("seed type: %v", err)
	}
}

func TestGormStoreCRUDRoundTrip(t *testing.T) {
	db := newTestDB(t)
	seedType(t, db, 100, MID, 50)
	store := NewGormStore(db)
	types := NewTypeLookup(db)
	m := NewManager(store, WithNow(fixedNow), WithTypes(types))
	ctx := context.Background()

	created, err := m.Create(ctx, Input{TypeID: Some[int32](100), Name: Some(" 张三 "), En: Some("zhangsan"), Status: Some[int8](1)})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if created.ID != 1 || created.Name != "张三" || created.TypeID != 100 || created.TypeID1 != 50 {
		t.Fatalf("Create = %+v, want id=1 name=张三 type=100/50", created)
	}

	// Read back through Detail.
	got, err := m.Detail(ctx, 1)
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}
	if got.En != "zhangsan" || got.Status != 1 {
		t.Fatalf("Detail = %+v", got)
	}

	// Update a subset of fields; unsubmitted fields keep their values.
	updated, err := m.Update(ctx, 1, Input{Name: Some("李四"), Status: Some[int8](0)})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.Name != "李四" || updated.Status != 0 || updated.En != "zhangsan" || updated.TypeID != 100 {
		t.Fatalf("Update = %+v", updated)
	}

	// List reflects the single visible row with pagination.
	items, total, err := m.List(ctx, Filter{}, Query{Page: 1, PerPage: 20})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if total != 1 || len(items) != 1 || items[0].Name != "李四" {
		t.Fatalf("List = %+v total=%d", items, total)
	}
}

func TestGormStoreListFilters(t *testing.T) {
	db := newTestDB(t)
	seedType(t, db, 100, MID, 0)
	seedType(t, db, 101, MID, 100)
	store := NewGormStore(db)
	m := NewManager(store, WithNow(fixedNow), WithTypes(NewTypeLookup(db)))
	ctx := context.Background()

	for i, spec := range []struct {
		name    string
		typeID  int32
		status  int8
		level   int8
		pic     string
		en      string
		recycle bool
	}{
		{"alpha", 100, 1, 2, "", "alpha-en", false},
		{"beta", 101, 0, 3, "https://x/b.jpg", "beta-en", false},
		{"gamma", 100, 1, 2, "", "gamma-en", true},
	} {
		upd := fixedNow().Add(time.Duration(i) * time.Minute)
		a := &Actor{
			TypeID:    spec.typeID,
			TypeID1:   0,
			Name:      spec.name,
			En:        spec.en,
			Status:    spec.status,
			Level:     spec.level,
			Pic:       spec.pic,
			UpdatedAt: upd,
		}
		if spec.recycle {
			a.RecycledAt = at(upd)
		}
		if _, err := store.Create(ctx, a); err != nil {
			t.Fatalf("seed actor %s: %v", spec.name, err)
		}
	}

	// type_id filter matches type_id OR type_id_1 (id 100 → alpha + gamma).
	items, total, err := m.List(ctx, Filter{TypeID: ptrInt32(100)}, Query{})
	if err != nil {
		t.Fatalf("List(type_id): %v", err)
	}
	if total != 1 || items[0].Name != "alpha" {
		t.Fatalf("type_id filter = %+v/%d, want [alpha]/1", items, total)
	}

	// pic=empty keeps only rows with no pic (alpha).
	items, total, _ = m.List(ctx, Filter{Pic: ptrString("empty")}, Query{})
	if total != 1 || items[0].Name != "alpha" {
		t.Fatalf("pic=empty filter = %+v/%d, want [alpha]/1", items, total)
	}

	// recycle=1 returns only the recycled row.
	items, total, _ = m.List(ctx, Filter{Recycle: true}, Query{})
	if total != 1 || items[0].Name != "gamma" {
		t.Fatalf("recycle filter = %+v/%d, want [gamma]/1", items, total)
	}
}

func TestGormStoreTypeLookupMissingAndWrongMid(t *testing.T) {
	db := newTestDB(t)
	seedType(t, db, 100, MID, 0)
	seedType(t, db, 300, 1, 0) // vod module

	m := NewManager(NewGormStore(db), WithNow(fixedNow), WithTypes(NewTypeLookup(db)))
	ctx := context.Background()

	// Missing type id -> actor_type_invalid.
	if _, err := m.Create(ctx, Input{TypeID: Some[int32](999), Name: Some("x")}); err == nil {
		t.Fatalf("Create(type_id=999) err = nil, want ErrTypeInvalid")
	}
	// Wrong mid -> actor_type_invalid.
	if _, err := m.Create(ctx, Input{TypeID: Some[int32](300), Name: Some("x")}); err == nil {
		t.Fatalf("Create(type_id=300) err = nil, want ErrTypeInvalid")
	}
}

func TestGormStoreUpdateMissingRow(t *testing.T) {
	db := newTestDB(t)
	m := NewManager(NewGormStore(db), WithNow(fixedNow))
	if _, err := m.Update(context.Background(), 999, Input{Name: Some("x")}); err == nil {
		t.Fatalf("Update(999) err = nil, want not_found")
	}
}
