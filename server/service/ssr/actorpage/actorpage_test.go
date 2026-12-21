package actorpage

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// testTables is the minimal synthetic schema for the actor browsing queries.
// Column shapes match the v11 tables (see service/schema/actor + actor_i18n
// and the sibling vod/role/class/tag migrations); all data is synthetic.
var testTables = map[string]string{
	"type": `CREATE TABLE type (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		pid INTEGER NOT NULL DEFAULT 0,
		status INTEGER NOT NULL DEFAULT 1
	)`,
	"actor": `CREATE TABLE actor (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		type_id INTEGER NOT NULL DEFAULT 0,
		type_id_1 INTEGER NOT NULL DEFAULT 0,
		name TEXT NOT NULL DEFAULT '',
		en TEXT NOT NULL DEFAULT '',
		alias TEXT NOT NULL DEFAULT '',
		status INTEGER NOT NULL DEFAULT 0,
		letter TEXT NOT NULL DEFAULT '',
		sex TEXT NOT NULL DEFAULT '',
		color TEXT NOT NULL DEFAULT '',
		pic TEXT NOT NULL DEFAULT '',
		blurb TEXT NOT NULL DEFAULT '',
		remarks TEXT NOT NULL DEFAULT '',
		area TEXT NOT NULL DEFAULT '',
		height TEXT NOT NULL DEFAULT '',
		weight TEXT NOT NULL DEFAULT '',
		birthday TEXT NOT NULL DEFAULT '',
		birth_area TEXT NOT NULL DEFAULT '',
		blood TEXT NOT NULL DEFAULT '',
		starsign TEXT NOT NULL DEFAULT '',
		school TEXT NOT NULL DEFAULT '',
		works TEXT NOT NULL DEFAULT '',
		level INTEGER NOT NULL DEFAULT 0,
		hits INTEGER NOT NULL DEFAULT 0,
		hits_day INTEGER NOT NULL DEFAULT 0,
		hits_week INTEGER NOT NULL DEFAULT 0,
		hits_month INTEGER NOT NULL DEFAULT 0,
		score REAL NOT NULL DEFAULT 0,
		score_num INTEGER NOT NULL DEFAULT 0,
		up INTEGER NOT NULL DEFAULT 0,
		down INTEGER NOT NULL DEFAULT 0,
		jump_url TEXT NOT NULL DEFAULT '',
		content TEXT,
		created_at DATETIME,
		updated_at DATETIME,
		recycled_at DATETIME
	)`,
	"actor_i18n": `CREATE TABLE actor_i18n (
		actor_id INTEGER NOT NULL,
		lang TEXT NOT NULL,
		name TEXT NOT NULL DEFAULT '',
		alias TEXT NOT NULL DEFAULT '',
		blurb TEXT NOT NULL DEFAULT '',
		content TEXT,
		area TEXT NOT NULL DEFAULT '',
		birth_area TEXT NOT NULL DEFAULT '',
		starsign TEXT NOT NULL DEFAULT '',
		school TEXT NOT NULL DEFAULT '',
		remarks TEXT NOT NULL DEFAULT '',
		works TEXT NOT NULL DEFAULT '',
		tag TEXT NOT NULL DEFAULT '',
		class TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (actor_id, lang)
	)`,
	"role": `CREATE TABLE role (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		vod_id INTEGER NOT NULL DEFAULT 0,
		actor_id INTEGER NOT NULL DEFAULT 0,
		actor_name TEXT NOT NULL DEFAULT '',
		name TEXT NOT NULL DEFAULT '',
		en TEXT NOT NULL DEFAULT '',
		status INTEGER NOT NULL DEFAULT 0,
		remarks TEXT NOT NULL DEFAULT '',
		pic TEXT NOT NULL DEFAULT '',
		sort INTEGER NOT NULL DEFAULT 0,
		updated_at DATETIME,
		recycled_at DATETIME
	)`,
	"role_i18n": `CREATE TABLE role_i18n (
		role_id INTEGER NOT NULL,
		lang TEXT NOT NULL,
		name TEXT NOT NULL DEFAULT '',
		remarks TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (role_id, lang)
	)`,
	"vod": `CREATE TABLE vod (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		type_id INTEGER NOT NULL DEFAULT 0,
		type_id_1 INTEGER NOT NULL DEFAULT 0,
		name TEXT NOT NULL DEFAULT '',
		en TEXT NOT NULL DEFAULT '',
		status INTEGER NOT NULL DEFAULT 0,
		pic TEXT NOT NULL DEFAULT '',
		pic_thumb TEXT NOT NULL DEFAULT '',
		remarks TEXT NOT NULL DEFAULT '',
		area TEXT NOT NULL DEFAULT '',
		year INTEGER NOT NULL DEFAULT 0,
		updated_at DATETIME,
		recycled_at DATETIME
	)`,
	"vod_i18n": `CREATE TABLE vod_i18n (
		vod_id INTEGER NOT NULL,
		lang TEXT NOT NULL,
		name TEXT NOT NULL DEFAULT '',
		remarks TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (vod_id, lang)
	)`,
	"vod_person": `CREATE TABLE vod_person (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		vod_id INTEGER NOT NULL,
		role INTEGER NOT NULL DEFAULT 1,
		name TEXT NOT NULL DEFAULT ''
	)`,
	"content_class": `CREATE TABLE content_class (
		mid INTEGER NOT NULL,
		rid INTEGER NOT NULL,
		class_id INTEGER NOT NULL,
		sort INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (mid, rid, class_id)
	)`,
	"class": `CREATE TABLE class (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL DEFAULT '',
		mid INTEGER NOT NULL DEFAULT 0
	)`,
	"content_tag": `CREATE TABLE content_tag (
		mid INTEGER NOT NULL,
		rid INTEGER NOT NULL,
		tag_id INTEGER NOT NULL,
		sort INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (mid, rid, tag_id)
	)`,
	"tag": `CREATE TABLE tag (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL DEFAULT ''
	)`,
}

func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "actorpage.db") + "?_txlock=immediate"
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

func newService(t *testing.T, db *gorm.DB) *Service {
	t.Helper()
	return New(db, urlrule.New(urlrule.DefaultConfig(), nil), Config{
		SiteName:     "测试站",
		DefaultLang:  "zh-Hans",
		EnabledLangs: []string{"zh-Hans", "en"},
	})
}

func seedActor(t *testing.T, db *gorm.DB, id uint32, name, sex, area string, status int, recycled *time.Time) {
	t.Helper()
	if err := db.Exec(`INSERT INTO actor (id, type_id, name, en, alias, status, letter, sex, pic, blurb, remarks, area, level, up, content, updated_at, recycled_at)
		VALUES (?, 1, ?, ?, ?, ?, 'A', ?, '/pic/'||?, ?, ?, ?, 2, 3, ?, ?, ?)`,
		id, name, "en-"+name, "alias-"+name, status, sex, name, "blurb-"+name, "rem-"+name, area, "content-"+name, time.Now(), recycled).Error; err != nil {
		t.Fatalf("seed actor %d: %v", id, err)
	}
}

func TestListUnknownKeyValidationFailed(t *testing.T) {
	s := newService(t, newTestDB(t))
	_, err := s.List(context.Background(), "zh-Hans", map[string][]string{"bogus": {"1"}}, "")
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("err = %v, want ErrValidationFailed", err)
	}
}

func TestListPageBoundsValidationFailed(t *testing.T) {
	s := newService(t, newTestDB(t))
	if _, err := s.List(context.Background(), "zh-Hans", map[string][]string{"page": {"0"}}, ""); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("page=0 err = %v, want validation_failed", err)
	}
	if _, err := s.List(context.Background(), "zh-Hans", map[string][]string{"per_page": {"101"}}, ""); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("per_page=101 err = %v, want validation_failed", err)
	}
}

// TestListStrictValidationFailed covers v11 ActorPublicListValidate: a
// non-integer page/per_page, an unknown order/sort, a non-positive type_id and
// a non-matching letter/level are all 422 (never a silent default).
func TestListStrictValidationFailed(t *testing.T) {
	s := newService(t, newTestDB(t))
	cases := []map[string][]string{
		{"page": {"abc"}},
		{"per_page": {"abc"}},
		{"order": {"bogus"}},
		{"sort": {"sideways"}},
		{"type_id": {"0"}},
		{"type_id": {"abc"}},
		{"letter": {"abcdef"}},
		{"letter": {"A,B,"}},
		{"level": {"1,3,"}},
		{"level": {"10"}},
	}
	for _, q := range cases {
		if _, err := s.List(context.Background(), "zh-Hans", q, ""); !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("query %v err = %v, want validation_failed", q, err)
		}
	}
}

// TestListV10ParamNormalization covers issue #1409: v10 `by`→`order` and a v10
// `order` of asc/desc → `sort`, before validation.
func TestListV10ParamNormalization(t *testing.T) {
	db := newTestDB(t)
	seedActor(t, db, 1, "演员1", "女", "中国内地", 1, nil)
	s := newService(t, db).WithShowGate(fakeShowGate{})
	if _, err := s.List(context.Background(), "zh-Hans", map[string][]string{"by": {"id"}, "order": {"asc"}}, ""); err != nil {
		t.Fatalf("by/order v10 aliases: %v", err)
	}
	if _, err := s.List(context.Background(), "zh-Hans", map[string][]string{"by": {"id"}}, ""); err != nil {
		t.Fatalf("by v10 alias: %v", err)
	}
}

func TestListFilterSortPagination(t *testing.T) {
	db := newTestDB(t)
	for _, id := range []uint32{1, 2, 3, 4, 5} {
		area := "中国内地"
		if id%2 == 0 {
			area = "韩国"
		}
		seedActor(t, db, id, "演员"+string(rune('0'+id)), "女", area, 1, nil)
	}
	s := newService(t, db).WithShowGate(fakeShowGate{})

	// type_id filter: all actors are type_id=1.
	data, err := s.List(context.Background(), "zh-Hans", map[string][]string{
		"type_id": {"1"}, "order": {"id"}, "sort": {"asc"}, "per_page": {"2"}, "page": {"2"},
	}, "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if data.Pagination.Total != 5 || data.Pagination.TotalPages != 3 || data.Pagination.Page != 2 || data.Pagination.PerPage != 2 {
		t.Fatalf("pagination = %+v, want total=5 total_pages=3 page=2 per_page=2", data.Pagination)
	}
	if len(data.Items) != 2 || data.Items[0].ID != 3 || data.Items[1].ID != 4 {
		t.Fatalf("page 2 items = %+v, want ids [3,4]", data.Items)
	}
	// The server resolves the actor detail URL (default url_actor) and the play
	// URL (kanju/lulu url_play(id,1,1)) so custom url_rule/id_mode is honoured.
	if data.Items[0].URL != "/actor/3.html" {
		t.Fatalf("item url = %q, want /actor/3.html", data.Items[0].URL)
	}
	if data.Items[0].PlayURL != "/play/3/1/1.html" {
		t.Fatalf("item play_url = %q, want /play/3/1/1.html", data.Items[0].PlayURL)
	}
	if len(data.ListQuery) != 3 || data.ListQuery["type_id"] != "1" || data.ListQuery["order"] != "id" || data.ListQuery["sort"] != "asc" {
		t.Fatalf("list_query = %v, want type_id/order/sort (no paging)", data.ListQuery)
	}

	// area filter (comma IN).
	data, err = s.List(context.Background(), "zh-Hans", map[string][]string{"area": {"韩国"}}, "")
	if err != nil {
		t.Fatalf("area list: %v", err)
	}
	if data.Pagination.Total != 2 {
		t.Fatalf("area filter total = %d, want 2", data.Pagination.Total)
	}
}

func TestListI18nOverlay(t *testing.T) {
	db := newTestDB(t)
	seedActor(t, db, 1, "张三", "男", "中国内地", 1, nil)
	if err := db.Exec(`INSERT INTO actor_i18n (actor_id, lang, name, alias, blurb) VALUES (1, 'en', 'Zhang San', 'ZS', 'English blurb')`).Error; err != nil {
		t.Fatalf("seed i18n: %v", err)
	}
	s := newService(t, db)

	data, err := s.List(context.Background(), "en", map[string][]string{"per_page": {"10"}}, "")
	if err != nil {
		t.Fatalf("list en: %v", err)
	}
	if len(data.Items) != 1 || data.Items[0].Name != "Zhang San" || data.Items[0].Alias != "ZS" || data.Items[0].Blurb != "English blurb" {
		t.Fatalf("en items = %+v, want translated name/alias/blurb", data.Items)
	}
	if len(data.Alternates) != 2 || data.Alternates[0].Lang != "zh-Hans" || data.Alternates[0].Href != "/actor?per_page=10" {
		t.Fatalf("alternates = %+v, want zh-Hans /actor?per_page=10 and en /en/actor?per_page=10", data.Alternates)
	}
	if data.Alternates[1].Lang != "en" || data.Alternates[1].Href != "/en/actor?per_page=10" {
		t.Fatalf("alternates[1] = %+v, want en /en/actor?per_page=10", data.Alternates[1])
	}
}

func TestListShowGateFailClosed(t *testing.T) {
	s := newService(t, newTestDB(t))
	// A filtered ("show") request with no gate wired must fail closed.
	if _, err := s.List(context.Background(), "zh-Hans", map[string][]string{"wd": {"张"}}, ""); !errors.Is(err, ErrDependencyUnavailable) {
		t.Fatalf("filtered list err = %v, want ErrDependencyUnavailable", err)
	}
	// A plain list request proceeds without a gate.
	if _, err := s.List(context.Background(), "zh-Hans", map[string][]string{"page": {"1"}}, ""); err != nil {
		t.Fatalf("plain list err = %v, want nil", err)
	}
}

func TestListShowGateSurfacesBlock(t *testing.T) {
	s := newService(t, newTestDB(t)).WithShowGate(fakeShowGate{err: ErrContentListDisabled})
	if _, err := s.List(context.Background(), "zh-Hans", map[string][]string{"wd": {"张"}}, ""); !errors.Is(err, ErrContentListDisabled) {
		t.Fatalf("err = %v, want ErrContentListDisabled", err)
	}
}

func TestDetailNotFound(t *testing.T) {
	s := newService(t, newTestDB(t))
	if _, err := s.Detail(context.Background(), "zh-Hans", "999", Guest); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	// Invisible (status=0) row is also not_found.
	db := newTestDB(t)
	seedActor(t, db, 1, "隐藏", "女", "韩国", 0, nil)
	s = newService(t, db)
	if _, err := s.Detail(context.Background(), "zh-Hans", "1", Guest); !errors.Is(err, ErrNotFound) {
		t.Fatalf("invisible err = %v, want ErrNotFound", err)
	}
}

func TestDetailPermissionFailClosed(t *testing.T) {
	db := newTestDB(t)
	seedActor(t, db, 1, "张三", "男", "中国内地", 1, nil)
	s := newService(t, db) // no policy wired
	if _, err := s.Detail(context.Background(), "zh-Hans", "1", Guest); !errors.Is(err, ErrDependencyUnavailable) {
		t.Fatalf("err = %v, want ErrDependencyUnavailable", err)
	}
}

func TestDetailPermissionDenied(t *testing.T) {
	db := newTestDB(t)
	seedActor(t, db, 1, "张三", "男", "中国内地", 1, nil)
	s := newService(t, db).WithAccessPolicy(fakePolicy{allowDetail: false})
	if _, err := s.Detail(context.Background(), "zh-Hans", "1", Guest); !errors.Is(err, ErrForbidden) {
		t.Fatalf("err = %v, want ErrForbidden", err)
	}
}

func TestDetailFull(t *testing.T) {
	db := newTestDB(t)
	seedActor(t, db, 1, "张三", "男", "中国内地", 1, nil)
	if err := db.Exec(`INSERT INTO actor_i18n (actor_id, lang, name, alias, blurb, content, area) VALUES (1, 'en', 'Zhang San', 'ZS', 'E blurb', 'E content', 'China')`).Error; err != nil {
		t.Fatalf("seed actor i18n: %v", err)
	}
	// Related vod 10 (visible, type 5) + hidden vod 11 (type 99) both cast 张三.
	now := time.Now()
	for _, v := range []struct {
		id, typeID uint32
		name       string
		hidden     bool
	}{{10, 5, "作品A", false}, {11, 99, "作品B", true}} {
		if err := db.Exec(`INSERT INTO vod (id, type_id, name, en, status, pic, pic_thumb, remarks, area, year, updated_at) VALUES (?, ?, ?, 'v', 1, '/p', '/t', 'r', 'a', 2020, ?)`,
			v.id, v.typeID, v.name, now).Error; err != nil {
			t.Fatalf("seed vod: %v", err)
		}
		if err := db.Exec(`INSERT INTO vod_person (vod_id, role, name) VALUES (?, 1, '张三')`, v.id).Error; err != nil {
			t.Fatalf("seed vod_person: %v", err)
		}
	}
	// Role 20 linked by actor_id, role 21 by actor_name.
	if err := db.Exec(`INSERT INTO role (id, vod_id, actor_id, actor_name, name, en, status, remarks, pic, sort, updated_at) VALUES (20, 10, 1, '', '角色甲', 'r', 1, '备注甲', '/rp', 0, ?)`, now).Error; err != nil {
		t.Fatalf("seed role 20: %v", err)
	}
	if err := db.Exec(`INSERT INTO role (id, vod_id, actor_id, actor_name, name, en, status, remarks, pic, sort, updated_at) VALUES (21, 11, 0, '张三', '角色乙', 'r', 1, '备注乙', '/rp2', 0, ?)`, now).Error; err != nil {
		t.Fatalf("seed role 21: %v", err)
	}
	// class
	if err := db.Exec(`INSERT INTO class (id, name, mid) VALUES (1, '影星', 8)`).Error; err != nil {
		t.Fatalf("seed class: %v", err)
	}
	if err := db.Exec(`INSERT INTO content_class (mid, rid, class_id, sort) VALUES (8, 1, 1, 0)`).Error; err != nil {
		t.Fatalf("seed content_class: %v", err)
	}

	// Policy allows detail, hides type 99.
	s := newService(t, db).WithAccessPolicy(fakePolicy{allowDetail: true, hidden: []int32{99}})

	data, err := s.Detail(context.Background(), "zh-Hans", "1", Guest)
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	if data.Actor == nil || data.Actor.Name != "张三" || data.Actor.URL != "/actor/1.html" {
		t.Fatalf("actor = %+v, want 张三 /actor/1.html", data.Actor)
	}
	if len(data.Actor.Classes) != 1 || data.Actor.Classes[0] != "影星" {
		t.Fatalf("classes = %v, want [影星]", data.Actor.Classes)
	}
	// Related vods: only the non-hidden vod 10.
	if len(data.RelatedVods) != 1 || data.RelatedVods[0].ID != 10 || data.RelatedVods[0].Name != "作品A" || data.RelatedVods[0].URL != "/vod/10.html" {
		t.Fatalf("related_vods = %+v, want only vod 10", data.RelatedVods)
	}
	// Roles: both linked roles, but vod 11 is hidden so role 21's vod_name is empty.
	if len(data.Roles) != 2 {
		t.Fatalf("roles len = %d, want 2", len(data.Roles))
	}
	byID := map[int64]resolve.ActorCard{}
	for _, r := range data.Roles {
		byID[r.ID] = r
	}
	if byID[20].VodName != "作品A" || byID[21].VodName != "" {
		t.Fatalf("role vod_name = (%q,%q), want 作品A and empty", byID[20].VodName, byID[21].VodName)
	}

	// en detail overlays name and area.
	dataEn, err := s.Detail(context.Background(), "en", "1", Guest)
	if err != nil {
		t.Fatalf("detail en: %v", err)
	}
	if dataEn.Actor.Name != "Zhang San" || dataEn.Actor.Area != "China" || dataEn.Actor.Content != "E content" {
		t.Fatalf("en actor = %+v, want translated name/area/content", dataEn.Actor)
	}
	// detail alternates: zh-Hans + en (translated langs), intersected with enabled.
	if len(data.Alternates) != 2 || data.Alternates[0].Href != "/actor/1.html" || data.Alternates[1].Href != "/en/actor/1.html" {
		t.Fatalf("alternates = %+v, want /actor/1.html and /en/actor/1.html", data.Alternates)
	}
}

// TestDetailRelatedVodsExcludeDisabledType locks issue #1700: a vod under a
// disabled type (status != 1) must not leak into the actor detail related works
// or role vod_name.
func TestDetailRelatedVodsExcludeDisabledType(t *testing.T) {
	db := newTestDB(t)
	seedActor(t, db, 1, "张三", "男", "中国内地", 1, nil)
	// Disabled type 7 (status=0); enabled type 5.
	for _, tr := range []struct {
		id     uint32
		status int
	}{
		{5, 1}, {7, 0},
	} {
		if err := db.Exec(`INSERT INTO type (id, pid, status) VALUES (?, 0, ?)`, tr.id, tr.status).Error; err != nil {
			t.Fatalf("seed type: %v", err)
		}
	}
	now := time.Now()
	for _, v := range []struct {
		id, typeID uint32
		name       string
	}{
		{10, 5, "作品A"}, {11, 7, "禁用作品"},
	} {
		if err := db.Exec(`INSERT INTO vod (id, type_id, name, en, status, pic, pic_thumb, remarks, area, year, updated_at) VALUES (?, ?, ?, 'v', 1, '/p', '/t', 'r', 'a', 2020, ?)`, v.id, v.typeID, v.name, now).Error; err != nil {
			t.Fatalf("seed vod: %v", err)
		}
		if err := db.Exec(`INSERT INTO vod_person (vod_id, role, name) VALUES (?, 1, '张三')`, v.id).Error; err != nil {
			t.Fatalf("seed vod_person: %v", err)
		}
	}

	s := newService(t, db).WithAccessPolicy(fakePolicy{allowDetail: true})
	data, err := s.Detail(context.Background(), "zh-Hans", "1", Guest)
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	if len(data.RelatedVods) != 1 || data.RelatedVods[0].ID != 10 {
		t.Fatalf("related_vods = %+v, want only vod 10 (disabled type 7 excluded)", data.RelatedVods)
	}
}

type fakePolicy struct {
	allowDetail bool
	hidden      []int32
	err         error
}

func (f fakePolicy) AllowDetail(_ context.Context, _ Identity, _ int32) (bool, error) {
	return f.allowDetail, f.err
}

func (f fakePolicy) HiddenTypeIDs(_ context.Context, _ Identity) ([]int32, error) {
	return f.hidden, f.err
}

type fakeShowGate struct {
	err error
}

func (f fakeShowGate) CheckShow(_ context.Context, _ string) error { return f.err }
