// Package t07 is the wave6 cross-package (跨包) verification of the
// read-only module server/integration/vodaccess (D02 版权及播放门闸优先级).
//
// wave5 built the vodaccess slice with its own same-package tests. This package
// lives in a different directory and treats vodaccess as a black box: it wires
// the already-implemented copyright (gate priority + lock rule) and sources
// (normalized play/download line model) packages through vodaccess.Present with
// real calls, and asserts the cross-module contract — that Present delegates the
// page-gate verdict to copyright.PlayPageGate/DownPageGate, that its address
// blanking stays consistent with copyright.CopyrightLocks plus the full-block
// facts, and that access_restricted is exactly the two full blocks.
//
// All data is synthetic; no database, cache, network or external service is
// touched. No implementation is fabricated: every dependency (vodaccess,
// copyright, sources) is a real, already-built package.
package t07

import (
	"encoding/json"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/integration/vodaccess"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/copyright"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/sources"
)

// TestD02 is the domain-02 cross-package entry (v11 G.5 密码/版权门禁). The
// subtests are the wave6 cross-module verification of vodaccess, distinct from
// the same-package tests in server/integration/vodaccess.
func TestD02(t *testing.T) {
	t.Run("G05", func(t *testing.T) {
		t.Run("w6_gate_delegation_play", testW6GateDelegationPlay)
		t.Run("w6_gate_delegation_down", testW6GateDelegationDown)
		t.Run("w6_combined_dimensions", testW6CombinedDimensions)
		t.Run("w6_sources_normalize_roundtrip", testW6SourcesNormalizeRoundtrip)
	})
}

// fullPlayBlock / fullDownBlock are the test oracle for the v11 present()
// "full block" facts: the play full block is the group/points/mpt block plus
// the two play passwords; the down full block is the block plus the down
// password. These are the documented contract in vodaccess.Present and are
// re-derived here (not read from vodaccess) so a drift in either side fails.
func fullPlayBlock(in copyright.PlayInput) bool {
	return in.Blocked || in.DetailPasswordLocked || in.PlayPasswordLocked
}

func fullDownBlock(in copyright.DownInput) bool {
	return in.Blocked || in.DownPasswordLocked
}

// wantPlayBlank / wantDownBlank are the blanking oracle: a dimension's
// addresses are cleared exactly when it is fully blocked or copyright-locked
// (v11 present()). CopyrightLocks is a real imported call, so this also pins
// vodaccess's blanking to the copyright package's lock rule.
func wantPlayBlank(in copyright.PlayInput) bool {
	return fullPlayBlock(in) || copyright.CopyrightLocks(in.Copyrighted, in.CopyrightStatus, copyright.DimensionPlay)
}

func wantDownBlank(in copyright.DownInput) bool {
	return fullDownBlock(in) || copyright.CopyrightLocks(in.Copyrighted, in.CopyrightStatus, copyright.DimensionDown)
}

// singlePlaySource / singleDownSource are one-line synthetic fixtures.
func singlePlaySource() []sources.Source {
	return []sources.Source{{
		SID:    1,
		Flag:   "ff",
		Server: "srv1",
		Note:   "高清",
		URLs:   []sources.URL{{NID: 1, Name: "第1集", URL: "https://cdn.example/1.m3u8"}},
	}}
}

func singleDownSource() []sources.Source {
	return []sources.Source{{
		SID:    1,
		Flag:   "dd",
		Server: "dl1",
		URLs:   []sources.URL{{NID: 1, Name: "第1集", URL: "https://dl.example/1.zip"}},
	}}
}

func allBlank(s []sources.Source) bool {
	for i := range s {
		for j := range s[i].URLs {
			if s[i].URLs[j].URL != "" {
				return false
			}
		}
	}
	return true
}

// checkPlayDimension runs the cross-module oracle for one play-input case.
func checkPlayDimension(t *testing.T, in copyright.PlayInput) {
	t.Helper()
	got := vodaccess.Present(singlePlaySource(), singleDownSource(), in, copyright.DownInput{})

	if want := copyright.PlayPageGate(in); got.PlayGate != want {
		t.Errorf("Present.PlayGate = %+v, want copyright.PlayPageGate = %+v", got.PlayGate, want)
	}
	if want := copyright.DownPageGate(copyright.DownInput{}); got.DownGate != want {
		t.Errorf("Present.DownGate = %+v, want copyright.DownPageGate(empty) = %+v", got.DownGate, want)
	}
	if got.AccessRestricted != fullPlayBlock(in) {
		t.Errorf("AccessRestricted = %v, want %v (fullPlayBlock)", got.AccessRestricted, fullPlayBlock(in))
	}
	if allBlank(got.PlaySources) != wantPlayBlank(in) {
		t.Errorf("play blanked = %v, want %v", allBlank(got.PlaySources), wantPlayBlank(in))
	}
	if allBlank(got.DownSources) {
		t.Errorf("down dimension must stay intact when DownInput is empty")
	}
}

// checkDownDimension runs the cross-module oracle for one down-input case.
func checkDownDimension(t *testing.T, in copyright.DownInput) {
	t.Helper()
	got := vodaccess.Present(singlePlaySource(), singleDownSource(), copyright.PlayInput{}, in)

	if want := copyright.PlayPageGate(copyright.PlayInput{}); got.PlayGate != want {
		t.Errorf("Present.PlayGate = %+v, want copyright.PlayPageGate(empty) = %+v", got.PlayGate, want)
	}
	if want := copyright.DownPageGate(in); got.DownGate != want {
		t.Errorf("Present.DownGate = %+v, want copyright.DownPageGate = %+v", got.DownGate, want)
	}
	if got.AccessRestricted != fullDownBlock(in) {
		t.Errorf("AccessRestricted = %v, want %v (fullDownBlock)", got.AccessRestricted, fullDownBlock(in))
	}
	if allBlank(got.DownSources) != wantDownBlank(in) {
		t.Errorf("down blanked = %v, want %v", allBlank(got.DownSources), wantDownBlank(in))
	}
	if allBlank(got.PlaySources) {
		t.Errorf("play dimension must stay intact when PlayInput is empty")
	}
}

func testW6GateDelegationPlay(t *testing.T) {
	cases := []struct {
		name string
		in   copyright.PlayInput
	}{
		{name: "ok", in: copyright.PlayInput{}},
		{name: "copyright_status1_closed", in: copyright.PlayInput{Copyrighted: true, CopyrightStatus: copyright.StatusBlank}},
		{name: "copyright_status4_embed", in: copyright.PlayInput{Copyrighted: true, CopyrightStatus: copyright.StatusPlayer}},
		{name: "copyright_status2_no_lock", in: copyright.PlayInput{Copyrighted: true, CopyrightStatus: copyright.StatusDetail}},
		{name: "copyright_status3_no_lock", in: copyright.PlayInput{Copyrighted: true, CopyrightStatus: copyright.StatusPlay}},
		{name: "copyright_status0_no_lock", in: copyright.PlayInput{Copyrighted: true, CopyrightStatus: copyright.StatusOff}},
		{name: "non_copyright_no_lock", in: copyright.PlayInput{Copyrighted: false, CopyrightStatus: copyright.StatusBlank}},
		{name: "group_blocked", in: copyright.PlayInput{Blocked: true}},
		{name: "mpt_blocked", in: copyright.PlayInput{Blocked: true, PlayAllowedByGroup: true}},
		{name: "view_points", in: copyright.PlayInput{Blocked: true, PlayAllowedByGroup: true, ViewPointsStillLocked: true, ViewPointsPrice: 12}},
		{name: "play_points", in: copyright.PlayInput{Blocked: true, PlayAllowedByGroup: true, PlayPointsStillLocked: true, PlayPointsPrice: 7}},
		{name: "points_exempt_mpt", in: copyright.PlayInput{Blocked: true, PlayAllowedByGroup: true, PointsExempt: true, ViewPointsStillLocked: true, PlayPointsStillLocked: true}},
		{name: "trysee_counts_as_group_allow", in: copyright.PlayInput{Blocked: true, PlayTrysee: true}},
		{name: "episode_locked_not_full_block", in: copyright.PlayInput{EpisodeLocked: true, EpisodePointsPrice: 5}},
		{name: "detail_password", in: copyright.PlayInput{DetailPasswordLocked: true}},
		{name: "play_password", in: copyright.PlayInput{PlayPasswordLocked: true}},
		{name: "trysee_embed", in: copyright.PlayInput{PlayTrysee: true, TryseeMinutes: 6}},
		{name: "copyright_over_blocked_and_password", in: copyright.PlayInput{Copyrighted: true, CopyrightStatus: copyright.StatusBlank, Blocked: true, DetailPasswordLocked: true, PlayPasswordLocked: true}},
		{name: "blocked_over_password", in: copyright.PlayInput{Blocked: true, PlayAllowedByGroup: true, PlayPasswordLocked: true}},
		{name: "episode_over_password", in: copyright.PlayInput{EpisodeLocked: true, EpisodePointsPrice: 5, DetailPasswordLocked: true, PlayPasswordLocked: true}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			checkPlayDimension(t, tc.in)
		})
	}
}

func testW6GateDelegationDown(t *testing.T) {
	cases := []struct {
		name string
		in   copyright.DownInput
	}{
		{name: "ok", in: copyright.DownInput{}},
		{name: "copyright_status1_closed", in: copyright.DownInput{Copyrighted: true, CopyrightStatus: copyright.StatusBlank}},
		{name: "copyright_status4_no_lock", in: copyright.DownInput{Copyrighted: true, CopyrightStatus: copyright.StatusPlayer}},
		{name: "copyright_status2_no_lock", in: copyright.DownInput{Copyrighted: true, CopyrightStatus: copyright.StatusDetail}},
		{name: "group_blocked_code1001", in: copyright.DownInput{Blocked: true}},
		{name: "down_points", in: copyright.DownInput{Blocked: true, DownAllowedByGroup: true, DownPointsStillLocked: true, DownPointsPrice: 9}},
		{name: "view_points", in: copyright.DownInput{Blocked: true, DownAllowedByGroup: true, ViewPointsStillLocked: true, ViewPointsPrice: 4}},
		{name: "detail_password_locked_code1001", in: copyright.DownInput{Blocked: true, DownAllowedByGroup: true, DetailPasswordLocked: true}},
		{name: "mpt_code1001", in: copyright.DownInput{Blocked: true, DownAllowedByGroup: true}},
		{name: "down_password_embed", in: copyright.DownInput{DownPasswordLocked: true}},
		{name: "copyright_over_blocked", in: copyright.DownInput{Copyrighted: true, CopyrightStatus: copyright.StatusBlank, Blocked: true, DownPasswordLocked: true}},
		{name: "blocked_over_down_password", in: copyright.DownInput{Blocked: true, DownAllowedByGroup: true, DownPasswordLocked: true}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			checkDownDimension(t, tc.in)
		})
	}
}

// testW6CombinedDimensions verifies the two dimensions are independent: the
// play and down blanking and access_restricted never leak across dimensions.
func testW6CombinedDimensions(t *testing.T) {
	t.Run("play_blocked_down_ok", func(t *testing.T) {
		got := vodaccess.Present(
			singlePlaySource(), singleDownSource(),
			copyright.PlayInput{Blocked: true},
			copyright.DownInput{},
		)
		if !allBlank(got.PlaySources) {
			t.Errorf("play must be blanked")
		}
		if allBlank(got.DownSources) {
			t.Errorf("down must stay intact")
		}
		if !got.AccessRestricted {
			t.Errorf("AccessRestricted = false, want true (play blocked)")
		}
	})

	t.Run("play_ok_down_copyright_only", func(t *testing.T) {
		got := vodaccess.Present(
			singlePlaySource(), singleDownSource(),
			copyright.PlayInput{},
			copyright.DownInput{Copyrighted: true, CopyrightStatus: copyright.StatusBlank},
		)
		if allBlank(got.PlaySources) {
			t.Errorf("play must stay intact")
		}
		if !allBlank(got.DownSources) {
			t.Errorf("down must be blanked (copyright status 1)")
		}
		// v11: copyright-only blanking does not set access_restricted.
		if got.AccessRestricted {
			t.Errorf("AccessRestricted = true, want false (copyright-only down blanking)")
		}
	})

	t.Run("both_blocked", func(t *testing.T) {
		got := vodaccess.Present(
			singlePlaySource(), singleDownSource(),
			copyright.PlayInput{Blocked: true},
			copyright.DownInput{Blocked: true},
		)
		if !allBlank(got.PlaySources) || !allBlank(got.DownSources) {
			t.Errorf("both dimensions must be blanked")
		}
		if !got.AccessRestricted {
			t.Errorf("AccessRestricted = false, want true (both blocked)")
		}
	})
}

// testW6SourcesNormalizeRoundtrip is the genuine cross-module wiring test: it
// produces the source lists through sources.NormalizeSourceList (real call,
// gap-preserving sid/nid allocation), then feeds them through vodaccess.Present
// and asserts the blanked copy preserves the normalized shape and does not
// mutate the caller's lists.
func testW6SourcesNormalizeRoundtrip(t *testing.T) {
	playRaw := `[
		{"sid":1,"flag":"line-a","server":"srv1","note":"高清","urls":[
			{"nid":1,"name":"第1集","url":"https://cdn.example/1.m3u8"},
			{"nid":2,"name":"第2集","url":"https://cdn.example/2.m3u8"},
			{"nid":4,"name":"第4集","url":"https://cdn.example/4.m3u8"}]},
		{"sid":3,"flag":"line-c","server":"srv2","urls":[
			{"nid":1,"name":"第1集","url":"https://cdn.example/c1.m3u8"}]}
	]`
	downRaw := `[
		{"sid":1,"flag":"dl","server":"dl1","urls":[
			{"nid":1,"name":"第1集","url":"https://dl.example/1.zip"}]}
	]`

	play, err := sources.NormalizeSourceList(json.RawMessage(playRaw), sources.PlayURLSchemes)
	if err != nil {
		t.Fatalf("NormalizeSourceList(play) = %v, want nil", err)
	}
	down, err := sources.NormalizeSourceList(json.RawMessage(downRaw), sources.DownURLSchemes)
	if err != nil {
		t.Fatalf("NormalizeSourceList(down) = %v, want nil", err)
	}

	playOrig := cloneSources(play)
	downOrig := cloneSources(down)

	got := vodaccess.Present(play, down, copyright.PlayInput{Blocked: true}, copyright.DownInput{})

	// Input lists untouched (vodaccess blanks a copy, never the raw cache).
	if !equalSources(play, playOrig) {
		t.Errorf("Present mutated the normalized play input")
	}
	if !equalSources(down, downOrig) {
		t.Errorf("Present mutated the normalized down input")
	}

	// Play blanked but structurally identical: same gap-preserving sid/nid and
	// metadata, only the URL string cleared.
	if len(got.PlaySources) != len(playOrig) {
		t.Fatalf("blanked source count = %d, want %d", len(got.PlaySources), len(playOrig))
	}
	for i := range got.PlaySources {
		g, o := got.PlaySources[i], playOrig[i]
		if g.SID != o.SID || g.Flag != o.Flag || g.Server != o.Server || g.Note != o.Note {
			t.Errorf("blanked source[%d] metadata drifted: %+v vs %+v", i, g, o)
		}
		if len(g.URLs) != len(o.URLs) {
			t.Fatalf("blanked source[%d] url count = %d, want %d", i, len(g.URLs), len(o.URLs))
		}
		for j := range g.URLs {
			if g.URLs[j].URL != "" {
				t.Errorf("blanked url[%d][%d] = %q, want empty", i, j, g.URLs[j].URL)
			}
			if g.URLs[j].NID != o.URLs[j].NID || g.URLs[j].Name != o.URLs[j].Name {
				t.Errorf("blanked url[%d][%d] metadata drifted: %+v vs %+v", i, j, g.URLs[j], o.URLs[j])
			}
		}
	}

	// Down intact (DownInput empty).
	if !equalSources(got.DownSources, downOrig) {
		t.Errorf("down output drifted from the normalized input: %+v vs %+v", got.DownSources, downOrig)
	}
}

// cloneSources / equalSources are local deep-copy and equality helpers for the
// roundtrip assertions (the sources.Source model is a value type with a URL
// slice, so plain copy/reflect is not enough).
func cloneSources(s []sources.Source) []sources.Source {
	out := make([]sources.Source, len(s))
	for i := range s {
		out[i] = s[i]
		out[i].URLs = append([]sources.URL(nil), s[i].URLs...)
	}
	return out
}

func equalSources(a, b []sources.Source) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].SID != b[i].SID || a[i].Flag != b[i].Flag || a[i].Server != b[i].Server || a[i].Note != b[i].Note || len(a[i].URLs) != len(b[i].URLs) {
			return false
		}
		for j := range a[i].URLs {
			if a[i].URLs[j] != b[i].URLs[j] {
				return false
			}
		}
	}
	return true
}
