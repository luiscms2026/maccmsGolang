package sites

import (
	"context"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newTestDB opens a temp-file SQLite database, auto-migrates the `domain` and
// `site` tables from the GORM models, and creates minimal `type`/`topic`
// tables (only the id column the bind-target existence check needs). All data
// is synthetic and the file lives in t.TempDir().
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "sites.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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

	if err := db.AutoMigrate(&Domain{}, &Site{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	for _, stmt := range []string{
		`CREATE TABLE type (id INTEGER PRIMARY KEY AUTOINCREMENT)`,
		`CREATE TABLE topic (id INTEGER PRIMARY KEY AUTOINCREMENT)`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}
	return db
}

// seedType / seedTopic insert a row into the minimal `type`/`topic` tables so
// the bind-target existence check can pass.
func seedType(t *testing.T, db *gorm.DB, id int64) {
	t.Helper()
	if err := db.Exec(`INSERT INTO type (id) VALUES (?)`, id).Error; err != nil {
		t.Fatalf("seed type %d: %v", id, err)
	}
}

func seedTopic(t *testing.T, db *gorm.DB, id int64) {
	t.Helper()
	if err := db.Exec(`INSERT INTO topic (id) VALUES (?)`, id).Error; err != nil {
		t.Fatalf("seed topic %d: %v", id, err)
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

// fakeCache is an in-memory Cache with optional failure injection.
type fakeCache struct {
	mu   sync.Mutex
	data map[string]string

	getErr, setErr, setnxErr, incrErr error
}

func newFakeCache() *fakeCache {
	return &fakeCache{data: make(map[string]string)}
}

func (f *fakeCache) Get(_ context.Context, key string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getErr != nil {
		return "", f.getErr
	}
	v, ok := f.data[key]
	if !ok {
		return "", ErrCacheMiss
	}
	return v, nil
}

func (f *fakeCache) Set(_ context.Context, key, value string, _ time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.setErr != nil {
		return f.setErr
	}
	f.data[key] = value
	return nil
}

func (f *fakeCache) SetNX(_ context.Context, key, value string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.setnxErr != nil {
		return f.setnxErr
	}
	if _, ok := f.data[key]; !ok {
		f.data[key] = value
	}
	return nil
}

func (f *fakeCache) Incr(_ context.Context, key string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.incrErr != nil {
		return 0, f.incrErr
	}
	v := 0
	if s, ok := f.data[key]; ok {
		v, _ = strconv.Atoi(s)
	}
	v++
	f.data[key] = strconv.Itoa(v)
	return int64(v), nil
}

// fakeSiteURLSource returns a fixed site.url.
type fakeSiteURLSource struct {
	url string
	err error
}

func (f *fakeSiteURLSource) SiteURL(context.Context) (string, error) {
	return f.url, f.err
}
