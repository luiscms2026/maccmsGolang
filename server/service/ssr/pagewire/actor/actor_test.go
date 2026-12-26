package actor

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/visibility"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/access"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/captcha"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/actorpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestLangFromPath(t *testing.T) {
	cases := map[string]string{
		"/actor/1.html":    "",
		"/en/actor/1.html": "en",
		"/zh-Hans/actor":   "zh-Hans",
		"/vod/1.html":      "",
		"/":                "",
	}
	for path, want := range cases {
		if got := langFromPath(path); got != want {
			t.Errorf("langFromPath(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestMapActorError(t *testing.T) {
	r := New(nil, nil, nil, Meta{SiteName: "测试站", DefaultLang: "zh-Hans"})
	cases := []struct {
		err    error
		status int
	}{
		{actorpage.ErrNotFound, http.StatusNotFound},
		{actorpage.ErrForbidden, http.StatusForbidden},
		{actorpage.ErrValidationFailed, http.StatusUnprocessableEntity},
		{actorpage.ErrContentListDisabled, http.StatusForbidden},
	}
	for _, c := range cases {
		res, err := r.mapActorError(c.err, &resolve.Site{Template: "default"}, "zh-Hans")
		if err != nil || res.Kind != resolve.KindReject || res.Status != c.status {
			t.Errorf("mapActorError(%v) = (%+v, %v), want reject %d", c.err, res, err, c.status)
		}
	}
	// VerificationRequired renders the theme verify wall page (miss), not a 403.
	res, err := r.mapActorError(actorpage.ErrVerificationRequired, &resolve.Site{Template: "default"}, "zh-Hans")
	if err != nil || res.Kind != resolve.KindMiss || res.Page == nil || res.Page.Template != "default/public/verify" || !res.NoStore {
		t.Errorf("mapActorError(VerificationRequired) = (%+v, %v), want miss + theme verify page + NoStore", res, err)
	}
	if res.Page.Data.Verify == nil || res.Page.Data.Verify.VerifyType != "show" || res.Page.Data.Verify.VerifyCookie != "mac_verify_show" {
		t.Errorf("verify data = %+v, want show + mac_verify_show", res.Page.Data.Verify)
	}
	if _, err := r.mapActorError(actorpage.ErrDependencyUnavailable, &resolve.Site{Template: "default"}, "zh-Hans"); err == nil {
		t.Fatalf("dependency_unavailable -> nil error, want a real error (502/503)")
	}
}

func TestResolverDispatch(t *testing.T) {
	r := New(nil, nil, nil, Meta{})
	// Non-actor route -> miss.
	res, err := r.Resolve(context.Background(), nil, resolve.Route{Kind: "vod", ID: "1"}, resolve.Request{Path: "/vod/1.html"})
	if err != nil || res.Kind != resolve.KindMiss {
		t.Fatalf("non-actor -> (%+v, %v), want miss", res, err)
	}
	// Detail with a member token but no identity resolver -> fail closed
	// before any actorpage read.
	r = New(nil, nil, func(resolve.Request) string { return "tok" }, Meta{})
	_, err = r.Resolve(context.Background(), nil, resolve.Route{Kind: "actor", ID: "1"}, resolve.Request{Path: "/actor/1.html"})
	if err == nil {
		t.Fatalf("actor detail with nil identity resolver -> nil error, want fail closed")
	}
}

func TestResolverBuildPages(t *testing.T) {
	r := New(nil, nil, nil, Meta{SiteName: "测试站", DefaultLang: "zh-Hans"})

	// List page.
	listPage := r.buildListPage(&resolve.Site{Template: "default"}, "zh-Hans", resolve.ActorData{
		SiteName: "测试站",
		Lang:     "zh-Hans",
		Alternates: []resolve.ActorAlternate{
			{Lang: "zh-Hans", Href: "/actor"},
			{Lang: "en", Href: "/en/actor"},
		},
		Items: []resolve.ActorCard{{ID: 1, Name: "张三"}},
	})
	if listPage.Template != "default/actor/index" || listPage.Title != "演员首页" || listPage.Canonical != "/actor" {
		t.Fatalf("list page = %+v, want template/title/canonical", listPage)
	}

	// Detail page (en language prefix is added to the canonical).
	detailPage := r.buildDetailPage(&resolve.Site{Template: "kanju"}, "en", resolve.ActorData{
		SiteName: "测试站",
		Lang:     "en",
		Actor:    &resolve.ActorCard{ID: 1, Name: "张三", URL: "/actor/1.html", Blurb: "简介"},
	})
	if detailPage.Template != "kanju/actor/detail" || detailPage.Title != "张三 - 测试站" || detailPage.Canonical != "/en/actor/1.html" || detailPage.Description != "简介" {
		t.Fatalf("detail page = %+v, want template/title/canonical/description", detailPage)
	}
}

// --- production adapters ---

func TestVisibleTypeScope(t *testing.T) {
	defs := map[uint16]access.Group{
		1: {ID: 1, Status: 1, Rules: []access.Key{access.TypeKey(1), access.TypeKey(2)}},
		2: {ID: 2, Status: 0, Rules: []access.Key{access.TypeKey(9)}}, // disabled group ignored
		3: {ID: 3, Status: 1, Rules: []access.Key{access.WildcardKey}},
	}
	all, visible := visibility.VisibleTypeScope(defs)
	if !all || visible != nil {
		t.Fatalf("wildcard scope = (%v, %v), want all", all, visible)
	}

	all, visible = visibility.VisibleTypeScope(map[uint16]access.Group{
		1: {ID: 1, Status: 1, Rules: []access.Key{access.TypeKey(1), access.TypeKey(2)}},
		2: {ID: 2, Status: 0, Rules: []access.Key{access.TypeKey(9)}},
	})
	if all || len(visible) != 2 || !visible[1] || !visible[2] {
		t.Fatalf("scope = (%v, %v), want ids {1,2}", all, visible)
	}
}

func TestAccessPolicyAllowDetail(t *testing.T) {
	// Member system off -> allow.
	p := NewAccessPolicy(nil, nil, nil, Config{MemberSystemEnabled: false}, nil)
	ok, err := p.AllowDetail(context.Background(), actorpage.Guest, 1)
	if err != nil || !ok {
		t.Fatalf("member system off -> (%v, %v), want allow", ok, err)
	}

	// Member system on + nil access service -> fail closed.
	p = NewAccessPolicy(nil, nil, nil, Config{MemberSystemEnabled: true}, nil)
	if _, err := p.AllowDetail(context.Background(), actorpage.Guest, 1); err == nil {
		t.Fatalf("nil access service -> nil error, want fail closed")
	}

	// Real access service over memory definitions.
	defs := access.NewMemoryDefinitions()
	defs.Set(access.Group{ID: 1, Status: 1, Rules: []access.Key{access.WildcardKey}, Popedom: map[access.Key]map[int]bool{access.WildcardKey: {2: true}}})
	accessSvc := access.New(defs, access.EffectiveGroupProviderFunc(func(context.Context, uint32, time.Time) ([]uint16, error) {
		return []uint16{1}, nil
	}))
	p = NewAccessPolicy(accessSvc, nil, defs, Config{MemberSystemEnabled: true}, nil)
	ok, err = p.AllowDetail(context.Background(), actorpage.Guest, 5)
	if err != nil || !ok {
		t.Fatalf("guest detail -> (%v, %v), want allow (wildcard group)", ok, err)
	}
}

func TestAccessPolicyHiddenTypeIDs(t *testing.T) {
	// popedom_filter off -> nil.
	p := NewAccessPolicy(nil, nil, nil, Config{PopedomFilter: false}, nil)
	ids, err := p.HiddenTypeIDs(context.Background(), actorpage.Guest)
	if err != nil || ids != nil {
		t.Fatalf("popedom off -> (%v, %v), want nil", ids, err)
	}

	// popedom_filter on, group allows only type 1, table has {1,2,3} -> hidden {2,3}.
	defs := access.NewMemoryDefinitions()
	defs.Set(access.Group{ID: 1, Status: 1, Rules: []access.Key{access.TypeKey(1)}})
	groupsSvc := &groupsStub{}
	p = NewAccessPolicy(nil, groupsSvc, defs, Config{PopedomFilter: true}, func(context.Context) ([]int32, error) {
		return []int32{1, 2, 3}, nil
	})
	ids, err = p.HiddenTypeIDs(context.Background(), actorpage.Guest)
	if err != nil || len(ids) != 2 || ids[0] != 2 || ids[1] != 3 {
		t.Fatalf("hidden = (%v, %v), want [2 3]", ids, err)
	}
}

// groupsStub is a tiny effective-group provider for the adapter test.
type groupsStub struct{}

func (groupsStub) EffectiveGroupIDs(context.Context, uint32, time.Time) ([]uint16, error) {
	return []uint16{1}, nil
}

func TestShowGate(t *testing.T) {
	// Disabled -> content_list_disabled.
	g := NewShowGate(nil, Config{ContentListEnabled: false})
	if err := g.CheckShow(context.Background(), ""); !errors.Is(err, actorpage.ErrContentListDisabled) {
		t.Fatalf("disabled -> %v, want content_list_disabled", err)
	}
	// Enabled, verify off -> allowed.
	g = NewShowGate(nil, Config{ContentListEnabled: true, ContentListVerify: false})
	if err := g.CheckShow(context.Background(), ""); err != nil {
		t.Fatalf("verify off -> %v, want nil", err)
	}
	// Enabled, verify on, no token -> verification_required.
	svc := captcha.New(captcha.NewMemoryStore(), nil)
	g = NewShowGate(svc, Config{ContentListEnabled: true, ContentListVerify: true})
	if err := g.CheckShow(context.Background(), ""); !errors.Is(err, actorpage.ErrVerificationRequired) {
		t.Fatalf("verify on no token -> %v, want verification_required", err)
	}
	// Enabled, verify on, unknown token -> verification_required.
	if err := g.CheckShow(context.Background(), "anything"); !errors.Is(err, actorpage.ErrVerificationRequired) {
		t.Fatalf("verify on bad token -> %v, want verification_required", err)
	}
}

func TestIdentityResolver(t *testing.T) {
	// nil service + non-empty token -> fail closed.
	idr := NewIdentityResolver(nil)
	if _, err := idr(context.Background(), "tok"); err == nil {
		t.Fatalf("nil service -> nil error, want fail closed")
	}
	// nil service + empty token -> guest.
	if id, err := idr(context.Background(), ""); err != nil || id.UserID != 0 || id.Authenticated {
		t.Fatalf("empty token -> (%v, %v), want guest", id, err)
	}

	// Real auth service over memory stores.
	store := auth.NewMemoryStore()
	store.Seed(&auth.User{ID: 7, Status: auth.StatusActive})
	tokens := auth.NewMemoryTokenStore()
	if err := tokens.Set(context.Background(), "tok", 7); err != nil {
		t.Fatalf("seed token: %v", err)
	}
	svc := auth.New(store, tokens, nil, auth.Deps{})
	idr = NewIdentityResolver(svc)
	id, err := idr(context.Background(), "tok")
	if err != nil || id.UserID != 7 || !id.Authenticated {
		t.Fatalf("valid token -> (%v, %v), want user 7 authenticated", id, err)
	}
	// Invalid token -> guest.
	id, err = idr(context.Background(), "nope")
	if err != nil || id.UserID != 0 || id.Authenticated {
		t.Fatalf("invalid token -> (%v, %v), want guest", id, err)
	}
}

func TestLoadConfig(t *testing.T) {
	db := newResolverDB(t)
	// Defaults apply with an empty config table.
	cfg, err := LoadConfig(context.Background(), db)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if !cfg.MemberSystemEnabled || !cfg.ContentListEnabled || cfg.ContentListVerify || cfg.PopedomFilter || cfg.DefaultLang != "zh-Hans" {
		t.Fatalf("defaults = %+v", cfg)
	}
	// Overridden values (the `config.value` column stores JSON: strings are
	// quoted, bools are bare).
	for _, kv := range [][3]string{
		{"user", "status", "false"},
		{"content_list", "enabled", "false"},
		{"content_list", "verify", "true"},
		{"content_list", "popedom_filter", "true"},
		{"lang", "default", `"en"`},
	} {
		if err := db.Exec(`INSERT INTO config (scope, name, value) VALUES (?, ?, ?)`, kv[0], kv[1], kv[2]).Error; err != nil {
			t.Fatalf("seed config: %v", err)
		}
	}
	cfg, err = LoadConfig(context.Background(), db)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.MemberSystemEnabled || cfg.ContentListEnabled || !cfg.ContentListVerify || !cfg.PopedomFilter || cfg.DefaultLang != "en" {
		t.Fatalf("overridden = %+v", cfg)
	}
}

// --- Resolver integration over a real SQLite-backed actorpage.Service ---

func TestResolverListAndDetailIntegration(t *testing.T) {
	db := newResolverDB(t)
	seedActor(t, db)

	urls := urlrule.New(urlrule.DefaultConfig(), nil)
	svc := actorpage.New(db, urls, actorpage.Config{
		SiteName:     "测试站",
		DefaultLang:  "zh-Hans",
		EnabledLangs: []string{"zh-Hans", "en"},
	}).WithAccessPolicy(allowPolicy{}).WithShowGate(allowGate{})

	r := New(svc, func(context.Context, string) (actorpage.Identity, error) { return actorpage.Guest, nil }, nil, Meta{
		SiteName:    "测试站",
		DefaultLang: "zh-Hans",
	})

	// List route.
	res, err := r.Resolve(context.Background(), &resolve.Site{Template: "default"}, resolve.Route{Kind: "actor", ID: ""}, resolve.Request{Path: "/actor", Query: map[string][]string{"page": {"1"}}})
	if err != nil || res.Kind != resolve.KindMiss || res.Page == nil {
		t.Fatalf("list -> (%+v, %v)", res, err)
	}
	if res.Page.Template != "default/actor/index" || res.Page.Canonical != "/actor?page=1" || res.Page.Data.Actors == nil || len(res.Page.Data.Actors.Items) != 1 {
		t.Fatalf("list page = %+v", res.Page)
	}

	// Detail route.
	res, err = r.Resolve(context.Background(), &resolve.Site{Template: "default"}, resolve.Route{Kind: "actor", ID: "1"}, resolve.Request{Path: "/actor/1.html"})
	if err != nil || res.Kind != resolve.KindMiss || res.Page == nil || res.Page.Data.Actors == nil || res.Page.Data.Actors.Actor == nil {
		t.Fatalf("detail -> (%+v, %v)", res, err)
	}
	if res.Page.Template != "default/actor/detail" || res.Page.Canonical != "/actor/1.html" || res.Page.Title != "张三 - 测试站" {
		t.Fatalf("detail page = %+v", res.Page)
	}

	// Unknown filter -> 422 reject.
	res, err = r.Resolve(context.Background(), &resolve.Site{Template: "default"}, resolve.Route{Kind: "actor", ID: ""}, resolve.Request{Path: "/actor", Query: map[string][]string{"bogus": {"1"}}})
	if err != nil || res.Kind != resolve.KindReject || res.Status != http.StatusUnprocessableEntity {
		t.Fatalf("unknown filter -> (%+v, %v), want reject 422", res, err)
	}
}

// --- test doubles (Resolver integration only; never production) ---

type allowPolicy struct{}

func (allowPolicy) AllowDetail(context.Context, actorpage.Identity, int32) (bool, error) {
	return true, nil
}
func (allowPolicy) HiddenTypeIDs(context.Context, actorpage.Identity) ([]int32, error) {
	return nil, nil
}

type allowGate struct{}

func (allowGate) CheckShow(context.Context, string) error { return nil }

// --- SQLite schema + seed (synthetic data only) ---

var resolverTables = map[string]string{
	"type": `CREATE TABLE type (
		id INTEGER PRIMARY KEY AUTOINCREMENT, pid INTEGER NOT NULL DEFAULT 0, status INTEGER NOT NULL DEFAULT 1
	)`,
	"actor": `CREATE TABLE actor (
		id INTEGER PRIMARY KEY AUTOINCREMENT, type_id INTEGER NOT NULL DEFAULT 0,
		type_id_1 INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '',
		en TEXT NOT NULL DEFAULT '', alias TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0,
		letter TEXT NOT NULL DEFAULT '', sex TEXT NOT NULL DEFAULT '', color TEXT NOT NULL DEFAULT '',
		pic TEXT NOT NULL DEFAULT '', blurb TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '',
		area TEXT NOT NULL DEFAULT '', height TEXT NOT NULL DEFAULT '', weight TEXT NOT NULL DEFAULT '',
		birthday TEXT NOT NULL DEFAULT '', birth_area TEXT NOT NULL DEFAULT '', blood TEXT NOT NULL DEFAULT '',
		starsign TEXT NOT NULL DEFAULT '', school TEXT NOT NULL DEFAULT '', works TEXT NOT NULL DEFAULT '',
		level INTEGER NOT NULL DEFAULT 0, hits INTEGER NOT NULL DEFAULT 0, hits_day INTEGER NOT NULL DEFAULT 0,
		hits_week INTEGER NOT NULL DEFAULT 0, hits_month INTEGER NOT NULL DEFAULT 0, score REAL NOT NULL DEFAULT 0,
		score_num INTEGER NOT NULL DEFAULT 0, up INTEGER NOT NULL DEFAULT 0, down INTEGER NOT NULL DEFAULT 0,
		jump_url TEXT NOT NULL DEFAULT '', content TEXT, created_at DATETIME, updated_at DATETIME, recycled_at DATETIME
	)`,
	"actor_i18n": `CREATE TABLE actor_i18n (
		actor_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '',
		alias TEXT NOT NULL DEFAULT '', blurb TEXT NOT NULL DEFAULT '', content TEXT,
		area TEXT NOT NULL DEFAULT '', birth_area TEXT NOT NULL DEFAULT '', starsign TEXT NOT NULL DEFAULT '',
		school TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', works TEXT NOT NULL DEFAULT '',
		tag TEXT NOT NULL DEFAULT '', class TEXT NOT NULL DEFAULT '', PRIMARY KEY (actor_id, lang)
	)`,
	"role": `CREATE TABLE role (
		id INTEGER PRIMARY KEY AUTOINCREMENT, vod_id INTEGER NOT NULL DEFAULT 0,
		actor_id INTEGER NOT NULL DEFAULT 0, actor_name TEXT NOT NULL DEFAULT '',
		name TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0,
		remarks TEXT NOT NULL DEFAULT '', pic TEXT NOT NULL DEFAULT '', sort INTEGER NOT NULL DEFAULT 0,
		updated_at DATETIME, recycled_at DATETIME
	)`,
	"role_i18n": `CREATE TABLE role_i18n (
		role_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '',
		remarks TEXT NOT NULL DEFAULT '', PRIMARY KEY (role_id, lang)
	)`,
	"vod": `CREATE TABLE vod (
		id INTEGER PRIMARY KEY AUTOINCREMENT, type_id INTEGER NOT NULL DEFAULT 0,
		type_id_1 INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '',
		status INTEGER NOT NULL DEFAULT 0, pic TEXT NOT NULL DEFAULT '', pic_thumb TEXT NOT NULL DEFAULT '',
		remarks TEXT NOT NULL DEFAULT '', area TEXT NOT NULL DEFAULT '', year INTEGER NOT NULL DEFAULT 0,
		updated_at DATETIME, recycled_at DATETIME
	)`,
	"vod_i18n": `CREATE TABLE vod_i18n (
		vod_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '',
		remarks TEXT NOT NULL DEFAULT '', PRIMARY KEY (vod_id, lang)
	)`,
	"vod_person": `CREATE TABLE vod_person (
		id INTEGER PRIMARY KEY AUTOINCREMENT, vod_id INTEGER NOT NULL, role INTEGER NOT NULL DEFAULT 1,
		name TEXT NOT NULL DEFAULT ''
	)`,
	"content_class": `CREATE TABLE content_class (
		mid INTEGER NOT NULL, rid INTEGER NOT NULL, class_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (mid, rid, class_id)
	)`,
	"class": `CREATE TABLE class (
		id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '', mid INTEGER NOT NULL DEFAULT 0
	)`,
	"content_tag": `CREATE TABLE content_tag (
		mid INTEGER NOT NULL, rid INTEGER NOT NULL, tag_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (mid, rid, tag_id)
	)`,
	"tag": `CREATE TABLE tag (
		id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT ''
	)`,
	"config": `CREATE TABLE config (
		id INTEGER PRIMARY KEY AUTOINCREMENT, scope TEXT NOT NULL DEFAULT '',
		name TEXT NOT NULL DEFAULT '', value TEXT
	)`,
}

func newResolverDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "actorresolver.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for name, ddl := range resolverTables {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
	}
	return db
}

func seedActor(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.Exec(`INSERT INTO actor (id, type_id, name, en, alias, status, letter, sex, pic, blurb, remarks, area, level, up, content, updated_at)
		VALUES (1, 1, '张三', 'zhangsan', '小张', 1, 'A', '男', '/pic/1', 'blurb-张三', 'rem', '中国内地', 2, 3, 'content', ?)`, time.Now()).Error; err != nil {
		t.Fatalf("seed actor: %v", err)
	}
}
