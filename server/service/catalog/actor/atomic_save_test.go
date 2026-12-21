package actor

import (
	"context"
	"errors"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/glebarez/sqlite"
)

// failingTaxonomyWriter wraps a real GORM taxonomy writer but fails the
// transaction-scoped write after the inner write, so the atomic-save test can
// prove the actor row is rolled back when the taxonomy write fails.
type failingTaxonomyWriter struct {
	inner *gormTaxonomyWriter
}

func (f *failingTaxonomyWriter) WriteActorTaxonomy(ctx context.Context, actorID int32, tags, classes []string, i18n []I18nRow) error {
	return f.inner.WriteActorTaxonomy(ctx, actorID, tags, classes, i18n)
}

func (f *failingTaxonomyWriter) WriteActorTaxonomyTx(ctx context.Context, tx *gorm.DB, actorID int32, tags, classes []string, i18n []I18nRow) error {
	if err := f.inner.WriteActorTaxonomyTx(ctx, tx, actorID, tags, classes, i18n); err != nil {
		return err
	}
	return errors.New("injected taxonomy failure")
}

// TestAtomicSaveRollsBackActorOnTaxonomyFailure locks P1-2: with a tx DB wired,
// a taxonomy write failure rolls back the actor row too (v11 single transaction).
func TestAtomicSaveRollsBackActorOnTaxonomyFailure(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for _, ddl := range []string{
		`CREATE TABLE actor (id INTEGER PRIMARY KEY AUTOINCREMENT, type_id INTEGER NOT NULL DEFAULT 0, type_id_1 INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', alias TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, is_locked INTEGER NOT NULL DEFAULT 0, letter TEXT NOT NULL DEFAULT '', sex TEXT NOT NULL DEFAULT '', color TEXT NOT NULL DEFAULT '', pic TEXT NOT NULL DEFAULT '', blurb TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', area TEXT NOT NULL DEFAULT '', height TEXT NOT NULL DEFAULT '', weight TEXT NOT NULL DEFAULT '', birthday TEXT NOT NULL DEFAULT '', birth_area TEXT NOT NULL DEFAULT '', blood TEXT NOT NULL DEFAULT '', starsign TEXT NOT NULL DEFAULT '', school TEXT NOT NULL DEFAULT '', works TEXT NOT NULL DEFAULT '', level INTEGER NOT NULL DEFAULT 0, hits INTEGER NOT NULL DEFAULT 0, hits_day INTEGER NOT NULL DEFAULT 0, hits_week INTEGER NOT NULL DEFAULT 0, hits_month INTEGER NOT NULL DEFAULT 0, score REAL NOT NULL DEFAULT 0, score_all INTEGER NOT NULL DEFAULT 0, score_num INTEGER NOT NULL DEFAULT 0, up INTEGER NOT NULL DEFAULT 0, down INTEGER NOT NULL DEFAULT 0, tpl TEXT NOT NULL DEFAULT '', jump_url TEXT NOT NULL DEFAULT '', content TEXT, hits_at DATETIME, made_at DATETIME, created_at DATETIME, updated_at DATETIME, recycled_at DATETIME)`,
		`CREATE TABLE type (id INTEGER PRIMARY KEY, mid INTEGER NOT NULL DEFAULT 0, pid INTEGER NOT NULL DEFAULT 0)`,
		`CREATE TABLE tag (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '', slug TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE class (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '', mid INTEGER NOT NULL DEFAULT 0)`,
		`CREATE TABLE content_tag (mid INTEGER NOT NULL, rid INTEGER NOT NULL, tag_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (mid, rid, tag_id))`,
		`CREATE TABLE content_class (mid INTEGER NOT NULL, rid INTEGER NOT NULL, class_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (mid, rid, class_id))`,
		`CREATE TABLE actor_i18n (actor_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', alias TEXT NOT NULL DEFAULT '', blurb TEXT NOT NULL DEFAULT '', content TEXT, area TEXT NOT NULL DEFAULT '', birth_area TEXT NOT NULL DEFAULT '', starsign TEXT NOT NULL DEFAULT '', school TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', works TEXT NOT NULL DEFAULT '', tag TEXT NOT NULL DEFAULT '', class TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, source TEXT NOT NULL DEFAULT 'manual', updated_at DATETIME, PRIMARY KEY (actor_id, lang))`,
	} {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("ddl: %v", err)
		}
	}
	if err := db.Exec(`INSERT INTO type (id, mid, pid) VALUES (100, 8, 0)`).Error; err != nil {
		t.Fatalf("seed type: %v", err)
	}

	store := NewGormStore(db)
	taxW := NewGormTaxonomyWriter(db).(*gormTaxonomyWriter)
	m := NewManager(store, WithTxDB(db), WithTaxonomy(&failingTaxonomyWriter{inner: taxW}), WithTypes(NewTypeLookup(db)))

	if _, err := m.Create(context.Background(), Input{TypeID: Some[int32](100), Name: Some("TxProbe"), Tags: []string{"a"}}); err == nil {
		t.Fatal("Create with failing taxonomy writer must return an error")
	}

	var n int64
	if err := db.Table("actor").Count(&n).Error; err != nil {
		t.Fatalf("count actor: %v", err)
	}
	if n != 0 {
		t.Fatalf("actor rows after failed atomic save = %d, want 0 (rolled back)", n)
	}
}
