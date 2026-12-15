// Package t51 holds the D10 integration slice for the collect ingest update
// path（增量采集字段更新白名单与缺失字段保留）. It composes the real,
// already-implemented service slices into the single flow v11
// CollectIngestService::ingestItem performs for a matched vod
// (app/common/service/collect/CollectIngestService.php:140,527):
//
//   - server/service/collect/dedupe  — inrule matching (findExisting);
//   - server/service/collect/updates  — uprule field-level update plan
//     (planVodUpdate), the read-only module under cross-package verification;
//   - server/service/collect/images   — picReplaceable, cross-checked against
//     updates.PicReplaceable for the `j` (cover) gate.
//
// It owns no rule of its own: the only glue written here is the in-memory
// dedupe.Repository double and the sample vod detail fixture, both synthetic.
// Everything else is a real call into the existing packages. No database,
// cache, network or HTTP adapter is involved.
//
// Verified cross-module behaviors (D10 G3/G4):
//
//  1. inrule match → uprule field-level update: only fields whose uprule
//     letter is selected may change (the update whitelist), and every array
//     field a vod owns (play/download sources, persons, plots, tags, classes)
//     is carried forward verbatim so the ingest never wipes fields it did not
//     touch (missing-field retention);
//  2. a non-empty item value for an unselected field must not leak into the
//     payload (whitelist), and a missing/empty item value must not reset the
//     existing field (retention);
//  3. a matched row whose plan changes nothing routes to the skip outcome
//     (v11 not_need_update), while an unmatched row routes to insert (no plan);
//  4. updates.PicReplaceable and images.PicReplaceable agree, and
//     updates.UpruleLetters and dedupe.UpruleLetters agree, so the two slices
//     cannot diverge on the shared v11 rules they each mirror.
//
// Scope / 待联调 (pending wiring): the player/downloader registry filtering of
// incoming source groups (CollectIngestService::incomingGroups), the parsed
// IncomingPlay/IncomingDown injection, VodService::update persistence and
// Options.Purify (real HtmlSanitizer) belong to the ingest pipeline and are not
// implemented in any service slice yet; they stay integration-layer wiring.
package t51

import (
	"context"
	"reflect"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/dedupe"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/images"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/updates"
)

// vodRepo is the in-memory dedupe.Repository double for the vod content type.
// It returns the seeded rows verbatim (lowest-id first, mirroring the v11
// order('id','asc') contract the matcher relies on). Only synthetic rows are
// seeded; no database is involved.
type vodRepo struct {
	rows []dedupe.Row
}

func (r *vodRepo) Candidates(_ context.Context, _ dedupe.Mid) ([]dedupe.Row, error) {
	out := make([]dedupe.Row, len(r.rows))
	copy(out, r.rows)
	return out, nil
}

// sampleVodDetail is a synthetic vod detail with every array field populated so
// the missing-field-retention assertions have something to verify against. It
// is the D10 counterpart of the dedupe.Row the matcher returns: the pipeline
// fetches the full detail for the matched id and passes it to planVodUpdate.
func sampleVodDetail() updates.Detail {
	return updates.Detail{
		Serial:  "12",
		Remarks: "备注A",
		Year:    2024,
		Area:    "大陆",
		Lang:    "国语",
		Pic:     "http://cdn.example/old.jpg",
		Content: "<p>旧简介</p>",
		Sub:     "副标题",
		Version: "HD",
		State:   "0",
		Blurb:   "旧摘要",
		TV:      "优酷",
		Weekday: "周一",
		Total:   30,
		IsEnd:   1,
		PlaySources: []updates.Source{
			{Flag: "youku", URLs: []updates.SourceURL{{Name: "第1集", URL: "http://a.example/1.mp4"}}},
		},
		DownSources: []updates.Source{
			{Flag: "xz", URLs: []updates.SourceURL{{Name: "第1集", URL: "http://d.example/1.mp4"}}},
		},
		Persons: updates.Persons{
			Actor:    []string{"张三", "李四"},
			Director: []string{"王五"},
			Writer:   []string{"赵六"},
			Behind:   []string{"幕后"},
		},
		Plots:   []updates.Plot{{Name: "第1集", Detail: "剧情1"}},
		Tags:    []string{"动作", "喜剧"},
		Classes: []string{"电影", "院线"},
	}
}

// ——— 交叉规则 1：inrule 命中 → uprule 白名单字段级更新，数组字段原样带回 ———

func TestIngestUpdateWhitelistYearOnlyRetainsArrays(t *testing.T) {
	repo := &vodRepo{rows: []dedupe.Row{
		{ID: 1, Name: "X", Year: 2024, Area: "大陆", Lang: "国语"},
		{ID: 2, Name: "Y", Year: 2023},
	}}
	ctx := context.Background()

	// G3: 源条目 {name:"X", year:"2025"}，inrule=["a"]，uprule=["g"]。
	found, ok, err := dedupe.FindExisting(ctx, repo, dedupe.MidVod,
		[]string{"a"}, 0, "X", dedupe.ParseYear("2025"), dedupe.Item{})
	if err != nil {
		t.Fatalf("FindExisting = %v, want nil", err)
	}
	if !ok || found == nil || found.ID != 1 {
		t.Fatalf("FindExisting = (%v, %v), want id=1 found", found, ok)
	}

	detail := sampleVodDetail()
	detail.Year = found.Year // 与去重命中的存量行一致

	plan := updates.PlanVodUpdate(updates.UpdateInput{
		Letters: updates.FilterUprule(updates.MidVOD, []string{"g"}),
		Item:    updates.Item{"name": "X", "year": "2025"},
		Detail:  detail,
	})

	if !plan.Changed {
		t.Fatal("Changed = false, want true")
	}
	if plan.Year == nil || *plan.Year != 2025 {
		t.Fatalf("Year = %v, want 2025", plan.Year)
	}
	// 白名单：uprule=["g"] 只允许 year 变更，其余标量字段均为 nil（不提交）。
	if plan.Serial != nil || plan.Remarks != nil || plan.Area != nil ||
		plan.Lang != nil || plan.Pic != nil || plan.Content != nil ||
		plan.Sub != nil || plan.Version != nil || plan.State != nil ||
		plan.Blurb != nil || plan.TV != nil || plan.Weekday != nil ||
		plan.Total != nil || plan.IsEnd != nil {
		t.Fatalf("unexpected scalar change: %+v", plan)
	}
	// 缺失字段保留：数组字段全部原样带回，绝不清空。
	if !reflect.DeepEqual(plan.PlaySources, detail.PlaySources) {
		t.Fatalf("PlaySources not retained: %v", plan.PlaySources)
	}
	if !reflect.DeepEqual(plan.DownSources, detail.DownSources) {
		t.Fatalf("DownSources not retained: %v", plan.DownSources)
	}
	if !reflect.DeepEqual(plan.Persons, detail.Persons) {
		t.Fatalf("Persons not retained: %v", plan.Persons)
	}
	if !reflect.DeepEqual(plan.Plots, detail.Plots) {
		t.Fatalf("Plots not retained: %v", plan.Plots)
	}
	if !reflect.DeepEqual(plan.Tags, detail.Tags) {
		t.Fatalf("Tags not retained: %v", plan.Tags)
	}
	if !reflect.DeepEqual(plan.Classes, detail.Classes) {
		t.Fatalf("Classes not retained: %v", plan.Classes)
	}
}

// ——— 交叉规则 2：白名单外字段即使源条目给了非空新值也不得修改 ———

func TestIngestUnselectedFieldNotUpdatedDespiteNonEmptyItem(t *testing.T) {
	repo := &vodRepo{rows: []dedupe.Row{{ID: 1, Name: "X", Year: 2024, Area: "大陆"}}}
	ctx := context.Background()

	// 源条目 area/tag 都带非空新值，但 uprule=["g"]：白名单外字段一律不改。
	found, ok, err := dedupe.FindExisting(ctx, repo, dedupe.MidVod,
		[]string{"a"}, 0, "X", dedupe.ParseYear("2025"), dedupe.Item{Area: "香港"})
	if err != nil || !ok || found == nil {
		t.Fatalf("FindExisting = (%v, %v, %v), want found", found, ok, err)
	}

	detail := sampleVodDetail()
	plan := updates.PlanVodUpdate(updates.UpdateInput{
		Letters: updates.FilterUprule(updates.MidVOD, []string{"g"}),
		Item:    updates.Item{"name": "X", "year": "2025", "area": "香港", "tag": "科幻"},
		Detail:  detail,
	})
	if !plan.Changed || plan.Year == nil || *plan.Year != 2025 {
		t.Fatalf("year should change: %+v", plan)
	}
	// area 未命中白名单：非空新值也不得写入。
	if plan.Area != nil {
		t.Fatalf("Area = %v, want nil (whitelist excludes area)", plan.Area)
	}
	// tag 未命中白名单：标签数组原样保留，不被非空新值改写。
	if !reflect.DeepEqual(plan.Tags, detail.Tags) {
		t.Fatalf("Tags changed to %v, want retained %v", plan.Tags, detail.Tags)
	}
}

// ——— 交叉规则 3：命中但无字段变更 → not_need_update 跳过；未命中 → 新增 ———

func TestIngestNoChangeRoutesToSkip(t *testing.T) {
	repo := &vodRepo{rows: []dedupe.Row{{ID: 1, Name: "X", Year: 2024}}}
	ctx := context.Background()

	// 同名条目年份未变：去重命中，但 uprule=["g"] 下无任何字段变更。
	found, ok, err := dedupe.FindExisting(ctx, repo, dedupe.MidVod,
		[]string{"a"}, 0, "X", dedupe.ParseYear("2024"), dedupe.Item{})
	if err != nil || !ok || found == nil {
		t.Fatalf("FindExisting = (%v, %v, %v), want found", found, ok, err)
	}

	detail := sampleVodDetail() // Year 2024 == item year
	plan := updates.PlanVodUpdate(updates.UpdateInput{
		Letters: updates.FilterUprule(updates.MidVOD, []string{"g"}),
		Item:    updates.Item{"name": "X", "year": "2024"},
		Detail:  detail,
	})
	if plan.Changed {
		t.Fatalf("no field changed but Changed=true: %+v", plan)
	}
	// not_need_update 跳过前的计划仍应带回数组字段，供调用方判断。
	if !reflect.DeepEqual(plan.PlaySources, detail.PlaySources) {
		t.Fatalf("array fields not retained on no-change: %v", plan.PlaySources)
	}
}

func TestIngestNoMatchRoutesToInsertNotUpdate(t *testing.T) {
	repo := &vodRepo{rows: []dedupe.Row{{ID: 1, Name: "X", Year: 2024}}}
	ctx := context.Background()

	// 全新名称：去重未命中 → 管线走新增分支，不产生更新计划。
	found, ok, err := dedupe.FindExisting(ctx, repo, dedupe.MidVod,
		[]string{"a"}, 0, "NewName", dedupe.ParseYear("2025"), dedupe.Item{})
	if err != nil {
		t.Fatalf("FindExisting = %v, want nil", err)
	}
	if ok || found != nil {
		t.Fatalf("FindExisting = (%v, %v), want not found (insert path)", found, ok)
	}
}

// ——— 交叉规则 4：FilterUprule 丢弃非法字母 + j 封面门控组合 ———

func TestIngestFilterUpruleAndPicGateComposition(t *testing.T) {
	repo := &vodRepo{rows: []dedupe.Row{{ID: 1, Name: "X", Year: 2024}}}
	ctx := context.Background()

	found, ok, err := dedupe.FindExisting(ctx, repo, dedupe.MidVod,
		[]string{"a"}, 0, "X", dedupe.ParseYear("2025"), dedupe.Item{})
	if err != nil || !ok || found == nil {
		t.Fatalf("FindExisting = (%v, %v, %v), want found", found, ok, err)
	}

	// 配置 uprule=["g","z","j"]：z 非法被 FilterUprule 丢弃；j 命中但旧封面已
	// 本地化，picReplaceable=false，所以最终只有 year 变更。
	detail := sampleVodDetail()
	detail.Pic = "/local/old.jpg" // 已本地化，不可覆盖
	letters := updates.FilterUprule(updates.MidVOD, []string{"g", "z", "j"})
	if !reflect.DeepEqual(letters, []string{"g", "j"}) {
		t.Fatalf("FilterUprule = %v, want [g j]", letters)
	}
	plan := updates.PlanVodUpdate(updates.UpdateInput{
		Letters: letters,
		Item:    updates.Item{"name": "X", "year": "2025", "pic": "http://cdn.example/new.jpg"},
		Detail:  detail,
	})
	if !plan.Changed || plan.Year == nil || *plan.Year != 2025 {
		t.Fatalf("year should change: %+v", plan)
	}
	if plan.Pic != nil || plan.PicChanged {
		t.Fatalf("localized pic should not be replaced: Pic=%v PicChanged=%v", plan.Pic, plan.PicChanged)
	}
}

// ——— 跨包一致性：两个切片各自复刻的 v11 规则不得分歧 ———

func TestPicReplaceableAgreesAcrossUpdatesAndImages(t *testing.T) {
	cases := []struct {
		name, newPic, oldPic string
	}{
		{"empty old", "http://a/b.jpg", ""},
		{"remote old differ", "http://a/b2.jpg", "http://a/b.jpg"},
		{"localized old", "http://a/b.jpg", "/local/b.jpg"},
		{"empty new", "", "http://a/b.jpg"},
		{"same remote", "http://a/b.jpg", "http://a/b.jpg"},
		{"err marker", "http://a/b.jpg", "http://a/b.jpg#err"},
		{"https differ", "https://a/c.jpg", "https://a/d.jpg"},
		{"err marker same remote", "http://a/b.jpg", "http://a/b.jpg#err"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			gotUpdates := updates.PicReplaceable(c.newPic, c.oldPic)
			gotImages := images.PicReplaceable(c.newPic, c.oldPic)
			if gotUpdates != gotImages {
				t.Fatalf("updates.PicReplaceable(%q,%q)=%v != images.PicReplaceable=%v",
					c.newPic, c.oldPic, gotUpdates, gotImages)
			}
		})
	}
}

func TestUpruleLetterTablesAgreeAcrossUpdatesAndDedupe(t *testing.T) {
	pairs := []struct {
		name       string
		updatesMid int
		dedupeMid  dedupe.Mid
	}{
		{"vod", updates.MidVOD, dedupe.MidVod},
		{"art", updates.MidArt, dedupe.MidArt},
		{"manga", updates.MidManga, dedupe.MidManga},
	}
	for _, p := range pairs {
		t.Run(p.name, func(t *testing.T) {
			a := updates.UpruleLetters(p.updatesMid)
			b := dedupe.UpruleLetters(p.dedupeMid)
			if !reflect.DeepEqual(a, b) {
				t.Fatalf("updates.UpruleLetters(%d)=%v != dedupe.UpruleLetters(%d)=%v",
					p.updatesMid, a, p.dedupeMid, b)
			}
			if len(a) == 0 {
				t.Fatalf("empty uprule letter table for %s", p.name)
			}
		})
	}
}
