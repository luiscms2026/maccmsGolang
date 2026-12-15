// Package t30 is the D13 cross-package integration slice for the live category
// module (server/service/live/category). It verifies the two rules the
// category slice owns — category CRUD and the delete-time channel migration
// (删除分类把频道 cate_id 置 0，返回 moved 数) — hold when composed with the
// other D13 slices that read the same `live` rows:
//
//   - visibility (server/service/live/visibility): the single-condition public
//     visibility predicate (live.status=1). The migration's cate_id=0 result
//     must stay visible (issue #1388) and the owning category's status must
//     NOT gate channel visibility (v11 LivePublicService::visibleQuery).
//   - hits (server/service/live/hits): the persisted counter snapshot is keyed
//     by the channel only, so it survives the migration unchanged.
//   - channels (server/service/live/channels): shares the same guarded-scheme /
//     validation_failed vocabulary (both delegate to service/vod/sources).
//
// It owns no rule of its own. The only glue is one test fixture that
// implements category.Store, visibility.Store and hits.Store over a SINGLE
// in-memory model of the two tables (live_category + live), the way a GORM
// adapter would sit over MySQL. No database, cache, network or HTTP adapter is
// involved; all values are synthetic.
//
// Scope / 待联调 (pending wiring): the channel write slice (LiveService) that
// validates cate_id against live_category, the public list/detail assembly, the
// 300s hit-visible cache, page-cache invalidation (bumpDomain) and the real
// Pinyin transliteration are not implemented in any service slice yet; they
// remain integration-layer wiring items and are out of scope here.
package t30

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/live/category"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/channels"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/hits"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/visibility"
)

// syntheticSlug is a deterministic stand-in for v11 Pinyin::slug: lower-case,
// spaces become hyphens, bounded to maxLen runes. The real transliteration is a
// separate dependency wired by the integrator; the category slice owns only the
// fallback rule (empty en → slug(name)).
func syntheticSlug(name string, maxLen int) string {
	s := strings.ToLower(name)
	s = strings.NewReplacer(" ", "-").Replace(s)
	r := []rune(s)
	if maxLen > 0 && len(r) > maxLen {
		r = r[:maxLen]
	}
	return string(r)
}

// liveSeed seeds one live channel row in the shared fixture model.
type liveSeed struct {
	cateID uint32
	status visibility.Status
	snap   hits.Snapshot
}

// liveRow is one live channel row: its owning category (cate_id), its
// on/off-shelf status and its persisted hit counters.
type liveRow struct {
	cateID   uint32
	status   visibility.Status
	snapshot hits.Snapshot
}

// fixture is the shared in-memory model of the two live tables
// (live_category + live). It implements category.Store, visibility.Store and
// hits.Store over the SAME rows, so the three D13 slices are exercised against
// one database exactly as a GORM adapter would sit over MySQL. It is test-only:
// synthetic values, no DB/cache/network.
type fixture struct {
	mu         sync.Mutex
	categories map[uint32]*category.Category
	lives      map[uint32]*liveRow
	nextCatID  uint32
}

// newFixture builds a fixture seeded with the given categories and live rows.
// The next category id is max(seed ids)+1 (or 1 for an empty seed), mirroring
// the in-memory store's id assignment so tests stay deterministic.
func newFixture(cats []category.Category, lives map[uint32]liveSeed) *fixture {
	f := &fixture{
		categories: make(map[uint32]*category.Category, len(cats)),
		lives:      make(map[uint32]*liveRow, len(lives)),
		nextCatID:  1,
	}
	for _, c := range cats {
		if c.ID >= f.nextCatID {
			f.nextCatID = c.ID + 1
		}
		cp := c
		f.categories[c.ID] = &cp
	}
	for id, s := range lives {
		f.lives[id] = &liveRow{cateID: s.cateID, status: s.status, snapshot: s.snap}
	}
	return f
}

// seedLive inserts one live channel row, for shaping cate_id/status before a
// migration or visibility assertion.
func (f *fixture) seedLive(id, cateID uint32, status visibility.Status, snap hits.Snapshot) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lives[id] = &liveRow{cateID: cateID, status: status, snapshot: snap}
}

// liveCateID returns the cate_id of a live channel row, for assertions.
func (f *fixture) liveCateID(id uint32) (uint32, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	l, ok := f.lives[id]
	if !ok {
		return 0, false
	}
	return l.cateID, true
}

// --- category.Store ---------------------------------------------------------

func (f *fixture) Find(_ context.Context, id uint32) (*category.Category, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.categories[id]
	if !ok {
		return nil, nil
	}
	cp := *c
	return &cp, nil
}

func (f *fixture) Create(_ context.Context, c *category.Category) (*category.Category, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := *c
	cp.ID = f.nextCatID
	f.nextCatID++
	f.categories[cp.ID] = &cp
	return &cp, nil
}

func (f *fixture) Update(_ context.Context, c *category.Category) (*category.Category, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.categories[c.ID]; !ok {
		return nil, nil
	}
	cp := *c
	f.categories[c.ID] = &cp
	return &cp, nil
}

// DeleteMigratesChannels mirrors v11 LiveCategoryService::delete atomically:
// move every live channel with cate_id == id to 0, then delete the category,
// returning the moved count. found=false means the category did not exist.
func (f *fixture) DeleteMigratesChannels(_ context.Context, id uint32) (int, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.categories[id]; !ok {
		return 0, false, nil
	}
	moved := 0
	for _, l := range f.lives {
		if l.cateID == id {
			l.cateID = 0
			moved++
		}
	}
	delete(f.categories, id)
	return moved, true, nil
}

// List returns the page of categories ordered by sort ASC, id ASC (v11
// order('sort','asc')->order('id','asc')).
func (f *fixture) List(_ context.Context, page, perPage int) ([]category.Category, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	all := make([]*category.Category, 0, len(f.categories))
	for _, c := range f.categories {
		all = append(all, c)
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Sort != all[j].Sort {
			return all[i].Sort < all[j].Sort
		}
		return all[i].ID < all[j].ID
	})
	total := len(all)
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		return nil, total, nil
	}
	start := (page - 1) * perPage
	if start >= total {
		return []category.Category{}, total, nil
	}
	end := start + perPage
	if end > total {
		end = total
	}
	items := make([]category.Category, 0, end-start)
	for _, c := range all[start:end] {
		items = append(items, *c)
	}
	return items, total, nil
}

// --- visibility.Store -------------------------------------------------------

func (f *fixture) FindStatus(_ context.Context, id uint32) (visibility.Status, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	l, ok := f.lives[id]
	if !ok {
		return 0, false, nil
	}
	return l.status, true, nil
}

// --- hits.Store -------------------------------------------------------------

func (f *fixture) FindSnapshot(_ context.Context, id uint32) (hits.Snapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	l, ok := f.lives[id]
	if !ok {
		return hits.Snapshot{}, nil
	}
	return l.snapshot, nil
}

// --- tests ------------------------------------------------------------------

// TestDeleteMigrationMovesChannelsThenVisibilityAndHitsSurvive drives the
// cross-module delete rule: deleting a category moves its channels to cate_id=0
// (无分类) and returns the moved count, and — because visibility is the single
// condition live.status=1 — a migrated (cate_id=0) enabled channel is still
// visible (issue #1388), a disabled channel stays invisible, and the hit
// snapshot (keyed by channel only) survives unchanged.
func TestDeleteMigrationMovesChannelsThenVisibilityAndHitsSurvive(t *testing.T) {
	f := newFixture(
		[]category.Category{
			{ID: 5, Name: "央视", En: "cctv", Sort: 10, Status: 1},
			{ID: 6, Name: "卫视", En: "weishi", Sort: 20, Status: 1},
		},
		map[uint32]liveSeed{
			1: {cateID: 5, status: visibility.StatusEnabled, snap: hits.Snapshot{Hits: 10, HitsDay: 3, HitsWeek: 4, HitsMonth: 5, HitsAt: 100}},
			2: {cateID: 5, status: visibility.StatusDisabled, snap: hits.Snapshot{}},
			3: {cateID: 6, status: visibility.StatusEnabled, snap: hits.Snapshot{Hits: 7}},
		},
	)
	ctx := context.Background()
	catSvc := category.New(f, syntheticSlug)
	visSvc := visibility.New(f)
	hitSvc := hits.New(f)

	moved, err := catSvc.Delete(ctx, 5)
	if err != nil {
		t.Fatalf("Delete(5) = %v, want nil", err)
	}
	if moved != 2 {
		t.Fatalf("moved = %d, want 2", moved)
	}

	// Both of category 5's channels now carry cate_id=0.
	for _, id := range []uint32{1, 2} {
		c, ok := f.liveCateID(id)
		if !ok || c != 0 {
			t.Fatalf("channel %d cate_id = %v (ok=%v), want 0", id, c, ok)
		}
	}
	// The unrelated channel keeps its category.
	if c, ok := f.liveCateID(3); !ok || c != 6 {
		t.Fatalf("channel 3 cate_id = %v (ok=%v), want 6", c, ok)
	}

	// issue #1388: cate_id=0 is still visible when status=1.
	if got, err := visSvc.Visible(ctx, 1); err != nil || !got {
		t.Fatalf("channel 1 Visible = %v, %v; want true (cate_id=0 still visible)", got, err)
	}
	// A disabled channel stays invisible regardless of migration.
	if got, _ := visSvc.Visible(ctx, 2); got {
		t.Fatalf("channel 2 Visible = true, want false (status=0)")
	}
	// Resolve folds off-shelf into ErrNotFound, but the migrated enabled row resolves.
	st, err := visSvc.Resolve(ctx, 1)
	if err != nil || st != visibility.StatusEnabled {
		t.Fatalf("Resolve(1) = (%v, %v), want enabled, nil", st, err)
	}

	// The hit snapshot is keyed by channel, so it survives the cate_id migration.
	snap, err := hitSvc.Snapshot(ctx, 1)
	if err != nil || snap.Hits != 10 || snap.HitsDay != 3 || snap.HitsWeek != 4 || snap.HitsMonth != 5 {
		t.Fatalf("Snapshot(1) = %+v, %v; want hits=10 day=3 week=4 month=5", snap, err)
	}
}

// TestCategoryStatusDoesNotGateChannelVisibility pins the other half of the
// visibility contract: v11 前台可见性只看 live.status=1，与分类停用、有无分类
// 无关. A disabled category (status=0) does not hide its enabled channels, and
// an enabled category does not reveal its disabled channels.
func TestCategoryStatusDoesNotGateChannelVisibility(t *testing.T) {
	f := newFixture(
		[]category.Category{{ID: 9, Name: "停用分类", En: "off", Status: 0}},
		map[uint32]liveSeed{
			1: {cateID: 9, status: visibility.StatusEnabled},
			2: {cateID: 9, status: visibility.StatusDisabled},
		},
	)
	ctx := context.Background()
	catSvc := category.New(f, syntheticSlug)
	visSvc := visibility.New(f)

	c, err := catSvc.Detail(ctx, 9)
	if err != nil {
		t.Fatalf("Detail(9) = %v, want nil", err)
	}
	if c.Status != 0 {
		t.Fatalf("category 9 status = %d, want 0 (disabled)", c.Status)
	}

	// Enabled channel under a disabled category is still visible.
	if got, err := visSvc.Visible(ctx, 1); err != nil || !got {
		t.Fatalf("channel 1 Visible = %v, %v; want true (category status not gating)", got, err)
	}
	// Disabled channel is invisible regardless of its (disabled) category.
	if got, _ := visSvc.Visible(ctx, 2); got {
		t.Fatalf("channel 2 Visible = true, want false (status=0)")
	}
}

// TestCategoryLifecycleThenMigrationAcrossSharedModel drives the real write
// path (Decode → Service.Create) and the delete migration through the SAME
// shared model the visibility slice reads, proving there is no divergent copy:
// the channel seeded under a category created through the real service is
// migrated to cate_id=0 on delete, stays visible, and the category row is gone
// from the shared model afterwards.
func TestCategoryLifecycleThenMigrationAcrossSharedModel(t *testing.T) {
	f := newFixture(nil, nil)
	ctx := context.Background()
	catSvc := category.New(f, syntheticSlug)
	visSvc := visibility.New(f)

	p, err := category.Decode(json.RawMessage(`{"name":"CCTV News","sort":10,"status":1}`))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	created, err := catSvc.Create(ctx, p)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if created.ID != 1 || created.En != "cctv-news" {
		t.Fatalf("created = %+v, want id=1 en=cctv-news", created)
	}

	p2, err := category.Decode(json.RawMessage(`{"name":"卫视","status":1}`))
	if err != nil {
		t.Fatalf("Decode(2): %v", err)
	}
	other, err := catSvc.Create(ctx, p2)
	if err != nil {
		t.Fatalf("Create(2): %v", err)
	}

	// Two channels: one under the category to delete, one under the survivor.
	f.seedLive(1, created.ID, visibility.StatusEnabled, hits.Snapshot{Hits: 5})
	f.seedLive(2, other.ID, visibility.StatusEnabled, hits.Snapshot{})

	moved, err := catSvc.Delete(ctx, created.ID)
	if err != nil {
		t.Fatalf("Delete(%d) = %v, want nil", created.ID, err)
	}
	if moved != 1 {
		t.Fatalf("moved = %d, want 1", moved)
	}

	if c, ok := f.liveCateID(1); !ok || c != 0 {
		t.Fatalf("channel 1 cate_id = %v (ok=%v), want 0", c, ok)
	}
	if got, err := visSvc.Visible(ctx, 1); err != nil || !got {
		t.Fatalf("channel 1 Visible = %v, %v; want true", got, err)
	}
	if c, ok := f.liveCateID(2); !ok || c != other.ID {
		t.Fatalf("channel 2 cate_id = %v (ok=%v), want %d", c, ok, other.ID)
	}

	// The deleted category is gone from the shared model.
	if _, err := catSvc.Detail(ctx, created.ID); !errors.Is(err, category.ErrNotFound) {
		t.Fatalf("Detail(%d) = %v, want ErrNotFound", created.ID, err)
	}
}

// TestSharedValidationVocabularyAcrossD13Slices pins the cross-slice error
// vocabulary: the category pic guard and the channel url guard both delegate to
// the shared service/vod/sources scheme guard, so an evasive javascript:
// payload is rejected with the SAME machine code (validation_failed) in both
// slices. A single HTTP adapter can therefore map both to 422 uniformly.
func TestSharedValidationVocabularyAcrossD13Slices(t *testing.T) {
	_, cerr := category.Decode(json.RawMessage(`{"pic":"javascript:alert(1)"}`))
	if got := category.ValidationCode(cerr); got != category.CodeValidationFailed {
		t.Fatalf("category pic javascript: code = %q, want %q", got, category.CodeValidationFailed)
	}

	_, uerr := channels.NormalizeURLs(json.RawMessage(`[{"quality":"hd","protocol":"hls","url":"javascript:alert(1)"}]`))
	if got := channels.ValidationCode(uerr); got != channels.CodeValidationFailed {
		t.Fatalf("channels url javascript: code = %q, want %q", got, channels.CodeValidationFailed)
	}

	if category.CodeValidationFailed != channels.CodeValidationFailed {
		t.Fatalf("category code %q != channels code %q", category.CodeValidationFailed, channels.CodeValidationFailed)
	}
}
