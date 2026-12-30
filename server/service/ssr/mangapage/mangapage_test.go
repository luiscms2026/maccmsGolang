package mangapage

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var testTables = map[string]string{
	"manga": `CREATE TABLE manga (
		id INTEGER PRIMARY KEY AUTOINCREMENT, type_id INTEGER NOT NULL DEFAULT 0, type_id_1 INTEGER NOT NULL DEFAULT 0,
		name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0,
		letter TEXT NOT NULL DEFAULT '', color TEXT NOT NULL DEFAULT '', source_name TEXT NOT NULL DEFAULT '', author TEXT NOT NULL DEFAULT '',
		pic TEXT NOT NULL DEFAULT '', pic_thumb TEXT NOT NULL DEFAULT '', pic_slide TEXT NOT NULL DEFAULT '', blurb TEXT NOT NULL DEFAULT '',
		remarks TEXT NOT NULL DEFAULT '', jump_url TEXT NOT NULL DEFAULT '', level INTEGER NOT NULL DEFAULT 0, points INTEGER NOT NULL DEFAULT 0,
		points_detail INTEGER NOT NULL DEFAULT 0, up INTEGER NOT NULL DEFAULT 0, down INTEGER NOT NULL DEFAULT 0, hits INTEGER NOT NULL DEFAULT 0,
		hits_day INTEGER NOT NULL DEFAULT 0, hits_week INTEGER NOT NULL DEFAULT 0, hits_month INTEGER NOT NULL DEFAULT 0,
		score REAL NOT NULL DEFAULT 0, score_num INTEGER NOT NULL DEFAULT 0, pwd TEXT NOT NULL DEFAULT '', pwd_url TEXT NOT NULL DEFAULT '',
		content TEXT, serial TEXT NOT NULL DEFAULT '0', total INTEGER NOT NULL DEFAULT 0, chapter_from TEXT NOT NULL DEFAULT '',
		age_rating INTEGER NOT NULL DEFAULT 0, is_vip INTEGER NOT NULL DEFAULT 0, copyright_info TEXT NOT NULL DEFAULT '',
		created_at DATETIME, updated_at DATETIME, recycled_at DATETIME
	)`,
	"manga_i18n":    `CREATE TABLE manga_i18n (manga_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '', blurb TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', content TEXT, tag TEXT NOT NULL DEFAULT '', class TEXT NOT NULL DEFAULT '', PRIMARY KEY (manga_id, lang))`,
	"manga_chapter": `CREATE TABLE manga_chapter (id INTEGER PRIMARY KEY AUTOINCREMENT, manga_id INTEGER NOT NULL, sid INTEGER NOT NULL DEFAULT 0, nid INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', url TEXT NOT NULL DEFAULT '', pages TEXT)`,
	"content_tag":   `CREATE TABLE content_tag (mid INTEGER NOT NULL, rid INTEGER NOT NULL, tag_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (mid, rid, tag_id))`,
	"tag":           `CREATE TABLE tag (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '')`,
	"content_class": `CREATE TABLE content_class (mid INTEGER NOT NULL, rid INTEGER NOT NULL, class_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (mid, rid, class_id))`,
	"class":         `CREATE TABLE class (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '', mid INTEGER NOT NULL DEFAULT 0)`,
	"type":          `CREATE TABLE type (id INTEGER PRIMARY KEY AUTOINCREMENT, en TEXT NOT NULL DEFAULT '', name TEXT NOT NULL DEFAULT '')`,
	"type_i18n":     `CREATE TABLE type_i18n (type_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', PRIMARY KEY (type_id, lang))`,
}

func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "mangapage.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for name, ddl := range testTables {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
	}
	return db
}

func seed(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.Exec(`INSERT INTO type (id, en, name) VALUES (1, 'comic', '漫画')`).Error; err != nil {
		t.Fatalf("seed type: %v", err)
	}
	if err := db.Exec(`INSERT INTO manga (id, type_id, name, sub, en, status, blurb, chapter_from, updated_at) VALUES (1, 1, '漫画一', 'sub', 'en-1', 1, 'blurb', '源一$$$源二', ?)`, time.Now()).Error; err != nil {
		t.Fatalf("seed manga: %v", err)
	}
	if err := db.Exec(`INSERT INTO manga_chapter (manga_id, sid, nid, name, url, pages) VALUES (1, 1, 1, '第1话', 'http://x/1', '["http://x/1.jpg"]'), (1, 1, 2, '第2话', 'http://x/2', '["http://x/2.jpg"]'), (1, 2, 1, '另一源第1话', 'http://y/1', '["http://y/1.jpg"]')`).Error; err != nil {
		t.Fatalf("seed chapters: %v", err)
	}
}

func TestListValidation(t *testing.T) {
	s := New(newTestDB(t), urlrule.New(urlrule.DefaultConfig(), nil), Config{DefaultLang: "zh-Hans"})
	if _, err := s.List(context.Background(), "zh-Hans", map[string][]string{"bogus": {"1"}}, Guest); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("unknown key err = %v", err)
	}
	if _, err := s.List(context.Background(), "zh-Hans", map[string][]string{"type_id": {"0"}}, Guest); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("type_id=0 err = %v", err)
	}
}

func TestDetailChapterSources(t *testing.T) {
	db := newTestDB(t)
	seed(t, db)
	s := New(db, urlrule.New(urlrule.DefaultConfig(), nil), Config{DefaultLang: "zh-Hans", EnabledLangs: []string{"zh-Hans"}})
	data, err := s.Detail(context.Background(), "zh-Hans", "1", Guest)
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	if data.Manga == nil || data.Manga.Name != "漫画一" || data.Manga.URL != "/manga/1.html" {
		t.Fatalf("manga = %+v", data.Manga)
	}
	if len(data.ChapterSources) != 2 || data.ChapterSources[0].Name != "源一" || len(data.ChapterSources[0].Chapters) != 2 || data.ChapterSources[1].Name != "源二" {
		t.Fatalf("sources = %+v", data.ChapterSources)
	}
}

func TestChapter(t *testing.T) {
	db := newTestDB(t)
	seed(t, db)
	s := New(db, urlrule.New(urlrule.DefaultConfig(), nil), Config{DefaultLang: "zh-Hans", EnabledLangs: []string{"zh-Hans"}}).WithAccessPolicy(allowPolicy{})
	data, err := s.Chapter(context.Background(), "zh-Hans", "1", 1, 1, Guest)
	if err != nil {
		t.Fatalf("chapter: %v", err)
	}
	if data.Chapter == nil || data.Chapter.Name != "第1话" || len(data.Chapter.Pages) != 1 || data.Chapter.Restricted {
		t.Fatalf("chapter = %+v", data.Chapter)
	}
	if data.Chapter.Prev != nil || data.Chapter.Next == nil || data.Chapter.Next.Nid != 2 {
		t.Fatalf("prev/next = %v/%v", data.Chapter.Prev, data.Chapter.Next)
	}
	// invalid sid/nid -> not_found.
	if _, err := s.Chapter(context.Background(), "zh-Hans", "1", 9, 9, Guest); !errors.Is(err, ErrNotFound) {
		t.Fatalf("invalid chapter err = %v", err)
	}
}

type purchasedWithoutDetail struct{ allowPolicy }

func (purchasedWithoutDetail) AllowRead(context.Context, Identity, int32) (bool, error) {
	return false, nil
}

func (purchasedWithoutDetail) IsPurchased(context.Context, Identity, int32, int, int) (bool, error) {
	return true, nil
}

func TestChapterPurchaseRequiresDetail(test *testing.T) {
	db := newTestDB(test)
	seed(test, db)
	if err := db.Exec(`UPDATE manga SET points=5 WHERE id=1`).Error; err != nil {
		test.Fatal(err)
	}
	policy := purchasedWithoutDetail{}
	service := New(db, urlrule.New(urlrule.DefaultConfig(), nil), Config{DefaultLang: "zh-Hans"}).WithAccessPolicy(policy).WithPurchaseCheck(policy)
	member := Identity{Authenticated: true, UserID: 17}
	data, err := service.Chapter(test.Context(), "zh-Hans", "1", 1, 1, member)
	if err != nil || data.Chapter == nil || !data.Chapter.Restricted || data.Chapter.URL != "" || len(data.Chapter.Pages) != 0 || data.Popedom == nil || *data.Popedom != 0 {
		test.Fatalf("purchase bypassed detail denial: %v", err)
	}
	data, err = service.WithAccessPolicy(allowPolicy{}).Chapter(test.Context(), "zh-Hans", "1", 1, 1, member)
	if err != nil || data.Chapter == nil || data.Chapter.Restricted || len(data.Chapter.Pages) != 1 {
		test.Fatalf("authorized purchase did not unlock chapter: %v", err)
	}
}

func TestChapterRestrictedFailClosed(t *testing.T) {
	db := newTestDB(t)
	seed(t, db)
	s := New(db, urlrule.New(urlrule.DefaultConfig(), nil), Config{DefaultLang: "zh-Hans"}) // no policy
	if _, err := s.Chapter(context.Background(), "zh-Hans", "1", 1, 1, Guest); !errors.Is(err, ErrDependencyUnavailable) {
		t.Fatalf("nil policy err = %v", err)
	}
}

type allowPolicy struct{}

func (allowPolicy) AllowList(context.Context, Identity, int32) (bool, error) { return true, nil }
func (allowPolicy) AllowRead(context.Context, Identity, int32) (bool, error) { return true, nil }
func (allowPolicy) IsPointsExempt(context.Context, Identity) (bool, error)   { return false, nil }
func (allowPolicy) HiddenTypeIDs(context.Context, Identity) ([]int32, error) { return nil, nil }
