package userrecords

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// testSchemaDDL is the minimal synthetic schema for the GormStore tests,
// mirroring the v11 `user_record` columns (migration 20260910000008:102), the
// `user` id/name/nick_name columns the user_name enrichment reads, and the
// seven content tables' id/name columns the title enrichment reads. The
// migration layer owns the real tables; these tests inline the schema so the
// adapter is exercised against a real SQL database (SQLite) without touching
// the migration layer.
var testSchemaDDL = []string{
	`CREATE TABLE user_record (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL DEFAULT 0,
		mid INTEGER NOT NULL DEFAULT 0,
		type INTEGER NOT NULL DEFAULT 1,
		rid INTEGER NOT NULL DEFAULT 0,
		sid INTEGER NOT NULL DEFAULT 0,
		nid INTEGER NOT NULL DEFAULT 0,
		points INTEGER NOT NULL DEFAULT 0,
		position INTEGER NOT NULL DEFAULT 0,
		duration INTEGER NOT NULL DEFAULT 0,
		touch INTEGER NOT NULL DEFAULT 0,
		created_at TEXT NULL
	)`,
	`CREATE TABLE user (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL DEFAULT '',
		nick_name TEXT NOT NULL DEFAULT ''
	)`,
	`CREATE TABLE vod (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '')`,
	`CREATE TABLE art (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '')`,
	`CREATE TABLE topic (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '')`,
	`CREATE TABLE actor (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '')`,
	`CREATE TABLE role (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '')`,
	`CREATE TABLE website (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '')`,
	`CREATE TABLE manga (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '')`,
}

// openTestDB opens a temp-file SQLite DB with the synthetic schema applied.
func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "userrecords.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for _, s := range testSchemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

// seedUser inserts a user row for the user_name enrichment.
func seedUser(t *testing.T, db *gorm.DB, id uint32, name, nickName string) {
	t.Helper()
	if err := db.Exec(`INSERT INTO user (id, name, nick_name) VALUES (?, ?, ?)`, id, name, nickName).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}
}

// seedVod inserts a vod row for the title enrichment.
func seedVod(t *testing.T, db *gorm.DB, id uint32, name string) {
	t.Helper()
	if err := db.Exec(`INSERT INTO vod (id, name) VALUES (?, ?)`, id, name).Error; err != nil {
		t.Fatalf("seed vod: %v", err)
	}
}

// seedRecord inserts a user_record row with the given identity columns and a
// fixed created_at (position/duration/touch left at 0, which is enough for the
// list slice).
func seedRecord(t *testing.T, db *gorm.DB, id int64, userID uint32, mid, typ uint8, rid uint32, createdAt string) {
	t.Helper()
	if err := db.Exec(
		`INSERT INTO user_record (id, user_id, mid, type, rid, sid, nid, points, position, duration, touch, created_at)
		 VALUES (?, ?, ?, ?, ?, 0, 0, 0, 0, 0, 0, ?)`,
		id, userID, mid, typ, rid, createdAt,
	).Error; err != nil {
		t.Fatalf("seed record: %v", err)
	}
}

// seedStandard inserts the canonical cross-user fixture: three users and five
// records spanning two content modules.
func seedStandard(t *testing.T, db *gorm.DB) {
	t.Helper()
	seedUser(t, db, 1, "alice", "爱丽丝")
	seedUser(t, db, 2, "bob", "")
	seedUser(t, db, 3, "carol", "卡罗尔")
	seedVod(t, db, 100, "影片甲")
	seedVod(t, db, 101, "影片乙")

	seedRecord(t, db, 1, 1, 1, 4, 100, "2026-01-10 10:00:00") // play
	seedRecord(t, db, 2, 2, 1, 2, 101, "2026-01-12 10:00:00") // collect
	seedRecord(t, db, 3, 3, 2, 4, 200, "2026-01-15 10:00:00") // art play
	seedRecord(t, db, 4, 1, 1, 2, 100, "2026-02-01 10:00:00") // collect
	seedRecord(t, db, 5, 2, 1, 4, 101, "2026-02-05 10:00:00") // play
}

// TestD08 is the D08 domain entry for the /admin/user-records HTTP slice
// (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD08$'). It runs
// the two acceptance endpoints V36050 (list) and V36123 (batch delete) from
// reference/raw/trace.tsv (lines 583-584) as named subtests, each with a
// success assertion plus the identity/permission/validation counter-example
// the trace row demands — no skip, no empty run. Every subtest drives the real
// Service over the GORM store backed by synthetic SQLite data only.
func TestD08(t *testing.T) {
	t.Run("V36050", testV36050List)
	t.Run("V36123", testV36123Delete)
}

func testV36050List(t *testing.T) {
	db := openTestDB(t)
	seedStandard(t, db)
	api := NewUserRecordsApi(New(NewGormStore(db)), wildcardActor())
	r := newRouter(api)

	// success: no filter → all five records across users, ordered id DESC.
	w, env := doJSON(t, r, http.MethodGet, "/admin/user-records", "")
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("list = %d / %+v, want 200 code=0", w.Code, env)
	}
	items, _ := env.Data["items"].([]any)
	if len(items) != 5 {
		t.Fatalf("items = %d, want 5 (%#v)", len(items), env.Data)
	}
	if items[0].(map[string]any)["id"] != float64(5) || items[4].(map[string]any)["id"] != float64(1) {
		t.Fatalf("id order = %#v, want [5,4,3,2,1]", idsOf(items))
	}
	// cross-user: three distinct user_ids present.
	if userIDs := distinctUserIDs(items); len(userIDs) != 3 {
		t.Fatalf("distinct user_ids = %v, want 3 (cross-user)", userIDs)
	}
	// enrichment: user_name (nick_name fallback) + title.
	first := items[0].(map[string]any)
	if first["user_name"] != "bob" || first["title"] != "影片乙" {
		t.Fatalf("enrichment = %#v, want user_name=bob title=影片乙", first)
	}
	pagination, _ := env.Data["pagination"].(map[string]any)
	if pagination["total"] != float64(5) || pagination["page"] != float64(1) ||
		pagination["per_page"] != float64(20) || pagination["total_pages"] != float64(1) {
		t.Fatalf("pagination = %#v, want total=5 page=1 per_page=20 total_pages=1", pagination)
	}

	// filter: user_id=1 → two records (ids 4,1), only user 1.
	w, env = doJSON(t, r, http.MethodGet, "/admin/user-records?user_id=1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("filter user_id=1 = %d, want 200", w.Code)
	}
	items, _ = env.Data["items"].([]any)
	if len(items) != 2 || items[0].(map[string]any)["id"] != float64(4) || items[1].(map[string]any)["id"] != float64(1) {
		t.Fatalf("user_id=1 items = %#v, want [4,1]", idsOf(items))
	}

	// filter: type=4 (play) → three records (ids 5,3,1).
	w, env = doJSON(t, r, http.MethodGet, "/admin/user-records?type=4", "")
	items, _ = env.Data["items"].([]any)
	if len(items) != 3 {
		t.Fatalf("type=4 items = %d, want 3 (%#v)", len(items), idsOf(items))
	}

	// filter: date range 2026-01-01..2026-01-31 → ids 1,2,3.
	w, env = doJSON(t, r, http.MethodGet, "/admin/user-records?from=2026-01-01&to=2026-01-31", "")
	items, _ = env.Data["items"].([]any)
	if len(items) != 3 {
		t.Fatalf("date range items = %d, want 3 (%#v)", len(items), idsOf(items))
	}

	// pagination slice: per_page=2 page=2 → ids [3,2] (of [5,4,3,2,1]).
	w, env = doJSON(t, r, http.MethodGet, "/admin/user-records?per_page=2&page=2", "")
	items, _ = env.Data["items"].([]any)
	if len(items) != 2 || items[0].(map[string]any)["id"] != float64(3) || items[1].(map[string]any)["id"] != float64(2) {
		t.Fatalf("page 2 items = %#v, want [3,2]", idsOf(items))
	}
	pagination, _ = env.Data["pagination"].(map[string]any)
	if pagination["total_pages"] != float64(3) {
		t.Fatalf("total_pages = %v, want 3", pagination["total_pages"])
	}

	// empty result (valid filter, no matches) → 200, empty items, total 0.
	w, env = doJSON(t, r, http.MethodGet, "/admin/user-records?user_id=999", "")
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("empty list = %d / %+v, want 200 code=0", w.Code, env)
	}
	items, _ = env.Data["items"].([]any)
	if items == nil || len(items) != 0 {
		t.Fatalf("empty items = %#v, want []", items)
	}
	pagination, _ = env.Data["pagination"].(map[string]any)
	if pagination["total"] != float64(0) {
		t.Fatalf("empty total = %v, want 0", pagination["total"])
	}

	// validation counter-examples → 422 validation_failed.
	for _, q := range []string{
		"bogus=1",                       // unknown key
		"mid=abc",                       // non-integer mid
		"mid=-1",                        // negative mid
		"mid=1.5",                       // fractional mid
		"mid=01",                        // leading zero
		"mid=256",                       // mid out of uint8
		"type=300",                      // type out of uint8
		"user_id=4294967296",            // user_id out of uint32
		"page=0",                        // page below 1
		"page=01",                       // page leading zero
		"per_page=101",                  // per_page above 100
		"from=2026-01-01",               // from without to
		"to=2026-01-01",                 // to without from
		"from=not-a-date&to=2026-01-31", // invalid date
		"from=2026-02-01&to=2026-01-01", // to < from
		"from=2026-01-01&to=2026-04-02", // range > 90 days
	} {
		w, env := doJSON(t, r, http.MethodGet, "/admin/user-records?"+q, "")
		if w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
			t.Fatalf("%s = %d/%q, want 422 validation_failed", q, w.Code, errCode(env))
		}
	}

	// identity/permission counter-examples.
	if w, _ := doJSON(t, newRouter(NewUserRecordsApi(New(NewGormStore(db)), errActor{})), http.MethodGet, "/admin/user-records", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("list with failing actor = %d, want 401", w.Code)
	}
	if w, _ := doJSON(t, newRouter(NewUserRecordsApi(New(NewGormStore(db)), nil)), http.MethodGet, "/admin/user-records", ""); w.Code != http.StatusForbidden {
		t.Fatalf("list with nil actor = %d, want 403", w.Code)
	}
	if w, _ := doJSON(t, newRouter(NewUserRecordsApi(New(NewGormStore(db)), actorWith(recordDeleteAction))), http.MethodGet, "/admin/user-records", ""); w.Code != http.StatusForbidden {
		t.Fatalf("list without user_record.read = %d, want 403", w.Code)
	}
}

func testV36123Delete(t *testing.T) {
	db := openTestDB(t)
	seedStandard(t, db)
	api := NewUserRecordsApi(New(NewGormStore(db)), wildcardActor())
	r := newRouter(api)

	// success: delete ids [1,2] → deleted=2, only those rows removed.
	w, env := doJSON(t, r, http.MethodDelete, "/admin/user-records", `{"ids":[1,2]}`)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("delete = %d / %+v, want 200 code=0", w.Code, env)
	}
	if env.Data["deleted"] != float64(2) {
		t.Fatalf("deleted = %v, want 2", env.Data["deleted"])
	}
	assertRemaining(t, db, []int64{3, 4, 5})

	// batch delete only deletes the specified ids: id 999 absent → deleted=0.
	w, env = doJSON(t, r, http.MethodDelete, "/admin/user-records", `{"ids":[999]}`)
	if w.Code != http.StatusOK || env.Data["deleted"] != float64(0) {
		t.Fatalf("delete absent = %d/%v, want 200 deleted=0", w.Code, env.Data["deleted"])
	}
	assertRemaining(t, db, []int64{3, 4, 5})

	// mixed present/absent → only the present id deleted.
	w, env = doJSON(t, r, http.MethodDelete, "/admin/user-records", `{"ids":[3,999]}`)
	if w.Code != http.StatusOK || env.Data["deleted"] != float64(1) {
		t.Fatalf("delete mixed = %d/%v, want 200 deleted=1", w.Code, env.Data["deleted"])
	}
	assertRemaining(t, db, []int64{4, 5})

	// duplicate ids collapse to one delete (v11 array_unique).
	w, env = doJSON(t, r, http.MethodDelete, "/admin/user-records", `{"ids":[4,4]}`)
	if w.Code != http.StatusOK || env.Data["deleted"] != float64(1) {
		t.Fatalf("delete dupes = %d/%v, want 200 deleted=1", w.Code, env.Data["deleted"])
	}
	assertRemaining(t, db, []int64{5})

	// validation counter-examples → 422 validation_failed, no side effects.
	for _, body := range []string{
		`{}`,              // ids missing
		`{"ids":[]}`,      // empty list
		`{"ids":null}`,    // null
		`{"ids":{}}`,      // object (not list)
		`{"ids":{"0":5}}`, // object with numeric key
		`{"ids":"x"}`,     // string
		`{"ids":5}`,       // number
		`{"ids":[0]}`,     // zero id
		`{"ids":[-1]}`,    // negative id
		`{"ids":[1.5]}`,   // fractional id
		`{"ids":["5"]}`,   // string-form id
		`{"ids":[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20,21,22,23,24,25,26,27,28,29,30,31,32,33,34,35,36,37,38,39,40,41,42,43,44,45,46,47,48,49,50,51,52,53,54,55,56,57,58,59,60,61,62,63,64,65,66,67,68,69,70,71,72,73,74,75,76,77,78,79,80,81,82,83,84,85,86,87,88,89,90,91,92,93,94,95,96,97,98,99,100,101,102,103,104,105,106,107,108,109,110,111,112,113,114,115,116,117,118,119,120,121,122,123,124,125,126,127,128,129,130,131,132,133,134,135,136,137,138,139,140,141,142,143,144,145,146,147,148,149,150,151,152,153,154,155,156,157,158,159,160,161,162,163,164,165,166,167,168,169,170,171,172,173,174,175,176,177,178,179,180,181,182,183,184,185,186,187,188,189,190,191,192,193,194,195,196,197,198,199,200,201,202,203,204,205,206,207,208,209,210,211,212,213,214,215,216,217,218,219,220,221,222,223,224,225,226,227,228,229,230,231,232,233,234,235,236,237,238,239,240,241,242,243,244,245,246,247,248,249,250,251,252,253,254,255,256,257,258,259,260,261,262,263,264,265,266,267,268,269,270,271,272,273,274,275,276,277,278,279,280,281,282,283,284,285,286,287,288,289,290,291,292,293,294,295,296,297,298,299,300,301,302,303,304,305,306,307,308,309,310,311,312,313,314,315,316,317,318,319,320,321,322,323,324,325,326,327,328,329,330,331,332,333,334,335,336,337,338,339,340,341,342,343,344,345,346,347,348,349,350,351,352,353,354,355,356,357,358,359,360,361,362,363,364,365,366,367,368,369,370,371,372,373,374,375,376,377,378,379,380,381,382,383,384,385,386,387,388,389,390,391,392,393,394,395,396,397,398,399,400,401,402,403,404,405,406,407,408,409,410,411,412,413,414,415,416,417,418,419,420,421,422,423,424,425,426,427,428,429,430,431,432,433,434,435,436,437,438,439,440,441,442,443,444,445,446,447,448,449,450,451,452,453,454,455,456,457,458,459,460,461,462,463,464,465,466,467,468,469,470,471,472,473,474,475,476,477,478,479,480,481,482,483,484,485,486,487,488,489,490,491,492,493,494,495,496,497,498,499,500,501,502,503,504,505,506,507,508,509,510,511,512,513,514,515,516,517,518,519,520,521,522,523,524,525,526,527,528,529,530,531,532,533,534,535,536,537,538,539,540,541,542,543,544,545,546,547,548,549,550,551,552,553,554,555,556,557,558,559,560,561,562,563,564,565,566,567,568,569,570,571,572,573,574,575,576,577,578,579,580,581,582,583,584,585,586,587,588,589,590,591,592,593,594,595,596,597,598,599,600,601,602,603,604,605,606,607,608,609,610,611,612,613,614,615,616,617,618,619,620,621,622,623,624,625,626,627,628,629,630,631,632,633,634,635,636,637,638,639,640,641,642,643,644,645,646,647,648,649,650,651,652,653,654,655,656,657,658,659,660,661,662,663,664,665,666,667,668,669,670,671,672,673,674,675,676,677,678,679,680,681,682,683,684,685,686,687,688,689,690,691,692,693,694,695,696,697,698,699,700,701,702,703,704,705,706,707,708,709,710,711,712,713,714,715,716,717,718,719,720,721,722,723,724,725,726,727,728,729,730,731,732,733,734,735,736,737,738,739,740,741,742,743,744,745,746,747,748,749,750,751,752,753,754,755,756,757,758,759,760,761,762,763,764,765,766,767,768,769,770,771,772,773,774,775,776,777,778,779,780,781,782,783,784,785,786,787,788,789,790,791,792,793,794,795,796,797,798,799,800,801,802,803,804,805,806,807,808,809,810,811,812,813,814,815,816,817,818,819,820,821,822,823,824,825,826,827,828,829,830,831,832,833,834,835,836,837,838,839,840,841,842,843,844,845,846,847,848,849,850,851,852,853,854,855,856,857,858,859,860,861,862,863,864,865,866,867,868,869,870,871,872,873,874,875,876,877,878,879,880,881,882,883,884,885,886,887,888,889,890,891,892,893,894,895,896,897,898,899,900,901,902,903,904,905,906,907,908,909,910,911,912,913,914,915,916,917,918,919,920,921,922,923,924,925,926,927,928,929,930,931,932,933,934,935,936,937,938,939,940,941,942,943,944,945,946,947,948,949,950,951,952,953,954,955,956,957,958,959,960,961,962,963,964,965,966,967,968,969,970,971,972,973,974,975,976,977,978,979,980,981,982,983,984,985,986,987,988,989,990,991,992,993,994,995,996,997,998,999,1000,1001]}`, // > 1000 items
		`not-json`, // malformed body
	} {
		w, env := doJSON(t, r, http.MethodDelete, "/admin/user-records", body)
		if w.Code != http.StatusUnprocessableEntity || errCode(env) != "validation_failed" {
			t.Fatalf("%s = %d/%q, want 422 validation_failed", body, w.Code, errCode(env))
		}
	}
	assertRemaining(t, db, []int64{5})

	// identity/permission counter-examples.
	if w, _ := doJSON(t, newRouter(NewUserRecordsApi(New(NewGormStore(db)), errActor{})), http.MethodDelete, "/admin/user-records", `{"ids":[5]}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("delete with failing actor = %d, want 401", w.Code)
	}
	if w, _ := doJSON(t, newRouter(NewUserRecordsApi(New(NewGormStore(db)), nil)), http.MethodDelete, "/admin/user-records", `{"ids":[5]}`); w.Code != http.StatusForbidden {
		t.Fatalf("delete with nil actor = %d, want 403", w.Code)
	}
	if w, _ := doJSON(t, newRouter(NewUserRecordsApi(New(NewGormStore(db)), actorWith(recordListAction))), http.MethodDelete, "/admin/user-records", `{"ids":[5]}`); w.Code != http.StatusForbidden {
		t.Fatalf("delete without user_record.delete = %d, want 403", w.Code)
	}
	// delete-only actor CAN delete.
	del := actorWith(recordDeleteAction)
	if w, env := doJSON(t, newRouter(NewUserRecordsApi(New(NewGormStore(db)), del)), http.MethodDelete, "/admin/user-records", `{"ids":[5]}`); w.Code != http.StatusOK || env.Data["deleted"] != float64(1) {
		t.Fatalf("delete with user_record.delete = %d/%v, want 200 deleted=1", w.Code, env.Data["deleted"])
	}
}

// assertRemaining checks the exact set of surviving user_record ids.
func assertRemaining(t *testing.T, db *gorm.DB, want []int64) {
	t.Helper()
	var ids []int64
	if err := db.Table("user_record").Order("id ASC").Pluck("id", &ids).Error; err != nil {
		t.Fatalf("read remaining ids: %v", err)
	}
	if len(ids) != len(want) {
		t.Fatalf("remaining ids = %v, want %v", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("remaining ids = %v, want %v", ids, want)
		}
	}
}

// failingService returns a fixed error from every method, to prove non-sentinel
// errors surface as 500 rather than being mis-mapped.
type failingService struct{ err error }

func (f failingService) List(context.Context, Filter) (ListResult, error) {
	return ListResult{}, f.err
}
func (f failingService) Delete(context.Context, []int64) (int64, error) { return 0, f.err }

// TestStoreFailureIs500 proves a storage failure surfaces as 500 internal_error
// rather than a silent empty result or a mis-mapped 4xx.
func TestStoreFailureIs500(t *testing.T) {
	boom := errors.New("store down")
	api := NewUserRecordsApi(failingService{err: boom}, wildcardActor())
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/admin/user-records", "")
	if w.Code != http.StatusInternalServerError || errCode(env) != "internal_error" {
		t.Fatalf("list status=%d error=%q, want 500 internal_error", w.Code, errCode(env))
	}
	w, env = doJSON(t, r, http.MethodDelete, "/admin/user-records", `{"ids":[1]}`)
	if w.Code != http.StatusInternalServerError || errCode(env) != "internal_error" {
		t.Fatalf("delete status=%d error=%q, want 500 internal_error", w.Code, errCode(env))
	}
}

// --- synthetic actor + router helpers ---

// fakeActor is a synthetic ActorResolver. A nil set denies everything; err
// simulates an unresolved/invalid identity (mapped to 401).
type fakeActor struct {
	set *permissions.Set
	err error
}

func (f fakeActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return 1, f.set, f.err
}

func wildcardActor() fakeActor {
	return fakeActor{set: permissions.NewSet(permissions.Wildcard)}
}

func actorWith(actions ...permissions.Action) fakeActor {
	return fakeActor{set: permissions.NewSet(actions...)}
}

type errActor struct{}

func (errActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return 0, nil, errors.New("userrecords: resolve failed")
}

func newRouter(api *UserRecordsApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitUserRecordsRouter(r.Group("/admin"), api)
	return r
}

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
}

func doJSON(t *testing.T, r *gin.Engine, method, path, body string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

func errCode(env envelope) string {
	if env.Data == nil {
		return ""
	}
	s, _ := env.Data["error"].(string)
	return s
}

// idsOf extracts the ordered id list from decoded items (for diagnostics).
func idsOf(items []any) []float64 {
	out := make([]float64, len(items))
	for i, it := range items {
		out[i] = it.(map[string]any)["id"].(float64)
	}
	return out
}

// distinctUserIDs returns the set of user_ids in the decoded items.
func distinctUserIDs(items []any) map[float64]bool {
	out := map[float64]bool{}
	for _, it := range items {
		out[it.(map[string]any)["user_id"].(float64)] = true
	}
	return out
}
