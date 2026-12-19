package resourcehub

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/collectcfg"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/extprovider"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/sitecheck"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/source"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/sourcecheck"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/synctypes"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/playerconfig"
)

// fakeGetter implements source.Getter, recording every call and serving
// synthetic bodies by exact URL.
type fakeGetter struct {
	mu    sync.Mutex
	calls []string
	byURL map[string]string
	err   error
}

func (f *fakeGetter) Get(_ context.Context, u string, _ int) (*source.Response, error) {
	f.mu.Lock()
	f.calls = append(f.calls, u)
	f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	body, ok := f.byURL[u]
	if !ok {
		return nil, fmt.Errorf("fakeGetter: no response for %s", u)
	}
	return &source.Response{Status: 200, Body: body}, nil
}

func (f *fakeGetter) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

// fakeCatalog implements CatalogFetcher.
type fakeCatalog struct {
	sites            []Site
	cloudUnavailable bool
	err              error
}

func (f *fakeCatalog) Fetch(_ context.Context) ([]Site, bool, error) {
	return f.sites, f.cloudUnavailable, f.err
}

// fakeTasks implements TaskCreator.
type fakeTasks struct {
	created []TimingTask
	err     error
}

func (f *fakeTasks) Create(_ context.Context, t TimingTask) (map[string]any, error) {
	f.created = append(f.created, t)
	if f.err != nil {
		return nil, f.err
	}
	return map[string]any{"id": len(f.created)}, nil
}

// fakeRemote implements synctypes.RemoteFetcher.
type fakeRemote struct {
	cats map[string]string
	err  error
}

func (f *fakeRemote) FetchCategories(_ context.Context, _ int64) (map[string]string, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.cats, nil
}

// harness wires a Service over all in-memory stores and fakes.
type harness struct {
	svc       *Service
	getter    *fakeGetter
	store     *MemoryStore
	collect   *collectcfg.MemoryStore
	types     *synctypes.MemoryStore
	players   *playerconfig.MemoryStore
	providers *extprovider.MemoryStore
	checks    *sitecheck.MemoryStore
	catalog   *fakeCatalog
	tasks     *fakeTasks
	remote    *fakeRemote
}

func newHarness() *harness {
	h := &harness{
		getter:    &fakeGetter{byURL: map[string]string{}},
		store:     NewMemoryStore(),
		collect:   collectcfg.NewMemoryStore(),
		types:     synctypes.NewMemoryStore(),
		players:   playerconfig.NewMemoryStore(),
		providers: extprovider.NewMemoryStore(),
		checks:    sitecheck.NewMemoryStore(),
		catalog:   &fakeCatalog{},
		tasks:     &fakeTasks{},
		remote:    &fakeRemote{cats: map[string]string{}},
	}
	h.svc = New(Config{
		Store:     h.store,
		Collect:   collectcfg.New(h.collect, collectcfg.Options{}),
		Types:     synctypes.New(h.types, h.remote),
		Players:   playerconfig.New(h.players, playerconfig.LangPolicy{}),
		Providers: extprovider.New(h.providers),
		Getter:    h.getter,
		Checks:    sitecheck.New(h.checks, sitecheck.Options{}),
		Catalog:   h.catalog,
		Tasks:     h.tasks,
		Now:       func() time.Time { return time.Unix(0, 0) },
	})
	return h
}

// TestUnknownURLRejectedAcrossEndpoints is the G5 whitelist hard constraint: a
// URL in none of the three sets must be rejected with resource_hub_unknown_url
// by every orchestration endpoint, and no outbound probe may be issued.
func TestUnknownURLRejectedAcrossEndpoints(t *testing.T) {
	const unknown = "http://nowhere.example/api"
	cases := []struct {
		name string
		run  func(h *harness) error
	}{
		{"check", func(h *harness) error { _, err := h.svc.Check(context.Background(), unknown, 1); return err }},
		{"auto_player", func(h *harness) error { _, err := h.svc.AutoPlayer(context.Background(), unknown, 1); return err }},
		{"sync_types", func(h *harness) error { _, err := h.svc.SyncTypes(context.Background(), unknown); return err }},
		{"auto_config", func(h *harness) error { _, err := h.svc.AutoConfig(context.Background(), unknown, 1); return err }},
		{"quick_collect", func(h *harness) error { _, err := h.svc.QuickCollect(context.Background(), unknown, 1); return err }},
		{"add_timing", func(h *harness) error { _, err := h.svc.AddTiming(context.Background(), unknown, 24, 1); return err }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness()
			err := tc.run(h)
			if err == nil {
				t.Fatal("err = nil, want sourcecheck.ErrUnknownURL")
			}
			if !errors.Is(err, sourcecheck.ErrUnknownURL) {
				t.Fatalf("errors.Is(err, ErrUnknownURL) = false, err = %v", err)
			}
			if got := Code(err); got != "resource_hub_unknown_url" {
				t.Fatalf("Code(err) = %q, want resource_hub_unknown_url", got)
			}
			if n := h.getter.callCount(); n != 0 {
				t.Fatalf("getter calls = %d, want 0 (zero outbound for unknown URL)", n)
			}
		})
	}
}

// TestCheckKnownCollectURL probes a whitelisted collect URL and records an Ok
// health result.
func TestCheckKnownCollectURL(t *testing.T) {
	h := newHarness()
	h.store.SeedCollect(collectcfg.Row{ID: 1, Name: "C", URL: "http://c.example/api", Type: 1, Mid: 1})
	h.getter.byURL["http://c.example/api?ac=list&pg=1"] = `{"page":1,"pagecount":1,"total":42,"list":[]}`

	res, err := h.svc.Check(context.Background(), "http://c.example/api", 1)
	if err != nil {
		t.Fatalf("Check err = %v, want nil", err)
	}
	if res.Total != 42 {
		t.Fatalf("Total = %d, want 42", res.Total)
	}
	if res.CheckStatus != int(sitecheck.StatusOk) {
		t.Fatalf("CheckStatus = %d, want 1", res.CheckStatus)
	}
	row, err := h.checks.FindByHash(context.Background(), sitecheck.Hash("http://c.example/api"))
	if err != nil {
		t.Fatalf("FindByHash err = %v", err)
	}
	if row.Status != sitecheck.StatusOk || row.CheckError != "" {
		t.Fatalf("health row = %+v, want Ok with empty error", row)
	}
}

// TestCheckUnreachableRecordsFailed maps a probe failure onto a Failed health
// result and surfaces collect_source_unreachable.
func TestCheckUnreachableRecordsFailed(t *testing.T) {
	h := newHarness()
	h.store.SeedCollect(collectcfg.Row{ID: 1, Name: "C", URL: "http://c.example/api", Type: 1, Mid: 1})
	h.getter.err = errors.New("boom")

	_, err := h.svc.Check(context.Background(), "http://c.example/api", 1)
	if !errors.Is(err, source.ErrUnreachable) {
		t.Fatalf("Check err = %v, want source.ErrUnreachable", err)
	}
	if got := Code(err); got != source.CodeUnreachable {
		t.Fatalf("Code(err) = %q, want %q", got, source.CodeUnreachable)
	}
	row, rerr := h.checks.FindByHash(context.Background(), sitecheck.Hash("http://c.example/api"))
	if rerr != nil {
		t.Fatalf("FindByHash err = %v", rerr)
	}
	if row.Status != sitecheck.StatusFailed || row.CheckError != string(sitecheck.Network) {
		t.Fatalf("health row = %+v, want Failed/network", row)
	}
}

// TestCheckValidation rejects bad input without any probe.
func TestCheckValidation(t *testing.T) {
	h := newHarness()
	if _, err := h.svc.Check(context.Background(), "", 1); !errors.Is(err, ErrValidation) {
		t.Fatalf("Check(empty url) err = %v, want ErrValidation", err)
	}
	if _, err := h.svc.Check(context.Background(), "http://x.example", 3); !errors.Is(err, ErrValidation) {
		t.Fatalf("Check(bad type) err = %v, want ErrValidation", err)
	}
	if n := h.getter.callCount(); n != 0 {
		t.Fatalf("getter calls = %d, want 0", n)
	}
}

// TestAutoPlayerJSONCreatesPlayers reuses the D02 player dictionary to create
// missing players from a JSON detail page.
func TestAutoPlayerJSONCreatesPlayers(t *testing.T) {
	h := newHarness()
	h.store.SeedCustom(Site{Name: "X", URL: "http://c.example/api", Type: 1, Mid: 1, Category: "custom"})
	h.getter.byURL["http://c.example/api?ac=detail&pg=1"] =
		`{"list":[{"vod_play_from":"m3u8$$$kk"},{"vod_play_from":"m3u8$$$dplayer"}]}`

	res, err := h.svc.AutoPlayer(context.Background(), "http://c.example/api", 1)
	if err != nil {
		t.Fatalf("AutoPlayer err = %v, want nil", err)
	}
	wantFroms := []string{"m3u8", "kk", "dplayer"}
	if len(res.Players) != len(wantFroms) || res.Added != 3 {
		t.Fatalf("res = %+v, want players %v added 3", res, wantFroms)
	}
	rows := h.players.Snapshot(playerconfig.KindPlayer)
	if len(rows) != 3 {
		t.Fatalf("player rows = %d, want 3", len(rows))
	}
	got := map[string]playerconfig.Row{}
	for _, r := range rows {
		got[r.Code] = r
	}
	for _, code := range wantFroms {
		if _, ok := got[code]; !ok {
			t.Fatalf("player %q not created", code)
		}
	}
	if got["m3u8"].Status != 1 || got["m3u8"].ShowName != "m3u8播放器" {
		t.Fatalf("m3u8 row = %+v", got["m3u8"])
	}
}

// TestAutoPlayerDuplicateSkipped skips an already-existing player code.
func TestAutoPlayerDuplicateSkipped(t *testing.T) {
	h := newHarness()
	h.store.SeedCustom(Site{Name: "X", URL: "http://c.example/api", Type: 1, Mid: 1, Category: "custom"})
	h.players = playerconfig.NewMemoryStore(playerconfig.SeededRow{
		Kind: playerconfig.KindPlayer,
		Row:  playerconfig.Row{ID: 1, Code: "m3u8", Name: "m3u8", Status: 1},
	})
	h.svc.players = playerconfig.New(h.players, playerconfig.LangPolicy{})
	h.getter.byURL["http://c.example/api?ac=detail&pg=1"] =
		`{"list":[{"vod_play_from":"m3u8$$$kk"}]}`

	res, err := h.svc.AutoPlayer(context.Background(), "http://c.example/api", 1)
	if err != nil {
		t.Fatalf("AutoPlayer err = %v", err)
	}
	if res.Added != 1 {
		t.Fatalf("Added = %d, want 1 (m3u8 already exists)", res.Added)
	}
	if len(res.Players) != 2 {
		t.Fatalf("Players = %v, want [m3u8 kk]", res.Players)
	}
}

// TestAutoPlayerNoPlayerFound returns the v11 no-player error when the detail
// page carries no play sources.
func TestAutoPlayerNoPlayerFound(t *testing.T) {
	h := newHarness()
	h.store.SeedCustom(Site{Name: "X", URL: "http://c.example/api", Type: 1, Mid: 1, Category: "custom"})
	h.getter.byURL["http://c.example/api?ac=detail&pg=1"] = `{"list":[]}`

	_, err := h.svc.AutoPlayer(context.Background(), "http://c.example/api", 1)
	if !errors.Is(err, ErrNoPlayerFound) {
		t.Fatalf("err = %v, want ErrNoPlayerFound", err)
	}
	if got := Code(err); got != CodeNoPlayerFound {
		t.Fatalf("Code(err) = %q, want %q", got, CodeNoPlayerFound)
	}
}

// TestAutoPlayerXML reads the v11 XML <video><dt> nodes.
func TestAutoPlayerXML(t *testing.T) {
	h := newHarness()
	h.store.SeedCustom(Site{Name: "X", URL: "http://c.example/api", Type: 2, Mid: 1, Category: "custom"})
	h.getter.byURL["http://c.example/api?ac=detail&pg=1"] =
		`<rss><list page="1" pagecount="1" recordcount="1"><video><dt>m3u8$$$dplayer</dt></video></list></rss>`

	res, err := h.svc.AutoPlayer(context.Background(), "http://c.example/api", 1)
	if err != nil {
		t.Fatalf("AutoPlayer err = %v, want nil", err)
	}
	if res.Added != 2 {
		t.Fatalf("Added = %d, want 2", res.Added)
	}
}

// TestSyncTypesReusesSynctypes reuses the synctypes service to build remote
// categories into the local type tree for a reused collect row.
func TestSyncTypesReusesSynctypes(t *testing.T) {
	h := newHarness()
	h.store.SeedCollect(collectcfg.Row{ID: 7, Name: "Existing", URL: "http://x.example/api", Type: 1, Mid: 1})
	h.types.SeedCollect(7, 1, nil)
	h.remote.cats = map[string]string{"1": "动作", "2": "科幻"}

	res, err := h.svc.SyncTypes(context.Background(), "http://x.example/api")
	if err != nil {
		t.Fatalf("SyncTypes err = %v, want nil", err)
	}
	if res.CollectCreated {
		t.Fatalf("CollectCreated = true, want false")
	}
	if res.CollectID != 7 {
		t.Fatalf("CollectID = %d, want 7", res.CollectID)
	}
	if res.Added != 2 || res.Skipped != 0 {
		t.Fatalf("res = %+v, want added 2 skipped 0", res)
	}
	types, err := h.types.ListTypes(context.Background(), 1)
	if err != nil {
		t.Fatalf("ListTypes err = %v", err)
	}
	if len(types) != 2 {
		t.Fatalf("type rows = %d, want 2", len(types))
	}
}

// TestEnsureCollectCreatesFromCustomSite verifies addToCollect creates the
// collect row via collectcfg with name/url/type/mid (no appid/appkey/param copy).
func TestEnsureCollectCreatesFromCustomSite(t *testing.T) {
	h := newHarness()
	h.store.SeedCustom(Site{Name: "X", URL: "http://x.example/api", Type: 1, Mid: 2, Category: "custom"})
	h.types.SeedCollect(1, 2, nil) // collectcfg assigns id 1 to the first insert
	h.remote.cats = map[string]string{"1": "动作"}

	res, err := h.svc.SyncTypes(context.Background(), "http://x.example/api")
	if err != nil {
		t.Fatalf("SyncTypes err = %v, want nil", err)
	}
	if !res.CollectCreated {
		t.Fatalf("CollectCreated = false, want true")
	}
	if res.CollectID != 1 {
		t.Fatalf("CollectID = %d, want 1", res.CollectID)
	}
	row, err := h.collect.Find(context.Background(), 1)
	if err != nil {
		t.Fatalf("collect Find err = %v", err)
	}
	if row.URL != "http://x.example/api" || row.Name != "X" || row.Mid != 2 || row.Type != 1 {
		t.Fatalf("collect row = %+v", row)
	}
	if row.AppID != "" || row.AppKey != "" || row.Param != "" {
		t.Fatalf("collect row auth = appid %q appkey %q param %q, want empty", row.AppID, row.AppKey, row.Param)
	}
}

// TestAutoConfig binds and adds players; a no-player outcome is not a failure.
func TestAutoConfig(t *testing.T) {
	h := newHarness()
	h.store.SeedCollect(collectcfg.Row{ID: 7, Name: "Existing", URL: "http://x.example/api", Type: 1, Mid: 1})
	h.types.SeedCollect(7, 1, nil)
	h.store.SeedCustom(Site{Name: "X", URL: "http://x.example/api", Type: 1, Mid: 1, Category: "custom"})
	h.types.SeedType(synctypes.Type{ID: 1, Name: "动作", En: "dongzuo", Mid: 1})
	h.remote.cats = map[string]string{"1": "动作"}
	h.getter.byURL["http://x.example/api?ac=detail&pg=1"] = `{"list":[{"vod_play_from":"m3u8"}]}`

	res, err := h.svc.AutoConfig(context.Background(), "http://x.example/api", 1)
	if err != nil {
		t.Fatalf("AutoConfig err = %v, want nil", err)
	}
	if res.Bound != 1 || res.Total != 1 {
		t.Fatalf("bind = %+v, want bound 1 total 1", res)
	}
	if res.PlayersAdded != 1 || len(res.Players) != 1 {
		t.Fatalf("players = %+v, want added 1", res)
	}
}

// TestAutoConfigNoPlayerNotFailure treats a no-player detail page as zero
// players added, not an error.
func TestAutoConfigNoPlayerNotFailure(t *testing.T) {
	h := newHarness()
	h.store.SeedCollect(collectcfg.Row{ID: 7, Name: "Existing", URL: "http://x.example/api", Type: 1, Mid: 1})
	h.types.SeedCollect(7, 1, nil)
	h.store.SeedCustom(Site{Name: "X", URL: "http://x.example/api", Type: 1, Mid: 1, Category: "custom"})
	h.remote.cats = map[string]string{"1": "动作"}
	h.getter.byURL["http://x.example/api?ac=detail&pg=1"] = `{"list":[]}`

	res, err := h.svc.AutoConfig(context.Background(), "http://x.example/api", 1)
	if err != nil {
		t.Fatalf("AutoConfig err = %v, want nil", err)
	}
	if res.PlayersAdded != 0 {
		t.Fatalf("PlayersAdded = %d, want 0", res.PlayersAdded)
	}
}

// TestAddTiming creates the weekly hourly collect_run task with the v11 name and
// param.
func TestAddTiming(t *testing.T) {
	h := newHarness()
	h.store.SeedCollect(collectcfg.Row{ID: 7, Name: "Existing", URL: "http://x.example/api", Type: 1, Mid: 1})

	res, err := h.svc.AddTiming(context.Background(), "http://x.example/api", 24, 1)
	if err != nil {
		t.Fatalf("AddTiming err = %v, want nil", err)
	}
	if res.CollectID != 7 || res.CollectCreated {
		t.Fatalf("res = %+v, want collect 7 reused", res)
	}
	if len(h.tasks.created) != 1 {
		t.Fatalf("tasks created = %d, want 1", len(h.tasks.created))
	}
	task := h.tasks.created[0]
	if task.Name != timingTaskName("http://x.example/api", 24) {
		t.Fatalf("task name = %q", task.Name)
	}
	if task.ActionType != "collect_run" || task.ScheduleType != "weekly_hourly" {
		t.Fatalf("task = %+v", task)
	}
	if task.Param["collect_id"] != int64(7) || task.Param["ac"] != "hours" || task.Param["h"] != 24 {
		t.Fatalf("task param = %+v", task.Param)
	}
	if task.Hours != allHoursString() || task.Weeks != timingWeeks {
		t.Fatalf("task schedule = %+v", task)
	}
}

// TestAddTimingAllHours uses ac=all for hours=0.
func TestAddTimingAllHours(t *testing.T) {
	h := newHarness()
	h.store.SeedCollect(collectcfg.Row{ID: 7, Name: "Existing", URL: "http://x.example/api", Type: 1, Mid: 1})

	if _, err := h.svc.AddTiming(context.Background(), "http://x.example/api", 0, 1); err != nil {
		t.Fatalf("AddTiming err = %v", err)
	}
	task := h.tasks.created[0]
	if task.Param["ac"] != "all" {
		t.Fatalf("task param = %+v, want ac=all", task.Param)
	}
	if task.Name != timingTaskName("http://x.example/api", 0) {
		t.Fatalf("task name = %q", task.Name)
	}
}

// TestAddTimingInvalidHours rejects an hour outside the v10 schedule choices.
func TestAddTimingInvalidHours(t *testing.T) {
	h := newHarness()
	_, err := h.svc.AddTiming(context.Background(), "http://x.example/api", 5, 1)
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("err = %v, want ErrValidation", err)
	}
	if len(h.tasks.created) != 0 {
		t.Fatalf("tasks created = %d, want 0", len(h.tasks.created))
	}
}

// TestAddTimingDuplicateName surfaces the v11 duplicate-name error.
func TestAddTimingDuplicateName(t *testing.T) {
	h := newHarness()
	h.store.SeedCollect(collectcfg.Row{ID: 7, Name: "Existing", URL: "http://x.example/api", Type: 1, Mid: 1})
	h.tasks.err = ErrTaskNameDuplicate

	_, err := h.svc.AddTiming(context.Background(), "http://x.example/api", 24, 1)
	if !errors.Is(err, ErrTaskNameDuplicate) {
		t.Fatalf("err = %v, want ErrTaskNameDuplicate", err)
	}
	if got := Code(err); got != CodeTaskNameDuplicate {
		t.Fatalf("Code(err) = %q, want %q", got, CodeTaskNameDuplicate)
	}
}

// TestCatalogMerge groups cloud sites, appends the custom group, and enriches
// with collect id and health.
func TestCatalogMerge(t *testing.T) {
	h := newHarness()
	h.catalog.sites = []Site{
		{Name: "C1", URL: "http://cloud.example/a", Type: 1, Category: "vod", Recommend: 1, Verified: 1},
		{Name: "C2", URL: "http://cloud.example/b", Type: 2, Category: "art"},
	}
	h.store.SeedCustom(Site{Name: "X", URL: "http://x.example/api", Type: 1, Mid: 2, Category: "custom"})
	h.store.SeedCollect(collectcfg.Row{ID: 9, Name: "C1", URL: "http://cloud.example/a", Type: 1, Mid: 1})
	h.store.SeedHealth("http://cloud.example/a", Health{Status: 1})

	cat, err := h.svc.Catalog(context.Background())
	if err != nil {
		t.Fatalf("Catalog err = %v", err)
	}
	if cat.CloudUnavailable {
		t.Fatalf("CloudUnavailable = true, want false")
	}
	// fixed six categories + custom.
	if len(cat.Groups) != 7 {
		t.Fatalf("groups = %d, want 7", len(cat.Groups))
	}
	if cat.Groups[0].Category != "main" || cat.Groups[5].Category != "midnight" {
		t.Fatalf("group order = %v", catGroups(cat))
	}
	vod := cat.Groups[1]
	if vod.Category != "vod" || len(vod.Sites) != 1 {
		t.Fatalf("vod group = %+v", vod)
	}
	c1 := vod.Sites[0]
	if c1.CollectID == nil || *c1.CollectID != 9 {
		t.Fatalf("C1 CollectID = %v, want 9", c1.CollectID)
	}
	if c1.Health.Status != 1 {
		t.Fatalf("C1 health = %+v, want status 1", c1.Health)
	}
	custom := cat.Groups[6]
	if custom.Category != "custom" || len(custom.Sites) != 1 || custom.Sites[0].URL != "http://x.example/api" {
		t.Fatalf("custom group = %+v", custom)
	}
}

// TestProvidersProjectsList reuses extprovider and projects the read-only shape.
func TestProvidersProjectsList(t *testing.T) {
	h := newHarness()
	h.providers.SeedRow(extprovider.Row{ID: 1, Code: "p1", Name: "P1", Enabled: 1, Type: extprovider.TypeAPI})

	res, err := h.svc.Providers(context.Background(), 1, 20)
	if err != nil {
		t.Fatalf("Providers err = %v", err)
	}
	if res.Total != 1 || len(res.Items) != 1 {
		t.Fatalf("res = %+v, want 1 item", res)
	}
	it := res.Items[0]
	if it.Code != "p1" || it.Name != "P1" || it.Enabled != 1 || it.Type != "api" {
		t.Fatalf("item = %+v", it)
	}
}

// TestCodeFanOut maps reused-package errors through the single Code hook.
func TestCodeFanOut(t *testing.T) {
	if got := Code(sourcecheck.ErrUnknownURL); got != "resource_hub_unknown_url" {
		t.Fatalf("Code(ErrUnknownURL) = %q", got)
	}
	if got := Code(source.ErrUnreachable); got != "collect_source_unreachable" {
		t.Fatalf("Code(ErrUnreachable) = %q", got)
	}
	if got := Code(ErrNoPlayerFound); got != "resource_hub_no_player_found" {
		t.Fatalf("Code(ErrNoPlayerFound) = %q", got)
	}
	if got := Code(errors.New("other")); got != "" {
		t.Fatalf("Code(other) = %q, want empty", got)
	}
}

func catGroups(cat *Catalog) []string {
	out := make([]string, 0, len(cat.Groups))
	for _, g := range cat.Groups {
		out = append(out, g.Category)
	}
	return out
}
