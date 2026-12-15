package t26

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/binding"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newFixture opens a temp-file SQLite database, creates the minimal `type` and
// `collect` tables this slice touches, and wires the real binding service over
// GormStore. All data is synthetic; the file lives in t.TempDir().
func newFixture(t *testing.T) (*binding.Service, *GormStore, *gorm.DB) {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "t26.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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

	for _, stmt := range []string{
		`CREATE TABLE collect (
			id INTEGER PRIMARY KEY,
			mid INTEGER NOT NULL,
			binding TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE type (
			id INTEGER PRIMARY KEY,
			name TEXT NOT NULL,
			mid INTEGER NOT NULL
		)`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}

	store := NewGormStore(db)
	return binding.New(store), store, db
}

// seedType inserts one synthetic local `type` row.
func seedType(t *testing.T, db *gorm.DB, id int64, name string, mid int8) {
	t.Helper()
	if err := db.Exec(`INSERT INTO type (id, name, mid) VALUES (?, ?, ?)`, id, name, mid).Error; err != nil {
		t.Fatalf("seed type %d: %v", id, err)
	}
}

// seedCollect inserts one synthetic `collect` row with an initial binding map.
// A nil map is stored as an empty binding.
func seedCollect(t *testing.T, db *gorm.DB, id int64, mid int8, b map[string]int64) {
	t.Helper()
	raw := "{}"
	if b != nil {
		data, err := json.Marshal(b)
		if err != nil {
			t.Fatalf("marshal binding: %v", err)
		}
		raw = string(data)
	}
	if err := db.Exec(`INSERT INTO collect (id, mid, binding) VALUES (?, ?, ?)`, id, mid, raw).Error; err != nil {
		t.Fatalf("seed collect %d: %v", id, err)
	}
}

// loadBinding reads the persisted binding map back through the store, proving a
// value was actually written to (and round-trips through) the database.
func loadBinding(t *testing.T, store *GormStore, id int64) map[string]int64 {
	t.Helper()
	_, b, err := store.Collect(context.Background(), id)
	if err != nil {
		t.Fatalf("load binding %d: %v", id, err)
	}
	return b
}

// ——— 规则 1/2/4/5/6/7/9：自动绑定三级匹配 + 已绑定不覆盖 + 只补未绑定 ———

// TestAutoBindPipelinePersistsAllRounds drives one realistic auto-bind flow: the
// current binding is read from the store, MatchUnbound resolves the remote
// categories through every matching round, and BindMissing persists only the
// newly-bound ids. It covers, in a single end-to-end pass:
//
//	1 exact name, 2 custom `vod_type_map` rule, 4 fuzzy suffix-stripped exact,
//	5 fuzzy synonym, 6 fuzzy contains, 7 already-bound never overwritten,
//	9 BindMissing fills only unbound remotes.
func TestAutoBindPipelinePersistsAllRounds(t *testing.T) {
	svc, store, db := newFixture(t)
	ctx := context.Background()

	local := []binding.LocalType{
		{ID: 1, Name: "动作"},
		{ID: 2, Name: "喜剧"},
		{ID: 3, Name: "科幻"},
		{ID: 4, Name: "动作片大全"},
	}
	for _, l := range local {
		seedType(t, db, l.ID, l.Name, 1)
	}
	// r_already is already bound to 1; it must never be overwritten.
	seedCollect(t, db, 100, 1, map[string]int64{"r_already": 1})

	mid, existing, err := store.Collect(ctx, 100)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if mid != 1 {
		t.Fatalf("Collect mid = %d, want 1", mid)
	}

	remote := map[string]string{
		"r_exact":    "动作",     // rule 1 exact
		"r_custom":   "动作目录",   // rule 2 custom
		"r_suffix":   "科幻片",    // rule 4 fuzzy suffix-stripped
		"r_syn":      "搞笑",     // rule 5 fuzzy synonym
		"r_contains": "动作片大全集", // rule 6 fuzzy contains
		"r_already":  "动作",     // rule 7 already bound
	}
	custom := binding.ParseCustomRules("动作=动作目录\n")
	synonyms := binding.ParseSynonyms("喜剧=喜剧片,搞笑\n")

	res := binding.MatchUnbound(local, remote, existing, custom, synonyms, true)

	wantNew := map[string]int64{
		"r_exact": 1, "r_custom": 1, "r_suffix": 3, "r_syn": 2, "r_contains": 4,
	}
	if !reflect.DeepEqual(res.New, wantNew) {
		t.Fatalf("MatchUnbound New = %v, want %v", res.New, wantNew)
	}
	if res.Bound != 6 {
		t.Fatalf("MatchUnbound Bound = %d, want 6 (5 new + 1 already)", res.Bound)
	}

	// rule 9: BindMissing persists the auto-bind result, leaving r_already alone.
	if err := svc.BindMissing(ctx, 100, res.New); err != nil {
		t.Fatalf("BindMissing: %v", err)
	}
	want := map[string]int64{
		"r_already": 1,
		"r_exact":   1, "r_custom": 1, "r_suffix": 3, "r_syn": 2, "r_contains": 4,
	}
	if got := loadBinding(t, store, 100); !reflect.DeepEqual(got, want) {
		t.Fatalf("persisted binding = %v, want %v", got, want)
	}
}

// ——— 规则 3：自定义规则开关 ———

func TestCustomRuleRoundIsSwitchable(t *testing.T) {
	_, store, db := newFixture(t)
	ctx := context.Background()

	seedType(t, db, 1, "动作", 1)
	seedCollect(t, db, 101, 1, nil)

	local := []binding.LocalType{{ID: 1, Name: "动作"}}
	remote := map[string]string{"r_custom": "动作目录"}
	custom := binding.ParseCustomRules("动作=动作目录\n")
	_, existing, err := store.Collect(ctx, 101)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}

	// useCustomRules=false skips the custom round; 动作目录 has no exact or
	// fuzzy hit, so nothing binds.
	if got := binding.MatchUnbound(local, remote, existing, custom, nil, false); len(got.New) != 0 || got.Bound != 0 {
		t.Fatalf("MatchUnbound(useCustomRules=false) = %+v, want empty New and Bound=0", got)
	}
	// useCustomRules=true binds the same remote through the custom round.
	if got := binding.MatchUnbound(local, remote, existing, custom, nil, true); !reflect.DeepEqual(got.New, map[string]int64{"r_custom": 1}) || got.Bound != 1 {
		t.Fatalf("MatchUnbound(useCustomRules=true) = %+v, want New={r_custom:1} Bound=1", got)
	}
}

// ——— 规则 8：目标 type 必须存在且 mid 一致，整体失败不落部分写入 ———

func TestBindManyRejectsInvalidTargetWithoutPartialWrite(t *testing.T) {
	svc, store, db := newFixture(t)
	ctx := context.Background()

	seedType(t, db, 10, "动作", 1)
	seedType(t, db, 11, "纪录片", 2) // belongs to a different mid
	seedCollect(t, db, 102, 1, map[string]int64{"r0": 1})

	// Missing target type: reject the whole call and write nothing.
	_, err := svc.BindMany(ctx, 102, map[string]int64{"r1": 10, "r2": 99})
	if !errors.Is(err, binding.ErrBindingTypeInvalid) {
		t.Fatalf("BindMany(missing type) err = %v, want ErrBindingTypeInvalid", err)
	}
	if got := loadBinding(t, store, 102); !reflect.DeepEqual(got, map[string]int64{"r0": 1}) {
		t.Fatalf("binding after failed BindMany = %v, want unchanged {r0:1}", got)
	}

	// Target type from another mid: reject, no partial write.
	_, err = svc.BindMany(ctx, 102, map[string]int64{"r1": 11})
	if !errors.Is(err, binding.ErrBindingTypeInvalid) {
		t.Fatalf("BindMany(wrong mid) err = %v, want ErrBindingTypeInvalid", err)
	}
	if got := loadBinding(t, store, 102); !reflect.DeepEqual(got, map[string]int64{"r0": 1}) {
		t.Fatalf("binding after failed BindMany = %v, want unchanged {r0:1}", got)
	}

	// Valid target binds (manual bind overwrites an existing positive value).
	got, err := svc.BindMany(ctx, 102, map[string]int64{"r0": 10})
	if err != nil {
		t.Fatalf("BindMany(valid) err = %v", err)
	}
	if !reflect.DeepEqual(got, map[string]int64{"r0": 10}) {
		t.Fatalf("BindMany(valid) = %v, want {r0:10}", got)
	}
	if persisted := loadBinding(t, store, 102); !reflect.DeepEqual(persisted, map[string]int64{"r0": 10}) {
		t.Fatalf("persisted binding = %v, want {r0:10}", persisted)
	}

	// Machine-code mapping feeds the 422 HTTP adapter.
	if code := binding.Code(binding.ErrBindingTypeInvalid); code != binding.CodeBindingTypeInvalid {
		t.Fatalf("Code(ErrBindingTypeInvalid) = %q, want %q", code, binding.CodeBindingTypeInvalid)
	}
}

// ——— 规则 10：Unbind 指定删除 / all 清空 ———

func TestUnbindSpecificAndAll(t *testing.T) {
	svc, store, db := newFixture(t)
	ctx := context.Background()

	seedCollect(t, db, 103, 1, map[string]int64{"r1": 10, "r2": 20})

	got, err := svc.Unbind(ctx, 103, []string{"r1"}, false)
	if err != nil {
		t.Fatalf("Unbind(specific): %v", err)
	}
	if !reflect.DeepEqual(got, map[string]int64{"r2": 20}) {
		t.Fatalf("Unbind(specific) = %v, want {r2:20}", got)
	}
	if persisted := loadBinding(t, store, 103); !reflect.DeepEqual(persisted, map[string]int64{"r2": 20}) {
		t.Fatalf("persisted after specific unbind = %v, want {r2:20}", persisted)
	}

	got, err = svc.Unbind(ctx, 103, nil, true)
	if err != nil {
		t.Fatalf("Unbind(all): %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("Unbind(all) = %v, want empty", got)
	}
	if persisted := loadBinding(t, store, 103); len(persisted) != 0 {
		t.Fatalf("persisted after all unbind = %v, want empty", persisted)
	}
}
