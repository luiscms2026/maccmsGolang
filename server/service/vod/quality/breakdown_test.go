package quality

import "testing"

func TestIsKnownMid(t *testing.T) {
	for _, mid := range []int{MIDVod, MIDArt, MIDManga} {
		if !IsKnownMid(mid) {
			t.Fatalf("IsKnownMid(%d) = false, want true", mid)
		}
	}
	// topic(3)/actor(8)/role(9)/website(11) are not scored content modules.
	for _, mid := range []int{0, 3, 8, 9, 11, -1, 99} {
		if IsKnownMid(mid) {
			t.Fatalf("IsKnownMid(%d) = true, want false", mid)
		}
	}
}

func TestScoreCompleteness(t *testing.T) {
	fullVod := Row{En: "e", Sub: "s", Area: "a", Lang: "l", Year: 2020, Author: "u"}
	cases := []struct {
		name string
		mid  int
		row  Row
		want int
	}{
		{"vod all filled", MIDVod, fullVod, 100},
		{"vod half filled", MIDVod, Row{En: "e", Sub: "s", Area: "a"}, 50},                                           // 3/6
		{"vod year zero not filled", MIDVod, Row{En: "e", Sub: "s", Area: "a", Lang: "l", Year: 0, Author: "u"}, 83}, // 5/6 -> round(83.33)
		{"vod empty", MIDVod, Row{}, 0},
		{"art all filled", MIDArt, Row{En: "e", Sub: "s", Author: "u", SourceName: "n"}, 100},
		{"art three of four", MIDArt, Row{En: "e", Sub: "s", Author: "u"}, 75},
		{"manga same fields as art", MIDManga, Row{En: "e", Sub: "s", Author: "u", SourceName: "n"}, 100},
		{"unknown mid zero", 3, fullVod, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ScoreCompleteness(c.mid, c.row); got != c.want {
				t.Fatalf("ScoreCompleteness(%d) = %d, want %d", c.mid, got, c.want)
			}
		})
	}
}

func TestScoreBlurb(t *testing.T) {
	cases := []struct {
		name   string
		blurb  string
		target int
		want   int
	}{
		{"empty scores 0", "", 20, 0},
		{"whitespace scores 0", "   ", 20, 0},
		{"two runes of ten", "这是", 10, 20},
		{"target zero treated as one", "这是", 0, 100}, // 2/1*100 capped at 100
		{"over target capped", "这是一个很长的简介内容", 4, 100},
		{"multibyte rune count", "测试", 4, 50}, // 2 runes / 4 * 100
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ScoreBlurb(c.blurb, c.target); got != c.want {
				t.Fatalf("ScoreBlurb(%q, %d) = %d, want %d", c.blurb, c.target, got, c.want)
			}
		})
	}
}

func TestScoreCover(t *testing.T) {
	if got := ScoreCover("https://x/a.jpg"); got != 100 {
		t.Fatalf("ScoreCover(filled) = %d, want 100", got)
	}
	if got := ScoreCover(""); got != 0 {
		t.Fatalf("ScoreCover(empty) = %d, want 0", got)
	}
	if got := ScoreCover("   "); got != 0 {
		t.Fatalf("ScoreCover(whitespace) = %d, want 0", got)
	}
}

func TestScoreResource(t *testing.T) {
	cases := []struct {
		name          string
		mid           int
		content       string
		resourceCount int
		target        int
		want          int
	}{
		{"vod three of five", MIDVod, "", 3, 5, 60},
		{"vod target zero treated as one", MIDVod, "", 3, 0, 100}, // 3/1*100 capped
		{"manga uses injected count", MIDManga, "", 2, 4, 50},
		{"art pages from content", MIDArt, "a$$$b$$$c", 0, 4, 75}, // 3 pages
		{"art empty content zero", MIDArt, "", 0, 4, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ScoreResource(c.mid, c.content, c.resourceCount, c.target); got != c.want {
				t.Fatalf("ScoreResource(%d) = %d, want %d", c.mid, got, c.want)
			}
		})
	}
}

func TestArtPageCount(t *testing.T) {
	if got := artPageCount(""); got != 0 {
		t.Fatalf("artPageCount(empty) = %d, want 0", got)
	}
	if got := artPageCount("single"); got != 1 {
		t.Fatalf("artPageCount(single) = %d, want 1", got)
	}
	if got := artPageCount("a$$$b$$$c"); got != 3 {
		t.Fatalf("artPageCount(a$$$b$$$c) = %d, want 3", got)
	}
}

func TestScoreDuplicate(t *testing.T) {
	cases := []struct {
		name       string
		rowName    string
		duplicates int
		penalty    int
		want       int
	}{
		{"empty name full score", "", 5, 10, 100},
		{"no duplicates full score", "x", 0, 10, 100},
		{"two duplicates at penalty ten", "x", 2, 10, 80},
		{"floored at zero", "x", 12, 10, 0},
		{"negative penalty has no upper clamp", "x", 1, -5, 105},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ScoreDuplicate(c.rowName, c.duplicates, c.penalty); got != c.want {
				t.Fatalf("ScoreDuplicate(%q, %d, %d) = %d, want %d", c.rowName, c.duplicates, c.penalty, got, c.want)
			}
		})
	}
}

func TestScoreAudit(t *testing.T) {
	vod := []struct {
		status int
		want   int
	}{
		{1, 100}, {4, 90}, {0, 50}, {3, 40}, {2, 0}, {99, 50},
	}
	for _, c := range vod {
		if got := ScoreAudit(MIDVod, c.status); got != c.want {
			t.Fatalf("ScoreAudit(vod, %d) = %d, want %d", c.status, got, c.want)
		}
	}
	for _, c := range []struct {
		status int
		want   int
	}{{1, 100}, {0, 50}, {2, 50}} {
		if got := ScoreAudit(MIDArt, c.status); got != c.want {
			t.Fatalf("ScoreAudit(art, %d) = %d, want %d", c.status, got, c.want)
		}
		if got := ScoreAudit(MIDManga, c.status); got != c.want {
			t.Fatalf("ScoreAudit(manga, %d) = %d, want %d", c.status, got, c.want)
		}
	}
}

func TestComputeBreakdown(t *testing.T) {
	row := Row{
		Name: "测试片", En: "e", Sub: "s", Area: "a", Lang: "l", Year: 2020,
		Author: "u", Blurb: "这是一个简介", Pic: "https://x/a.jpg", Status: 1,
	}
	cfg := Config{
		BlurbTargetLength: 20, ResourceTargetCount: 5, DuplicatePenalty: 10,
		WeightCompleteness: 1, WeightBlurb: 1, WeightCover: 1,
		WeightResource: 1, WeightDuplicate: 1, WeightAudit: 1,
	}
	// blurb "这是一个简介" = 6 runes -> 6/20*100 = 30.
	b := ComputeBreakdown(MIDVod, 42, row, cfg, Counts{Resource: 3, Duplicate: 0})

	want := Breakdown{
		Mid: MIDVod, RID: 42, TotalScore: 82,
		ScoreCompleteness: 100, ScoreBlurb: 30, ScoreCover: 100,
		ScoreResource: 60, ScoreDuplicate: 100, ScoreAudit: 100,
	}
	if b != want {
		t.Fatalf("ComputeBreakdown = %+v, want %+v", b, want)
	}

	// 490/6 = 81.666… -> round to 82.
	if b.TotalScore != 82 {
		t.Fatalf("TotalScore = %d, want 82", b.TotalScore)
	}
}

func TestComputeBreakdownZeroWeights(t *testing.T) {
	row := Row{Name: "x", En: "e", Sub: "s", Area: "a", Lang: "l", Year: 2020, Author: "u", Blurb: "b", Pic: "p", Status: 1}
	cfg := Config{BlurbTargetLength: 10, ResourceTargetCount: 5, DuplicatePenalty: 10}
	b := ComputeBreakdown(MIDVod, 1, row, cfg, Counts{Resource: 2, Duplicate: 0})
	if b.TotalScore != 0 {
		t.Fatalf("TotalScore = %d, want 0 (zero weight sum)", b.TotalScore)
	}
	if b.ScoreCompleteness != 100 || b.ScoreBlurb == 0 {
		t.Fatalf("sub-scores must still compute: %+v", b)
	}
}

func TestErrorCode(t *testing.T) {
	if got := ErrorCode(&Error{Code: CodeNotFound}); got != CodeNotFound {
		t.Fatalf("ErrorCode = %q, want %q", got, CodeNotFound)
	}
	if got := ErrorCode(nil); got != "" {
		t.Fatalf("ErrorCode(nil) = %q, want empty", got)
	}
}
