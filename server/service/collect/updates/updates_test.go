package updates

import (
	"reflect"
	"strings"
	"testing"
)

// sampleDetail returns a populated detail so array-retention assertions have
// something to check against.
func sampleDetail() Detail {
	return Detail{
		Serial:      "12",
		Remarks:     "备注A",
		Year:        2024,
		Area:        "大陆",
		Lang:        "国语",
		Pic:         "http://cdn/old.jpg",
		Content:     "<p>旧简介</p>",
		Sub:         "副标题",
		Version:     "HD",
		State:       "0",
		Blurb:       "旧摘要",
		TV:          "优酷",
		Weekday:     "周一",
		Total:       30,
		IsEnd:       1,
		PlaySources: []Source{{Flag: "youku", URLs: []SourceURL{{Name: "第1集", URL: "http://a/1.mp4"}}}},
		DownSources: []Source{{Flag: "xz", URLs: []SourceURL{{Name: "第1集", URL: "http://d/1.mp4"}}}},
		Persons: Persons{
			Actor:    []string{"张三", "李四"},
			Director: []string{"王五"},
			Writer:   []string{"赵六"},
			Behind:   []string{"幕后"},
		},
		Plots:   []Plot{{Name: "第1集", Detail: "剧情1"}},
		Tags:    []string{"动作", "喜剧"},
		Classes: []string{"电影", "院线"},
	}
}

func TestUpruleLetters(t *testing.T) {
	if got := UpruleLetters(MidVOD); len(got) != 23 || got[0] != "a" || got[22] != "w" {
		t.Fatalf("UpruleLetters(vod) = %v, want a..w (23 letters)", got)
	}
	if got, want := UpruleLetters(MidArt), []string{"a", "b", "c", "d", "e", "f"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("UpruleLetters(art) = %v, want %v", got, want)
	}
	if got, want := UpruleLetters(MidManga), []string{"a"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("UpruleLetters(manga) = %v, want %v", got, want)
	}
	if got := UpruleLetters(999); got != nil {
		t.Fatalf("UpruleLetters(unknown) = %v, want nil", got)
	}
}

func TestFilterUprule(t *testing.T) {
	got := FilterUprule(MidVOD, []string{"g", "z", "g", "a", "1"})
	want := []string{"g", "a"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("FilterUprule = %v, want %v", got, want)
	}
}

func TestPlanVodUpdateYearOnlyKeepsOtherFields(t *testing.T) {
	// G acceptance case 3: uprule=["g"] must change only year and carry every
	// array field forward, never clearing them.
	in := UpdateInput{
		Letters: []string{"g"},
		Item:    Item{"name": "X", "year": "2025"},
		Detail:  sampleDetail(),
	}
	p := PlanVodUpdate(in)
	if !p.Changed {
		t.Fatal("Changed = false, want true")
	}
	if p.Year == nil || *p.Year != 2025 {
		t.Fatalf("Year = %v, want 2025", p.Year)
	}
	if p.Serial != nil || p.Remarks != nil || p.Area != nil || p.Pic != nil || p.Content != nil {
		t.Fatalf("unexpected scalar changes: %+v", p)
	}
	if !reflect.DeepEqual(p.PlaySources, sampleDetail().PlaySources) {
		t.Fatalf("PlaySources not retained: %v", p.PlaySources)
	}
	if !reflect.DeepEqual(p.Persons, sampleDetail().Persons) {
		t.Fatalf("Persons not retained: %v", p.Persons)
	}
	if !reflect.DeepEqual(p.Tags, sampleDetail().Tags) {
		t.Fatalf("Tags not retained: %v", p.Tags)
	}
	if !reflect.DeepEqual(p.Classes, sampleDetail().Classes) {
		t.Fatalf("Classes not retained: %v", p.Classes)
	}
	if !reflect.DeepEqual(p.Plots, sampleDetail().Plots) {
		t.Fatalf("Plots not retained: %v", p.Plots)
	}
}

func TestPlanVodUpdateYearMissingOrSameIsNoChange(t *testing.T) {
	// Missing/empty year must not reset the year (missing-field retention).
	in := UpdateInput{Letters: []string{"g"}, Item: Item{"name": "X"}, Detail: sampleDetail()}
	if p := PlanVodUpdate(in); p.Changed {
		t.Fatalf("missing year => Changed = true, want false: %+v", p)
	}
	// Non-digit year is ignored (v11 ctype_digit guard).
	in.Item = Item{"name": "X", "year": "2024abc"}
	if p := PlanVodUpdate(in); p.Changed {
		t.Fatalf("non-digit year => Changed = true, want false")
	}
	// Same year => no change.
	in.Item = Item{"name": "X", "year": "2024"}
	if p := PlanVodUpdate(in); p.Changed {
		t.Fatalf("same year => Changed = true, want false")
	}
}

func TestPlanVodUpdateScalarLetters(t *testing.T) {
	cases := []struct {
		letter, key, itemVal, detailVal string
		field                           func(*Plan) *string
	}{
		{"d", "remarks", "新备注", "备注A", func(p *Plan) *string { return p.Remarks }},
		{"h", "area", "香港", "大陆", func(p *Plan) *string { return p.Area }},
		{"i", "lang", "粤语", "国语", func(p *Plan) *string { return p.Lang }},
		{"m", "sub", "新副题", "副标题", func(p *Plan) *string { return p.Sub }},
		{"p", "version", "BD", "HD", func(p *Plan) *string { return p.Version }},
		{"q", "state", "1", "0", func(p *Plan) *string { return p.State }},
		{"s", "tv", "腾讯", "优酷", func(p *Plan) *string { return p.TV }},
		{"t", "weekday", "周二", "周一", func(p *Plan) *string { return p.Weekday }},
	}
	for _, c := range cases {
		t.Run(c.letter, func(t *testing.T) {
			d := sampleDetail()
			p := PlanVodUpdate(UpdateInput{Letters: []string{c.letter}, Item: Item{c.key: c.itemVal}, Detail: d})
			if !p.Changed {
				t.Fatalf("%s: Changed = false, want true", c.letter)
			}
			got := c.field(&p)
			if got == nil || *got != c.itemVal {
				t.Fatalf("%s = %v, want %q", c.letter, got, c.itemVal)
			}
			// Empty value must not overwrite (retention).
			p2 := PlanVodUpdate(UpdateInput{Letters: []string{c.letter}, Item: Item{c.key: ""}, Detail: d})
			if p2.Changed || c.field(&p2) != nil {
				t.Fatalf("%s empty => Changed/field unexpected: %+v", c.letter, p2)
			}
		})
	}
}

func TestPlanVodUpdateSerialMax(t *testing.T) {
	d := sampleDetail() // Serial "12"
	p := PlanVodUpdate(UpdateInput{Letters: []string{"c"}, Item: Item{"serial": "20"}, Detail: d})
	if p.Serial == nil || *p.Serial != "20" {
		t.Fatalf("serial = %v, want 20", p.Serial)
	}
	// New smaller than old keeps the larger value.
	p = PlanVodUpdate(UpdateInput{Letters: []string{"c"}, Item: Item{"serial": "5"}, Detail: d})
	if p.Changed || p.Serial != nil {
		t.Fatalf("serial smaller => unexpected change: %+v", p)
	}
	// Non-digit old replaces outright.
	d.Serial = "abc"
	p = PlanVodUpdate(UpdateInput{Letters: []string{"c"}, Item: Item{"serial": "3"}, Detail: d})
	if p.Serial == nil || *p.Serial != "3" {
		t.Fatalf("serial over non-digit = %v, want 3", p.Serial)
	}
}

func TestPlanVodUpdatePersons(t *testing.T) {
	d := sampleDetail()
	p := PlanVodUpdate(UpdateInput{Letters: []string{"f"}, Item: Item{"actor": "张三,李四,王五"}, Detail: d})
	if !p.Changed || !reflect.DeepEqual(p.Persons.Actor, []string{"张三", "李四", "王五"}) {
		t.Fatalf("actor = %v, want 张三/李四/王五", p.Persons.Actor)
	}
	// Unchanged persons => no change, other roles retained.
	p = PlanVodUpdate(UpdateInput{Letters: []string{"f"}, Item: Item{"actor": "张三,李四"}, Detail: d})
	if p.Changed {
		t.Fatalf("same actor => Changed = true, want false")
	}
	if !reflect.DeepEqual(p.Persons.Director, d.Persons.Director) {
		t.Fatalf("director not retained: %v", p.Persons.Director)
	}
}

func TestPlanVodUpdatePic(t *testing.T) {
	d := sampleDetail()
	// Old localized (non-http) => not replaceable.
	d.Pic = "/local/old.jpg"
	p := PlanVodUpdate(UpdateInput{Letters: []string{"j"}, Item: Item{"pic": "http://cdn/new.jpg"}, Detail: d})
	if p.Changed || p.Pic != nil {
		t.Fatalf("localized old pic => unexpected change: %+v", p)
	}
	// Old remote => replace.
	d.Pic = "http://cdn/old.jpg"
	p = PlanVodUpdate(UpdateInput{Letters: []string{"j"}, Item: Item{"pic": "http://cdn/new.jpg"}, Detail: d})
	if !p.PicChanged || p.Pic == nil || *p.Pic != "http://cdn/new.jpg" {
		t.Fatalf("remote old pic => %+v, want replaced", p)
	}
	// Empty new => not replace.
	p = PlanVodUpdate(UpdateInput{Letters: []string{"j"}, Item: Item{"pic": ""}, Detail: d})
	if p.PicChanged {
		t.Fatalf("empty new pic => unexpected change")
	}
	// #err marker => replace even with same-looking remote value.
	d.Pic = "http://cdn/old.jpg#err"
	p = PlanVodUpdate(UpdateInput{Letters: []string{"j"}, Item: Item{"pic": "http://cdn/old.jpg"}, Detail: d})
	if !p.PicChanged || p.Pic == nil || *p.Pic != "http://cdn/old.jpg" {
		t.Fatalf("#err old pic => %+v, want replaced", p)
	}
}

func TestPlanVodUpdateContent(t *testing.T) {
	d := sampleDetail()
	// Purify injection changes the comparison value; payload keeps raw.
	p := PlanVodUpdate(UpdateInput{
		Letters: []string{"k"},
		Item:    Item{"content": "<p>新简介</p>"},
		Detail:  d,
		Options: Options{Purify: func(s string) string { return "新简介" }},
	})
	if !p.Changed || p.Content == nil || *p.Content != "<p>新简介</p>" {
		t.Fatalf("content = %v, want raw <p>新简介</p>", p.Content)
	}
	// No purify => compare raw against detail "<p>旧简介</p>".
	p = PlanVodUpdate(UpdateInput{Letters: []string{"k"}, Item: Item{"content": "<p>新简介</p>"}, Detail: d})
	if !p.Changed {
		t.Fatalf("raw comparison should differ")
	}
	// Same sanitized content => no change.
	d.Content = "新简介"
	p = PlanVodUpdate(UpdateInput{
		Letters: []string{"k"},
		Item:    Item{"content": "<p>新简介</p>"},
		Detail:  d,
		Options: Options{Purify: func(s string) string { return "新简介" }},
	})
	if p.Changed {
		t.Fatalf("same sanitized content => Changed = true, want false")
	}
}

func TestPlanVodUpdateTagsAndClasses(t *testing.T) {
	d := sampleDetail()
	p := PlanVodUpdate(UpdateInput{Letters: []string{"l"}, Item: Item{"tag": "动作,喜剧,科幻"}, Detail: d})
	if !reflect.DeepEqual(p.Tags, []string{"动作", "喜剧", "科幻"}) {
		t.Fatalf("tags = %v", p.Tags)
	}
	// Classes merge with old, not overwrite.
	p = PlanVodUpdate(UpdateInput{Letters: []string{"n"}, Item: Item{"class": "电影,独家"}, Detail: d})
	if !reflect.DeepEqual(p.Classes, []string{"电影", "院线", "独家"}) {
		t.Fatalf("classes = %v, want merged", p.Classes)
	}
}

func TestPlanVodUpdateBlurbFallback(t *testing.T) {
	d := sampleDetail()
	long := strings.Repeat("字", 120)
	p := PlanVodUpdate(UpdateInput{Letters: []string{"r"}, Item: Item{"content": "<p>" + long + "</p>"}, Detail: d})
	if p.Blurb == nil || len([]rune(*p.Blurb)) != 100 {
		t.Fatalf("blurb fallback length = %v, want 100 runes", p.Blurb)
	}
	// Explicit blurb wins over the fallback.
	p = PlanVodUpdate(UpdateInput{Letters: []string{"r"}, Item: Item{"blurb": "显式摘要", "content": long}, Detail: d})
	if p.Blurb == nil || *p.Blurb != "显式摘要" {
		t.Fatalf("explicit blurb = %v", p.Blurb)
	}
}

func TestPlanVodUpdateTotalAndIsEnd(t *testing.T) {
	d := sampleDetail()
	p := PlanVodUpdate(UpdateInput{Letters: []string{"u"}, Item: Item{"total": "40"}, Detail: d})
	if p.Total == nil || *p.Total != 40 {
		t.Fatalf("total = %v, want 40", p.Total)
	}
	p = PlanVodUpdate(UpdateInput{Letters: []string{"u"}, Item: Item{"total": "99999999999"}, Detail: d})
	if p.Total == nil || *p.Total != 16777215 {
		t.Fatalf("total cap = %v, want 16777215", p.Total)
	}
	// Missing isend must not reset finished flag to 0.
	p = PlanVodUpdate(UpdateInput{Letters: []string{"v"}, Item: Item{}, Detail: d})
	if p.Changed || p.IsEnd != nil {
		t.Fatalf("missing isend => unexpected change: %+v", p)
	}
	p = PlanVodUpdate(UpdateInput{Letters: []string{"v"}, Item: Item{"isend": "0"}, Detail: d})
	if p.IsEnd == nil || *p.IsEnd != 0 {
		t.Fatalf("isend=0 => %v, want 0", p.IsEnd)
	}
}

func TestPlanVodUpdatePlots(t *testing.T) {
	d := sampleDetail()
	p := PlanVodUpdate(UpdateInput{Letters: []string{"w"}, Item: Item{"plot_name": "第1集$$$第2集", "plot_detail": "A$$$B"}, Detail: d})
	if !reflect.DeepEqual(p.Plots, []Plot{{Name: "第1集", Detail: "A"}, {Name: "第2集", Detail: "B"}}) {
		t.Fatalf("plots = %v", p.Plots)
	}
}

func TestPlanVodUpdateNoLettersNoChange(t *testing.T) {
	p := PlanVodUpdate(UpdateInput{Item: Item{"year": "2025"}, Detail: sampleDetail()})
	if p.Changed {
		t.Fatalf("no letters => Changed = true, want false")
	}
	// Array fields still retained.
	if !reflect.DeepEqual(p.PlaySources, sampleDetail().PlaySources) {
		t.Fatalf("array fields not retained with no letters")
	}
}

func TestMergeSources(t *testing.T) {
	existing := []Source{{Flag: "youku", URLs: []SourceURL{{Name: "第1集", URL: "http://a/1.mp4"}}}}

	t.Run("append new flag", func(t *testing.T) {
		got, ok := MergeSources(existing, []Group{{Flag: "qq", URLs: []SourceURL{{Name: "第1集", URL: "http://b/1.mp4"}}}}, 0)
		if !ok || len(got) != 2 || got[1].Flag != "qq" {
			t.Fatalf("append = %v/%v", got, ok)
		}
		// existing slice untouched.
		if len(existing) != 1 {
			t.Fatalf("existing mutated")
		}
	})

	t.Run("urlrole 0 replace same flag", func(t *testing.T) {
		got, ok := MergeSources(existing, []Group{{Flag: "youku", URLs: []SourceURL{{Name: "第2集", URL: "http://a/2.mp4"}}}}, 0)
		if !ok || got[0].URLs[0].Name != "第2集" || len(got[0].URLs) != 1 {
			t.Fatalf("replace = %v", got)
		}
	})

	t.Run("urlrole 1 union same flag existing first", func(t *testing.T) {
		got, ok := MergeSources(existing, []Group{{Flag: "youku", URLs: []SourceURL{{Name: "第1集", URL: "http://a/1.mp4"}, {Name: "第2集", URL: "http://a/2.mp4"}}}}, 1)
		if !ok || len(got[0].URLs) != 2 || got[0].URLs[0].Name != "第1集" {
			t.Fatalf("union = %v", got)
		}
	})

	t.Run("no change returns false", func(t *testing.T) {
		got, ok := MergeSources(existing, []Group{{Flag: "youku", URLs: []SourceURL{{Name: "第1集", URL: "http://a/1.mp4"}}}}, 0)
		if ok {
			t.Fatalf("identical group => changed, want false: %v", got)
		}
	})
}

func TestMergeSourcesNeverSharesBackingStorage(t *testing.T) {
	// v11 mergeSources starts from `$result = $existing`, which in PHP is a
	// copy-on-write array: mutating the returned plan can never alter the
	// caller's detail (and vice versa). Go slices share backing arrays, so the
	// retained groups must be deep-copied to reproduce that value semantics.
	// A flag absent from incoming is retained verbatim; its URLs must not alias
	// the input Detail's URLs in either direction.
	existing := []Source{{Flag: "youku", URLs: []SourceURL{{Name: "第1集", URL: "http://a/1.mp4"}}}}
	got, ok := MergeSources(existing, []Group{{Flag: "qq", URLs: []SourceURL{{Name: "第1集", URL: "http://b/1.mp4"}}}}, 0)
	if !ok || len(got) != 2 {
		t.Fatalf("MergeSources = %v/%v, want 2 groups appended", got, ok)
	}

	// Mutating the returned retained group must not leak into the input Detail.
	got[0].URLs[0].Name = "篡改"
	if existing[0].URLs[0].Name != "第1集" {
		t.Fatalf("returned plan mutated input Detail: existing = %v", existing[0].URLs)
	}
	// Mutating the input Detail must not leak into the returned plan.
	existing[0].URLs[0].URL = "http://a/mutated.mp4"
	if got[0].URLs[0].URL != "http://a/1.mp4" {
		t.Fatalf("input Detail mutated returned plan: got = %v", got[0].URLs)
	}
}

func TestPicReplaceable(t *testing.T) {
	cases := []struct {
		name, new, old string
		want           bool
	}{
		{"empty old replace", "http://a/b.jpg", "", true},
		{"remote old differ", "http://a/b2.jpg", "http://a/b.jpg", true},
		{"localized old", "http://a/b.jpg", "/local/b.jpg", false},
		{"empty new", "", "http://a/b.jpg", false},
		{"same remote", "http://a/b.jpg", "http://a/b.jpg", false},
		{"err marker", "http://a/b.jpg", "http://a/b.jpg#err", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := PicReplaceable(c.new, c.old); got != c.want {
				t.Fatalf("PicReplaceable(%q, %q) = %v, want %v", c.new, c.old, got, c.want)
			}
		})
	}
}

func TestSplitList(t *testing.T) {
	got := SplitList("张三,李四，王五/赵六|钱七、张三")
	want := []string{"张三", "李四", "王五", "赵六", "钱七"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SplitList = %v, want %v", got, want)
	}
}

func TestFilledZeroCountsAsEmpty(t *testing.T) {
	// v11 CollectIngestService::filled mirrors PHP empty(): after trim the
	// empty string AND the literal "0" both count as empty, so a source item
	// sending "0" for a scalar field must not overwrite the existing value
	// (missing-field / whitelist retention). "00"/"0.0" are non-empty.
	cases := []struct {
		in   string
		want bool
	}{
		{"", false},
		{"   ", false},
		{"0", false},
		{" 0 ", false},
		{"00", true},
		{"0.0", true},
		{"a", true},
	}
	for _, c := range cases {
		if got := Filled(c.in); got != c.want {
			t.Errorf("Filled(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestPlanVodUpdateStateZeroRetained(t *testing.T) {
	// A published detail (state="1") must not be flipped to unpublished by a
	// source item carrying state="0": Filled("0") is false in v11.
	d := sampleDetail()
	d.State = "1"
	p := PlanVodUpdate(UpdateInput{Letters: []string{"q"}, Item: Item{"state": "0"}, Detail: d})
	if p.Changed || p.State != nil {
		t.Fatalf("state=\"0\" => unexpected change: %+v", p)
	}
}

func TestParsePlots(t *testing.T) {
	if got := ParsePlots("$", "$$"); got != nil {
		t.Fatalf("ParsePlots(empty) = %v, want nil", got)
	}
	got := ParsePlots("第1集$$$第2集$", "$A$$$B$")
	want := []Plot{{Name: "第1集", Detail: "A"}, {Name: "第2集", Detail: "B"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParsePlots = %v, want %v", got, want)
	}
}
