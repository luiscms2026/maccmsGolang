package ingest

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/chapters"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/dedupe"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/images"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/updates"
)

// --- synthetic dedupe repository double ---

type memRepo struct {
	rows map[dedupe.Mid][]dedupe.Row
}

func newMemRepo() *memRepo {
	return &memRepo{rows: map[dedupe.Mid][]dedupe.Row{}}
}

func (r *memRepo) add(mid dedupe.Mid, row dedupe.Row) {
	r.rows[mid] = append(r.rows[mid], row)
}

func (r *memRepo) Candidates(_ context.Context, mid dedupe.Mid) ([]dedupe.Row, error) {
	out := make([]dedupe.Row, len(r.rows[mid]))
	copy(out, r.rows[mid])
	return out, nil
}

// --- synthetic vod store double ---

type vodStore struct {
	mu        sync.Mutex
	rows      map[int64]updates.Detail
	locked    map[int64]bool
	nextID    int64
	created   []VodCreate
	updated   []updates.Plan
	createErr error
	updateErr error
	failName  string // Create fails for a payload with this name (per-item failure)
}

func newVodStore() *vodStore {
	return &vodStore{
		rows:   map[int64]updates.Detail{},
		locked: map[int64]bool{},
		nextID: 1,
	}
}

func (v *vodStore) seed(id int64, d updates.Detail) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.rows[id] = d
	if id >= v.nextID {
		v.nextID = id + 1
	}
}

func (v *vodStore) seedLocked(id int64, locked bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.locked[id] = locked
}

func (v *vodStore) Create(_ context.Context, p VodCreate) (int64, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.createErr != nil {
		return 0, v.createErr
	}
	if v.failName != "" && p.Name == v.failName {
		return 0, fmt.Errorf("create failed for %s", p.Name)
	}
	id := v.nextID
	v.nextID++
	v.rows[id] = detailFromCreate(p)
	v.created = append(v.created, p)
	return id, nil
}

func (v *vodStore) Detail(_ context.Context, id int64) (updates.Detail, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	d, ok := v.rows[id]
	if !ok {
		return updates.Detail{}, fmt.Errorf("vod %d not found", id)
	}
	return d, nil
}

func (v *vodStore) IsLocked(_ context.Context, id int64) (bool, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.locked[id], nil
}

func (v *vodStore) Update(_ context.Context, id int64, p updates.Plan) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.updateErr != nil {
		return v.updateErr
	}
	d, ok := v.rows[id]
	if !ok {
		return fmt.Errorf("vod %d not found", id)
	}
	v.rows[id] = applyVodPlan(d, p)
	v.updated = append(v.updated, p)
	return nil
}

func detailFromCreate(p VodCreate) updates.Detail {
	return updates.Detail{
		Serial:      p.Serial,
		Remarks:     p.Remarks,
		Year:        p.Year,
		Area:        p.Area,
		Lang:        p.Lang,
		Pic:         p.Pic,
		Content:     p.Content,
		Sub:         p.Sub,
		Version:     p.Version,
		State:       p.State,
		Blurb:       p.Blurb,
		TV:          p.TV,
		Weekday:     p.Weekday,
		Total:       p.Total,
		IsEnd:       p.IsEnd,
		PlaySources: p.PlaySources,
		DownSources: p.DownSources,
		Persons:     p.Persons,
		Plots:       p.Plots,
		Tags:        p.Tags,
		Classes:     p.Classes,
	}
}

func applyVodPlan(d updates.Detail, p updates.Plan) updates.Detail {
	if p.Serial != nil {
		d.Serial = *p.Serial
	}
	if p.Remarks != nil {
		d.Remarks = *p.Remarks
	}
	if p.Year != nil {
		d.Year = *p.Year
	}
	if p.Area != nil {
		d.Area = *p.Area
	}
	if p.Lang != nil {
		d.Lang = *p.Lang
	}
	if p.Pic != nil {
		d.Pic = *p.Pic
	}
	if p.Content != nil {
		d.Content = *p.Content
	}
	if p.Sub != nil {
		d.Sub = *p.Sub
	}
	if p.Version != nil {
		d.Version = *p.Version
	}
	if p.State != nil {
		d.State = *p.State
	}
	if p.Blurb != nil {
		d.Blurb = *p.Blurb
	}
	if p.TV != nil {
		d.TV = *p.TV
	}
	if p.Weekday != nil {
		d.Weekday = *p.Weekday
	}
	if p.Total != nil {
		d.Total = *p.Total
	}
	if p.IsEnd != nil {
		d.IsEnd = *p.IsEnd
	}
	d.PlaySources = p.PlaySources
	d.DownSources = p.DownSources
	d.Persons = p.Persons
	d.Plots = p.Plots
	d.Tags = p.Tags
	d.Classes = p.Classes
	return d
}

// --- synthetic config / registry / processor / tagger ---

type testConfig struct {
	words  map[int][]string
	status map[int]int
}

func (c *testConfig) FilterWords(mid int) []string { return c.words[mid] }
func (c *testConfig) DefaultStatus(mid int) int    { return c.status[mid] }

type testRegistry map[string][]string

func (r testRegistry) Codes(kind string) []string { return r[kind] }

type recordingProcessor struct {
	called int
	fn     func(mid int, item Item) Item
}

func (p *recordingProcessor) Process(mid int, item Item) Item {
	p.called++
	if p.fn != nil {
		return p.fn(mid, item)
	}
	return item
}

// recordingQueue records every collect.image enqueue.
type recordingQueue struct {
	pushes []images.ImageJobData
}

func (q *recordingQueue) PushImage(d images.ImageJobData) { q.pushes = append(q.pushes, d) }

// --- fixtures ---

func vodCollect() Collect {
	return Collect{
		Mid:     int(dedupe.MidVod),
		Binding: map[string]int64{"1": 7},
		InRule:  []string{"a"},
		UpRule:  []string{"g"},
	}
}

func vodItem() Item {
	return Item{"name": "片名X", "year": "2024", "remote_type_id": "1"}
}

func sampleVodDetail() updates.Detail {
	return updates.Detail{
		Serial:      "12",
		Remarks:     "备注A",
		Year:        2024,
		Area:        "大陆",
		Lang:        "国语",
		Pic:         "http://cdn.example/old.jpg",
		Content:     "<p>旧简介</p>",
		Sub:         "副标题",
		Version:     "HD",
		State:       "0",
		Blurb:       "旧摘要",
		TV:          "优酷",
		Weekday:     "周一",
		Total:       30,
		IsEnd:       1,
		PlaySources: []updates.Source{{Flag: "youku", URLs: []updates.SourceURL{{Name: "第1集", URL: "http://a.example/1.mp4"}}}},
		DownSources: []updates.Source{{Flag: "xz", URLs: []updates.SourceURL{{Name: "第1集", URL: "http://d.example/1.mp4"}}}},
		Persons:     updates.Persons{Actor: []string{"张三", "李四"}, Director: []string{"王五"}, Writer: []string{"赵六"}, Behind: []string{"幕后"}},
		Plots:       []updates.Plot{{Name: "第1集", Detail: "剧情1"}},
		Tags:        []string{"动作", "喜剧"},
		Classes:     []string{"电影", "院线"},
	}
}

func newService(d Deps) *Service { return New(d) }

// --- TestD10 domain entry ---

func TestD10(t *testing.T) {
	t.Run("G03", func(t *testing.T) {
		t.Run("first_ingest_inserted", testG03FirstInserted)
		t.Run("year_change_updates_only_year", testG03YearUpdateOnlyYear)
		t.Run("opt1_matched_skips_not_check_update", testG03Opt1Skips)
		t.Run("opt2_unmatched_skips_not_check_add", testG03Opt2Skips)
		t.Run("single_failure_does_not_abort_page", testG03SingleFailureDoesNotAbortPage)
	})
	t.Run("skip_reasons", func(t *testing.T) {
		t.Run("name_err", testSkipNameErr)
		t.Run("type_err", testSkipTypeErr)
		t.Run("name_in_filter_err", testSkipNameFilterErr)
		t.Run("filter_year", testSkipFilterYear)
		t.Run("uprule_empty", testSkipUpruleEmpty)
		t.Run("data_lock", testSkipDataLock)
		t.Run("not_need_update", testSkipNotNeedUpdate)
	})
	t.Run("reuse_slices", func(t *testing.T) {
		t.Run("art_pages_merge_via_chapters", testReuseArtChapters)
		t.Run("manga_append_via_chapters", testReuseMangaChapters)
		t.Run("image_dispatch_on_insert", testReuseImageDispatch)
	})
	t.Run("processor_panic_recovered_as_failed", testProcessorPanicRecovered)
	t.Run("outcome_constants_agree_with_images", testOutcomeConstantsAgree)
}

func testG03FirstInserted(t *testing.T) {
	repo := newMemRepo()
	vod := newVodStore()
	svc := newService(Deps{
		Repo: repo,
		Vod:  vod,
		Config: &testConfig{
			words:  map[int][]string{},
			status: map[int]int{},
		},
	})

	res := svc.IngestItem(context.Background(), vodCollect(), vodItem())

	if res.Outcome != OutcomeInserted {
		t.Fatalf("Outcome = %q, want %q (result=%+v)", res.Outcome, OutcomeInserted, res)
	}
	if res.ID == nil || *res.ID != 1 {
		t.Fatalf("ID = %v, want 1", res.ID)
	}
	if res.Mid == nil || *res.Mid != int(dedupe.MidVod) {
		t.Fatalf("Mid = %v, want %d", res.Mid, dedupe.MidVod)
	}
	if len(vod.created) != 1 {
		t.Fatalf("created = %d rows, want 1", len(vod.created))
	}
	c := vod.created[0]
	if c.TypeID != 7 || c.Name != "片名X" || c.Year != 2024 {
		t.Fatalf("created payload = %+v, want type_id=7 name=片名X year=2024", c)
	}
}

func testG03YearUpdateOnlyYear(t *testing.T) {
	repo := newMemRepo()
	repo.add(dedupe.MidVod, dedupe.Row{ID: 1, Name: "片名X", Year: 2024, Area: "大陆", Lang: "国语"})
	vod := newVodStore()
	vod.seed(1, sampleVodDetail())
	svc := newService(Deps{Repo: repo, Vod: vod, Config: &testConfig{}})

	item := vodItem()
	item["year"] = "2025" // 年份改 2025 再入库
	res := svc.IngestItem(context.Background(), vodCollect(), item)

	if res.Outcome != OutcomeUpdated {
		t.Fatalf("Outcome = %q, want %q (reason=%q)", res.Outcome, OutcomeUpdated, res.Reason)
	}
	if len(vod.updated) != 1 {
		t.Fatalf("updated = %d plans, want 1", len(vod.updated))
	}
	plan := vod.updated[0]
	if plan.Year == nil || *plan.Year != 2025 {
		t.Fatalf("Year = %v, want 2025", plan.Year)
	}
	// 白名单 uprule=["g"]：仅 year 变更，其余标量字段不得提交。
	if plan.Serial != nil || plan.Remarks != nil || plan.Area != nil ||
		plan.Lang != nil || plan.Pic != nil || plan.Content != nil ||
		plan.Sub != nil || plan.Version != nil || plan.State != nil ||
		plan.Blurb != nil || plan.TV != nil || plan.Weekday != nil ||
		plan.Total != nil || plan.IsEnd != nil {
		t.Fatalf("unexpected scalar change in plan: %+v", plan)
	}
	// 数组字段原样带回，绝不清空。
	detail := sampleVodDetail()
	if !reflect.DeepEqual(plan.PlaySources, detail.PlaySources) ||
		!reflect.DeepEqual(plan.DownSources, detail.DownSources) ||
		!reflect.DeepEqual(plan.Persons, detail.Persons) ||
		!reflect.DeepEqual(plan.Plots, detail.Plots) ||
		!reflect.DeepEqual(plan.Tags, detail.Tags) ||
		!reflect.DeepEqual(plan.Classes, detail.Classes) {
		t.Fatalf("array fields not retained: %+v", plan)
	}
}

func testG03Opt1Skips(t *testing.T) {
	repo := newMemRepo()
	repo.add(dedupe.MidVod, dedupe.Row{ID: 1, Name: "片名X", Year: 2024})
	vod := newVodStore()
	vod.seed(1, sampleVodDetail())
	svc := newService(Deps{Repo: repo, Vod: vod, Config: &testConfig{}})

	c := vodCollect()
	c.Opt = 1 // 只新增：命中不更新
	res := svc.IngestItem(context.Background(), c, vodItem())

	if res.Outcome != OutcomeSkipped {
		t.Fatalf("Outcome = %q, want %q", res.Outcome, OutcomeSkipped)
	}
	if res.Reason != ReasonNoUpdate {
		t.Fatalf("Reason = %q, want %q", res.Reason, ReasonNoUpdate)
	}
	if len(vod.updated) != 0 {
		t.Fatalf("updated = %d, want 0 (opt=1 must not update)", len(vod.updated))
	}
}

func testG03Opt2Skips(t *testing.T) {
	repo := newMemRepo() // empty: no match
	vod := newVodStore()
	svc := newService(Deps{Repo: repo, Vod: vod, Config: &testConfig{}})

	c := vodCollect()
	c.Opt = 2 // 只更新：未命中不新增
	res := svc.IngestItem(context.Background(), c, vodItem())

	if res.Outcome != OutcomeSkipped || res.Reason != ReasonNoAdd {
		t.Fatalf("res = %+v, want skipped/%s", res, ReasonNoAdd)
	}
	if len(vod.created) != 0 {
		t.Fatalf("created = %d, want 0 (opt=2 must not insert)", len(vod.created))
	}
}

func testG03SingleFailureDoesNotAbortPage(t *testing.T) {
	repo := newMemRepo()
	vod := newVodStore()
	vod.createErr = errors.New("boom") // 所有新增都会失败
	svc := newService(Deps{Repo: repo, Vod: vod, Config: &testConfig{}})

	c := vodCollect()
	results := svc.IngestPage(context.Background(), c, []Item{
		{"name": "条目1", "year": "2024", "remote_type_id": "1"},
		{"name": "条目2", "year": "2024", "remote_type_id": "1"},
	})

	if len(results) != 2 {
		t.Fatalf("results = %d, want 2", len(results))
	}
	if results[0].Outcome != OutcomeFailed {
		t.Fatalf("results[0].Outcome = %q, want %q", results[0].Outcome, OutcomeFailed)
	}
	// 第二条仍被独立处理（同样失败，但说明循环没有中断）。
	if results[1].Outcome != OutcomeFailed {
		t.Fatalf("results[1].Outcome = %q, want %q", results[1].Outcome, OutcomeFailed)
	}

	// 正例：第一条失败、第二条成功，证明单条失败不中断同页其余条目。
	repo2 := newMemRepo()
	vod2 := newVodStore()
	vod2.failName = "坏条目"
	svc2 := newService(Deps{Repo: repo2, Vod: vod2, Config: &testConfig{}})
	results2 := svc2.IngestPage(context.Background(), c, []Item{
		{"name": "坏条目", "year": "2024", "remote_type_id": "1"},
		{"name": "好条目", "year": "2024", "remote_type_id": "1"},
	})
	if results2[0].Outcome != OutcomeFailed {
		t.Fatalf("results2[0] = %+v, want failed", results2[0])
	}
	if results2[1].Outcome != OutcomeInserted {
		t.Fatalf("results2[1] = %+v, want inserted", results2[1])
	}
	if len(vod2.created) != 1 {
		t.Fatalf("created = %d, want 1 (only the good item)", len(vod2.created))
	}
}

// --- skip reason tests ---

func testSkipNameErr(t *testing.T) {
	svc := newService(Deps{Repo: newMemRepo(), Vod: newVodStore(), Config: &testConfig{}})
	item := vodItem()
	item["name"] = "   "
	res := svc.IngestItem(context.Background(), vodCollect(), item)
	assertSkipped(t, res, ReasonName)
}

func testSkipTypeErr(t *testing.T) {
	svc := newService(Deps{Repo: newMemRepo(), Vod: newVodStore(), Config: &testConfig{}})
	item := vodItem()
	item["remote_type_id"] = "999" // 未绑定
	res := svc.IngestItem(context.Background(), vodCollect(), item)
	assertSkipped(t, res, ReasonType)
}

func testSkipNameFilterErr(t *testing.T) {
	svc := newService(Deps{
		Repo: newMemRepo(),
		Vod:  newVodStore(),
		Config: &testConfig{words: map[int][]string{
			int(dedupe.MidVod): {"屏蔽"},
		}},
	})
	item := vodItem()
	item["name"] = "屏蔽词影片"
	res := svc.IngestItem(context.Background(), vodCollect(), item)
	assertSkipped(t, res, ReasonNameFilter)
}

func testSkipFilterYear(t *testing.T) {
	svc := newService(Deps{Repo: newMemRepo(), Vod: newVodStore(), Config: &testConfig{}})
	c := vodCollect()
	c.FilterYear = []int{2020, 2021}
	res := svc.IngestItem(context.Background(), c, vodItem()) // year=2024 不在白名单
	assertSkipped(t, res, ReasonFilterYear)
}

func testSkipUpruleEmpty(t *testing.T) {
	repo := newMemRepo()
	repo.add(dedupe.MidVod, dedupe.Row{ID: 1, Name: "片名X", Year: 2024})
	svc := newService(Deps{Repo: repo, Vod: newVodStore(), Config: &testConfig{}})
	c := vodCollect()
	c.UpRule = []string{}
	res := svc.IngestItem(context.Background(), c, vodItem())
	assertSkipped(t, res, ReasonUpruleEmpty)
}

func testSkipDataLock(t *testing.T) {
	repo := newMemRepo()
	repo.add(dedupe.MidVod, dedupe.Row{ID: 1, Name: "片名X", Year: 2024})
	vod := newVodStore()
	vod.seed(1, sampleVodDetail())
	vod.seedLocked(1, true)
	svc := newService(Deps{Repo: repo, Vod: vod, Config: &testConfig{}})
	res := svc.IngestItem(context.Background(), vodCollect(), vodItem())
	assertSkipped(t, res, ReasonLocked)
}

func testSkipNotNeedUpdate(t *testing.T) {
	repo := newMemRepo()
	repo.add(dedupe.MidVod, dedupe.Row{ID: 1, Name: "片名X", Year: 2024})
	vod := newVodStore()
	vod.seed(1, sampleVodDetail()) // Year 2024 == item year 2024, uprule=["g"]
	svc := newService(Deps{Repo: repo, Vod: vod, Config: &testConfig{}})
	res := svc.IngestItem(context.Background(), vodCollect(), vodItem())
	assertSkipped(t, res, ReasonNotNeeded)
	if len(vod.updated) != 0 {
		t.Fatalf("updated = %d, want 0 (not_need_update must not call update)", len(vod.updated))
	}
}

func assertSkipped(t *testing.T, res Result, reason string) {
	t.Helper()
	if res.Outcome != OutcomeSkipped {
		t.Fatalf("Outcome = %q, want %q (result=%+v)", res.Outcome, OutcomeSkipped, res)
	}
	if res.Reason != reason {
		t.Fatalf("Reason = %q, want %q", res.Reason, reason)
	}
}

// --- reuse-slice tests ---

// artStore is a minimal ArtStore double recording the update plan.
type artStore struct {
	created []ArtCreate
	updated []ArtUpdate
}

func (a *artStore) Create(_ context.Context, p ArtCreate) (int64, error) {
	a.created = append(a.created, p)
	return int64(len(a.created)), nil
}
func (a *artStore) Detail(_ context.Context, id int64) (ArtDetail, error) {
	return ArtDetail{}, nil
}
func (a *artStore) IsLocked(_ context.Context, id int64) (bool, error) { return false, nil }
func (a *artStore) Update(_ context.Context, id int64, p ArtUpdate) error {
	a.updated = append(a.updated, p)
	return nil
}

// mangaStore is a minimal MangaStore double recording the update plan.
type mangaStore struct {
	created []MangaCreate
	updated []MangaUpdate
}

func (m *mangaStore) Create(_ context.Context, p MangaCreate) (int64, error) {
	m.created = append(m.created, p)
	return int64(len(m.created)), nil
}
func (m *mangaStore) Detail(_ context.Context, id int64) (MangaDetail, error) {
	return MangaDetail{}, nil
}
func (m *mangaStore) IsLocked(_ context.Context, id int64) (bool, error) { return false, nil }
func (m *mangaStore) Update(_ context.Context, id int64, p MangaUpdate) error {
	m.updated = append(m.updated, p)
	return nil
}

func testReuseArtChapters(t *testing.T) {
	repo := newMemRepo()
	repo.add(dedupe.MidArt, dedupe.Row{ID: 1, Name: "文章A"})
	art := &artStore{}
	// Seed detail via a direct field so the store's Detail path is exercised.
	svc := newService(Deps{Repo: repo, Art: art, Config: &testConfig{}})

	// 预先给 artStore 一个可返回详情的能力：这里用自定义 store 覆盖 Detail。
	detailStore := &artStoreWithDetail{
		artStore: *art,
		detail: ArtDetail{
			Pages: []chapters.Page{
				{Title: "第1章", Content: "<p>正文1</p>"},
				{Title: "第2章", Content: "<p>正文2</p>"},
			},
		},
	}
	svc = newService(Deps{Repo: repo, Art: detailStore, Config: &testConfig{}})

	c := Collect{
		Mid:     int(dedupe.MidArt),
		Binding: map[string]int64{"1": 3},
		InRule:  []string{"a"},
		UpRule:  []string{"a"},
	}
	item := Item{
		"name":           "文章A",
		"remote_type_id": "1",
		"title":          "第1章$$$第2章$$$第3章",
		"content":        "<p>正文1</p>$$$<p>正文2</p>$$$<p>正文3</p>",
	}
	res := svc.IngestItem(context.Background(), c, item)
	if res.Outcome != OutcomeUpdated {
		t.Fatalf("Outcome = %q, want %q (reason=%q)", res.Outcome, OutcomeUpdated, res.Reason)
	}
	if len(detailStore.updated) != 1 {
		t.Fatalf("updated = %d, want 1", len(detailStore.updated))
	}
	p := detailStore.updated[0]
	if len(p.Pages) != 3 {
		t.Fatalf("merged pages = %d, want 3 (第3章 appended via chapters.MergeArtPages)", len(p.Pages))
	}
	if p.Pages[2].Title != "第3章" || p.Pages[2].Content != "<p>正文3</p>" {
		t.Fatalf("page[2] = %+v, want appended 第3章", p.Pages[2])
	}
}

type artStoreWithDetail struct {
	artStore
	detail  ArtDetail
	updated []ArtUpdate
}

func (a *artStoreWithDetail) Detail(_ context.Context, id int64) (ArtDetail, error) {
	return a.detail, nil
}

func (a *artStoreWithDetail) Update(_ context.Context, id int64, p ArtUpdate) error {
	a.updated = append(a.updated, p)
	return nil
}

func testReuseMangaChapters(t *testing.T) {
	repo := newMemRepo()
	repo.add(dedupe.MidManga, dedupe.Row{ID: 1, Name: "漫画M"})
	m := &mangaStoreWithDetail{
		detail: MangaDetail{
			ChapterSources: []chapters.MangaSource{
				{SID: 3, Name: "原来源", Chapters: []chapters.MangaChapter{
					{NID: 1, Name: "一", URL: "https://img.test/1", Pages: []string{}},
				}},
			},
		},
	}
	svc := newService(Deps{Repo: repo, Manga: m, Config: &testConfig{}})

	c := Collect{
		Mid:     int(dedupe.MidManga),
		Binding: map[string]int64{"1": 3},
		InRule:  []string{"a"},
		UpRule:  []string{"a"},
	}
	item := Item{
		"name":           "漫画M",
		"remote_type_id": "1",
		"play_from":      "原来源$$$新来源",
		"play_url":       "恶意替换$https://img.test/bad$$$新章$https://img.test/new",
	}
	res := svc.IngestItem(context.Background(), c, item)
	if res.Outcome != OutcomeUpdated {
		t.Fatalf("Outcome = %q, want %q (reason=%q)", res.Outcome, OutcomeUpdated, res.Reason)
	}
	if len(m.updated) != 1 {
		t.Fatalf("updated = %d, want 1", len(m.updated))
	}
	p := m.updated[0]
	if len(p.ChapterSources) != 2 {
		t.Fatalf("merged sources = %d, want 2 (new source appended, existing kept)", len(p.ChapterSources))
	}
	// 已有来源原样保留，新来源追加且 sid 递增。
	if p.ChapterSources[0].Name != "原来源" || p.ChapterSources[0].Chapters[0].URL != "https://img.test/1" {
		t.Fatalf("existing source not kept verbatim: %+v", p.ChapterSources[0])
	}
	if p.ChapterSources[1].Name != "新来源" || p.ChapterSources[1].SID != 4 {
		t.Fatalf("new source = %+v, want 新来源 sid=4", p.ChapterSources[1])
	}
}

type mangaStoreWithDetail struct {
	detail  MangaDetail
	updated []MangaUpdate
}

func (m *mangaStoreWithDetail) Create(_ context.Context, p MangaCreate) (int64, error) {
	return 0, nil
}
func (m *mangaStoreWithDetail) Detail(_ context.Context, id int64) (MangaDetail, error) {
	return m.detail, nil
}
func (m *mangaStoreWithDetail) IsLocked(_ context.Context, id int64) (bool, error) {
	return false, nil
}
func (m *mangaStoreWithDetail) Update(_ context.Context, id int64, p MangaUpdate) error {
	m.updated = append(m.updated, p)
	return nil
}

func testReuseImageDispatch(t *testing.T) {
	repo := newMemRepo()
	vod := newVodStore()
	policy := images.NewSyncPolicy(testImageConfig{"sync_pic_vod": true})
	q := &recordingQueue{}
	disp := images.NewDispatcher(policy, q)
	svc := newService(Deps{
		Repo:     repo,
		Vod:      vod,
		Config:   &testConfig{},
		Dispatch: disp,
	})

	c := vodCollect()
	c.SyncPicOpt = 1
	item := vodItem()
	item["pic"] = "http://cdn.example/a.jpg"

	results := svc.IngestPage(context.Background(), c, []Item{item})
	if results[0].Outcome != OutcomeInserted {
		t.Fatalf("Outcome = %q, want inserted", results[0].Outcome)
	}
	if len(q.pushes) != 1 {
		t.Fatalf("enqueued %d image jobs, want 1", len(q.pushes))
	}
	want := images.ImageJobData{Mid: int(dedupe.MidVod), ID: 1, Field: "pic", URL: "http://cdn.example/a.jpg"}
	if q.pushes[0] != want {
		t.Fatalf("enqueue = %+v, want %+v", q.pushes[0], want)
	}
}

type testImageConfig map[string]bool

func (m testImageConfig) Bool(key string) bool { return m[key] }

// testProcessorPanicRecovered proves a panicking processor is captured as
// OutcomeFailed (v11 catch Throwable), never propagated.
func testProcessorPanicRecovered(t *testing.T) {
	svc := newService(Deps{
		Repo:   newMemRepo(),
		Vod:    newVodStore(),
		Config: &testConfig{},
		Processor: &recordingProcessor{fn: func(mid int, item Item) Item {
			if item["name"] == "会崩溃" {
				panic("parse failure")
			}
			return item
		}},
	})
	item := vodItem()
	item["name"] = "会崩溃"
	res := svc.IngestItem(context.Background(), vodCollect(), item)
	if res.Outcome != OutcomeFailed {
		t.Fatalf("Outcome = %q, want %q", res.Outcome, OutcomeFailed)
	}
	if res.Message == nil || *res.Message == "" {
		t.Fatalf("Message = %v, want non-empty", res.Message)
	}
}

// testOutcomeConstantsAgree guards against drift between this package's outcome
// strings and the images slice's (they must stay byte-identical).
func testOutcomeConstantsAgree(t *testing.T) {
	if OutcomeInserted != images.OutcomeInserted || OutcomeUpdated != images.OutcomeUpdated {
		t.Fatalf("outcome constants diverged: ingest=(%q,%q) images=(%q,%q)",
			OutcomeInserted, OutcomeUpdated, images.OutcomeInserted, images.OutcomeUpdated)
	}
}
