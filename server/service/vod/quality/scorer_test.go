package quality

import (
	"math"
	"testing"
)

const testNow = 1734200000.0

func almostEqual(a, b float64) bool {
	return math.Abs(a-b) < 1e-9
}

func TestFreshness(t *testing.T) {
	// 30 days old with halflife 30 -> exp(-1)*100.
	want := math.Exp(-1) * 100
	if got := Freshness(testNow-30*86400, 30, testNow); !almostEqual(got, want) {
		t.Fatalf("Freshness(30d, 30) = %v, want %v", got, want)
	}
	// halflife <= 0 defaults to 30.
	if got := Freshness(testNow-30*86400, 0, testNow); !almostEqual(got, want) {
		t.Fatalf("Freshness(halflife 0) = %v, want %v", got, want)
	}
	// future time_add floors delta at 0 -> 100.
	if got := Freshness(testNow+86400, 30, testNow); !almostEqual(got, 100) {
		t.Fatalf("Freshness(future) = %v, want 100", got)
	}
	// now == time_add -> 100.
	if got := Freshness(testNow, 30, testNow); !almostEqual(got, 100) {
		t.Fatalf("Freshness(now) = %v, want 100", got)
	}
}

func TestCompleteness(t *testing.T) {
	full := Content{Blurb: "b", Tag: "1", Pic: "p", Content: "c"}
	if got := Completeness(full, false); !almostEqual(got, 100) {
		t.Fatalf("Completeness(full) = %v, want 100", got)
	}
	if got := Completeness(Content{}, false); !almostEqual(got, 0) {
		t.Fatalf("Completeness(empty) = %v, want 0", got)
	}
	// vod adds actor: 4/5 filled = 80.
	if got := Completeness(full, true); !almostEqual(got, 80) {
		t.Fatalf("Completeness(no actor, withActor) = %v, want 80", got)
	}
	if got := Completeness(Content{Blurb: "b", Tag: "1", Pic: "p", Content: "c", Actor: "1"}, true); !almostEqual(got, 100) {
		t.Fatalf("Completeness(actor, withActor) = %v, want 100", got)
	}
}

func TestNormalizeWeights(t *testing.T) {
	// Default weights sum to ~1: the renormalization divides by that sum, so
	// each field stays within float error of the default (v11 divides
	// unconditionally; it does not special-case a sum of 1).
	d := DefaultWeights()
	got := NormalizeWeights(d)
	if !almostEqual(got.Behavior, d.Behavior) || !almostEqual(got.Interact, d.Interact) ||
		!almostEqual(got.Complete, d.Complete) || !almostEqual(got.Fresh, d.Fresh) {
		t.Fatalf("NormalizeWeights(default) = %+v, want ~%+v", got, d)
	}
	// Uniform -> quarters.
	if got := NormalizeWeights(Weights{1, 1, 1, 1}); got != (Weights{0.25, 0.25, 0.25, 0.25}) {
		t.Fatalf("NormalizeWeights(uniform) = %+v", got)
	}
	// All zero/negative -> default.
	if got := NormalizeWeights(Weights{}); got != d {
		t.Fatalf("NormalizeWeights(zero) = %+v, want default", got)
	}
	if got := NormalizeWeights(Weights{-1, -2, 0, -3}); got != d {
		t.Fatalf("NormalizeWeights(negative) = %+v, want default", got)
	}
	// Negative folded to zero then rescaled.
	if got := NormalizeWeights(Weights{Behavior: -1, Interact: 1, Complete: 1, Fresh: 1}); got != (Weights{0, 1.0 / 3, 1.0 / 3, 1.0 / 3}) {
		t.Fatalf("NormalizeWeights(negative behavior) = %+v", got)
	}
}

func TestBehaviorSubScore(t *testing.T) {
	// Full-stay, no bounce, capped conversion, cap volume -> every component
	// is 100 -> behavior 100.
	a := Agg{ViewPV: 10000, ViewUV: 100, AvgStayMs: 300000, BounceCnt: 0, OrderCnt: 5}
	if got := BehaviorSubScore(a); !almostEqual(got, 100) {
		t.Fatalf("BehaviorSubScore(full) = %v, want 100", got)
	}
	// All components zero: 100% bounce (bounce==viewUV), zero stay/conv/volume.
	if got := BehaviorSubScore(Agg{ViewPV: 0, ViewUV: 100, BounceCnt: 100}); !almostEqual(got, 0) {
		t.Fatalf("BehaviorSubScore(zeroed) = %v, want 0", got)
	}
	// Faithful edge: with no UV, the bounce term reads (1 - 0/max(1,0)) = 100,
	// so an empty agg yields 0.25*100 = 25 (v11 behaviorSubScore does the same).
	if got := BehaviorSubScore(Agg{}); !almostEqual(got, 25) {
		t.Fatalf("BehaviorSubScore(empty) = %v, want 25", got)
	}
}

func TestInteractSubScore(t *testing.T) {
	// rating 10 -> 100, all upvotes -> ratio 100, no social -> 65.
	c := Content{Score: 10, Up: 10, Down: 0}
	if got := InteractSubScore(c, Agg{}); !almostEqual(got, 65) {
		t.Fatalf("InteractSubScore(full) = %v, want 65", got)
	}
	// Report penalty: 5 reports * 2 = 10 deducted.
	r := 5.0
	c.CommentReport = &r
	if got := InteractSubScore(c, Agg{}); !almostEqual(got, 55) {
		t.Fatalf("InteractSubScore(reports) = %v, want 55", got)
	}
}

func TestScoreRowColdStart(t *testing.T) {
	// agg nil -> cold start; complete=100, fresh=100 -> total 100 regardless.
	c := Content{Blurb: "b", Tag: "1", Pic: "p", Content: "c", TimeAdd: testNow}
	got := ScoreRow(c, nil, false, DefaultWeights(), 30, testNow)
	if got.IsColdStart != 1 || got.ScoreBehavior != 0 || got.ScoreInteract != 0 {
		t.Fatalf("ScoreRow(cold) = %+v, want cold-start zeroed", got)
	}
	if !almostEqual(got.ScoreTotal, 100) {
		t.Fatalf("ScoreRow(cold) total = %v, want 100", got.ScoreTotal)
	}

	// agg with view_pv <= 0 is also cold.
	got2 := ScoreRow(c, &Agg{ViewPV: 0}, false, DefaultWeights(), 30, testNow)
	if got2.IsColdStart != 1 {
		t.Fatalf("ScoreRow(view_pv=0) IsColdStart = %d, want 1", got2.IsColdStart)
	}

	// Cold start renormalizes over complete+fresh: complete=50, fresh=100.
	c2 := Content{Blurb: "b", Content: "c", TimeAdd: testNow} // 2/4 = 50
	got3 := ScoreRow(c2, nil, false, DefaultWeights(), 30, testNow)
	// wComplete=0.20/0.35, wFresh=0.15/0.35 -> 4/7*50 + 3/7*100 = 500/7.
	if !almostEqual(got3.ScoreTotal, 500.0/7) {
		t.Fatalf("ScoreRow(cold renormalized) total = %v, want %v", got3.ScoreTotal, 500.0/7)
	}
}

func TestScoreRowNonCold(t *testing.T) {
	c := Content{Blurb: "b", Tag: "1", Pic: "p", Content: "c", Score: 10, Up: 10, Down: 0, TimeAdd: testNow}
	agg := &Agg{ViewPV: 10000, ViewUV: 100, AvgStayMs: 300000, BounceCnt: 0, OrderCnt: 5}
	got := ScoreRow(c, agg, false, DefaultWeights(), 30, testNow)

	if got.IsColdStart != 0 {
		t.Fatalf("IsColdStart = %d, want 0", got.IsColdStart)
	}
	if !almostEqual(got.ScoreBehavior, 100) {
		t.Fatalf("ScoreBehavior = %v, want 100", got.ScoreBehavior)
	}
	if !almostEqual(got.ScoreInteract, 65) {
		t.Fatalf("ScoreInteract = %v, want 65", got.ScoreInteract)
	}
	if !almostEqual(got.ScoreComplete, 100) {
		t.Fatalf("ScoreComplete = %v, want 100", got.ScoreComplete)
	}
	if !almostEqual(got.ScoreFresh, 100) {
		t.Fatalf("ScoreFresh = %v, want 100", got.ScoreFresh)
	}
	// 0.35*100 + 0.30*65 + 0.20*100 + 0.15*100 = 89.5.
	if !almostEqual(got.ScoreTotal, 89.5) {
		t.Fatalf("ScoreTotal = %v, want 89.5", got.ScoreTotal)
	}
}

func TestClamp(t *testing.T) {
	if got := clamp(math.NaN()); !almostEqual(got, 0) {
		t.Fatalf("clamp(NaN) = %v, want 0", got)
	}
	if got := clamp(-1); !almostEqual(got, 0) {
		t.Fatalf("clamp(-1) = %v, want 0", got)
	}
	if got := clamp(150); !almostEqual(got, 100) {
		t.Fatalf("clamp(150) = %v, want 100", got)
	}
	if got := clamp(42.5); !almostEqual(got, 42.5) {
		t.Fatalf("clamp(42.5) = %v, want 42.5", got)
	}
}
