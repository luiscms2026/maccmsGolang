// Package vodaccess_test provides the D02 「版权及播放门闸优先级」 integration
// (联调) tests: they wire the already-implemented copyright gate priority and
// the sources model through vodaccess.Present with real calls, and assert the
// v11 present() address clearing stays consistent with the gate verdict.
//
// All data is synthetic; no database, cache, network or external service is
// touched. The member/points/password facts are injected as pre-resolved
// booleans exactly as the still-unbuilt 08 member / 18 points / password
// services will provide them (see package doc 待联调).
package vodaccess_test

import (
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/integration/vodaccess"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/copyright"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/sources"
)

// TestD02 is the domain-02 integration entry (v11 G.5 密码/版权门禁), wired at
// the service level. The HTTP acceptance (`go test -run '^TestD02$'`) still
// needs the SSR/DB/Valkey stack; these subtests cover the access-control
// orchestration behind that route.
func TestD02(t *testing.T) {
	t.Run("G05", func(t *testing.T) {
		t.Run("copyright_status1_closes_both", testD02G05CopyrightStatus1)
		t.Run("copyright_status4_embeds_play_down_free", testD02G05CopyrightStatus4)
		t.Run("copyright_wins_over_blocked_and_password", testD02G05CopyrightPriority)
		t.Run("detail_password_embeds_and_blanks", testD02G05DetailPassword)
		t.Run("play_password_embeds_and_blanks", testD02G05PlayPassword)
		t.Run("trysee_embeds_but_does_not_blank", testD02G05Trysee)
		t.Run("group_blocked_locks_and_blanks", testD02G05GroupBlocked)
		t.Run("down_detail_password_locks_and_blanks", testD02G05DownDetailPassword)
		t.Run("down_password_embeds_and_blanks", testD02G05DownPassword)
		t.Run("ok_leaves_intact", testD02G05OK)
		t.Run("blanking_preserves_shape_no_mutation", testD02G05BlankingShape)
	})
}

// playFixtures returns two play sources with two episodes each, whose URL
// strings double as markers so tests can assert blanking and non-mutation.
func playFixtures() []sources.Source {
	return []sources.Source{
		{SID: 1, Flag: "ff", Server: "srv1", Note: "高清", URLs: []sources.URL{
			{NID: 1, Name: "第1集", URL: "https://cdn.example/1.m3u8"},
			{NID: 2, Name: "第2集", URL: "https://cdn.example/2.m3u8"},
		}},
		{SID: 2, Flag: "bb", Server: "srv2", Note: "备用", URLs: []sources.URL{
			{NID: 1, Name: "第1集", URL: "https://cdn.example/b1.mp4"},
		}},
	}
}

func downFixtures() []sources.Source {
	return []sources.Source{
		{SID: 1, Flag: "dd", Server: "dl1", Note: "", URLs: []sources.URL{
			{NID: 1, Name: "第1集", URL: "https://dl.example/1.zip"},
		}},
	}
}

// firstURL returns the URL of the first episode of the first source, or "".
func firstURL(s []sources.Source) string {
	if len(s) == 0 || len(s[0].URLs) == 0 {
		return ""
	}
	return s[0].URLs[0].URL
}

// allBlank reports whether every episode URL across the sources is "".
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

// deepCopySources clones a source list so tests can assert Present does not
// mutate its inputs.
func deepCopySources(s []sources.Source) []sources.Source {
	out := make([]sources.Source, len(s))
	copy(out, s)
	for i := range out {
		urls := make([]sources.URL, len(out[i].URLs))
		copy(urls, out[i].URLs)
		out[i].URLs = urls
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

func testD02G05CopyrightStatus1(t *testing.T) {
	play, down := playFixtures(), downFixtures()
	playOrig, downOrig := deepCopySources(play), deepCopySources(down)

	got := vodaccess.Present(play, down,
		copyright.PlayInput{Copyrighted: true, CopyrightStatus: copyright.StatusBlank},
		copyright.DownInput{Copyrighted: true, CopyrightStatus: copyright.StatusBlank},
	)

	// Copyright priority: both dimensions report closed, addresses blanked.
	want := copyright.Gate{State: copyright.StateClosed, Reason: copyright.ReasonCopyright, Code: copyright.CodeOK}
	if got.PlayGate != want {
		t.Errorf("PlayGate = %+v, want %+v", got.PlayGate, want)
	}
	if got.DownGate != want {
		t.Errorf("DownGate = %+v, want %+v", got.DownGate, want)
	}
	if !allBlank(got.PlaySources) {
		t.Errorf("play sources should be blanked, got %+v", got.PlaySources)
	}
	if !allBlank(got.DownSources) {
		t.Errorf("down sources should be blanked, got %+v", got.DownSources)
	}
	// v11: copyright blanking alone does not set access_restricted.
	if got.AccessRestricted {
		t.Errorf("AccessRestricted = true, want false (copyright-only blanking)")
	}
	// Present must not mutate its inputs (blanked copy is returned, not the raw list).
	if !equalSources(play, playOrig) || !equalSources(down, downOrig) {
		t.Errorf("Present mutated its input source lists")
	}
}

func testD02G05CopyrightStatus4(t *testing.T) {
	play, down := playFixtures(), downFixtures()

	got := vodaccess.Present(play, down,
		copyright.PlayInput{Copyrighted: true, CopyrightStatus: copyright.StatusPlayer},
		copyright.DownInput{Copyrighted: true, CopyrightStatus: copyright.StatusPlayer},
	)

	// status 4: play renders the standalone player notice (embed); down is not
	// copyright-locked at status 4.
	wantPlay := copyright.Gate{State: copyright.StateEmbed, Reason: copyright.ReasonCopyright, Code: copyright.CodeOK}
	if got.PlayGate != wantPlay {
		t.Errorf("PlayGate = %+v, want %+v", got.PlayGate, wantPlay)
	}
	if !allBlank(got.PlaySources) {
		t.Errorf("play sources should be blanked under status 4")
	}
	if got.DownGate.State != copyright.StateOK {
		t.Errorf("DownGate = %+v, want ok (status 4 does not lock down)", got.DownGate)
	}
	if allBlank(got.DownSources) {
		t.Errorf("down sources must stay intact under status 4")
	}
	if firstURL(got.DownSources) == "" {
		t.Errorf("down address should be preserved, got blanked")
	}
}

func testD02G05CopyrightPriority(t *testing.T) {
	play, down := playFixtures(), downFixtures()

	got := vodaccess.Present(play, down,
		copyright.PlayInput{
			Copyrighted:          true,
			CopyrightStatus:      copyright.StatusBlank,
			Blocked:              true, // group/points/mpt also block
			DetailPasswordLocked: true,
			PlayPasswordLocked:   true,
		},
		copyright.DownInput{
			Copyrighted:        true,
			CopyrightStatus:    copyright.StatusBlank,
			Blocked:            true,
			DownPasswordLocked: true,
		},
	)

	// Copyright outranks the group/points/password block in both gates.
	if got.PlayGate.Reason != copyright.ReasonCopyright || got.PlayGate.State != copyright.StateClosed {
		t.Errorf("PlayGate = %+v, want closed/copyright (priority over blocked)", got.PlayGate)
	}
	if got.DownGate.Reason != copyright.ReasonCopyright || got.DownGate.State != copyright.StateClosed {
		t.Errorf("DownGate = %+v, want closed/copyright (priority over blocked)", got.DownGate)
	}
	if !allBlank(got.PlaySources) || !allBlank(got.DownSources) {
		t.Errorf("both dimensions must be blanked")
	}
	// The underlying block is still present, so access_restricted is true.
	if !got.AccessRestricted {
		t.Errorf("AccessRestricted = false, want true (blocked facts present)")
	}
}

func testD02G05DetailPassword(t *testing.T) {
	play := playFixtures()

	got := vodaccess.Present(play, nil,
		copyright.PlayInput{DetailPasswordLocked: true},
		copyright.DownInput{},
	)

	want := copyright.Gate{State: copyright.StateEmbed, Reason: copyright.ReasonDetailPassword, Code: copyright.CodeOK}
	if got.PlayGate != want {
		t.Errorf("PlayGate = %+v, want %+v", got.PlayGate, want)
	}
	// The present() full block includes the detail password, so the address is
	// blanked even though the gate renders an embed (password form).
	if !allBlank(got.PlaySources) {
		t.Errorf("play sources should be blanked under detail password")
	}
	if !got.AccessRestricted {
		t.Errorf("AccessRestricted = false, want true (password lock)")
	}
}

func testD02G05PlayPassword(t *testing.T) {
	play := playFixtures()

	got := vodaccess.Present(play, nil,
		copyright.PlayInput{PlayPasswordLocked: true},
		copyright.DownInput{},
	)

	want := copyright.Gate{State: copyright.StateEmbed, Reason: copyright.ReasonPlayPassword, Code: copyright.CodeOK}
	if got.PlayGate != want {
		t.Errorf("PlayGate = %+v, want %+v", got.PlayGate, want)
	}
	if !allBlank(got.PlaySources) {
		t.Errorf("play sources should be blanked under play password")
	}
	if !got.AccessRestricted {
		t.Errorf("AccessRestricted = false, want true (play password lock)")
	}
}

func testD02G05Trysee(t *testing.T) {
	play := playFixtures()

	got := vodaccess.Present(play, nil,
		copyright.PlayInput{PlayTrysee: true, TryseeMinutes: 6},
		copyright.DownInput{},
	)

	want := copyright.Gate{State: copyright.StateEmbed, Reason: copyright.ReasonTrysee, Code: copyright.CodeTrysee, Trysee: 6}
	if got.PlayGate != want {
		t.Errorf("PlayGate = %+v, want %+v", got.PlayGate, want)
	}
	// v11: trysee bypasses the group block, so the full play block is false and
	// the address stays present — the standalone player handles the cut-off.
	if allBlank(got.PlaySources) {
		t.Errorf("trysee must not blank the address")
	}
	if got.AccessRestricted {
		t.Errorf("AccessRestricted = true, want false (trysee is not a block)")
	}
}

func testD02G05GroupBlocked(t *testing.T) {
	play := playFixtures()

	got := vodaccess.Present(play, nil,
		copyright.PlayInput{Blocked: true}, // PlayAllowedByGroup=false → group
		copyright.DownInput{},
	)

	want := copyright.Gate{State: copyright.StateLocked, Reason: copyright.ReasonGroup, Code: copyright.CodePlayNoPopedom}
	if got.PlayGate != want {
		t.Errorf("PlayGate = %+v, want %+v", got.PlayGate, want)
	}
	if !allBlank(got.PlaySources) {
		t.Errorf("play sources should be blanked under group block")
	}
	if !got.AccessRestricted {
		t.Errorf("AccessRestricted = false, want true (group block)")
	}
}

// testD02G05DownDetailPassword locks in the v11 down/detail-password asymmetry
// at the Present clearing level: unlike the play page (where the detail
// password renders an embed form), the download page is fully blocked by the
// detail password — isDownBlocked() includes `_pwd_set` unconditionally, and
// lockedGate() maps it to reason detail_password with the down no-popedom code
// 1001. The address is therefore blanked and access_restricted set, exactly as
// the copyright package's gate test covers only the gate verdict (not the
// clearing this slice owns).
func testD02G05DownDetailPassword(t *testing.T) {
	down := downFixtures()

	got := vodaccess.Present(nil, down,
		copyright.PlayInput{},
		copyright.DownInput{Blocked: true, DownAllowedByGroup: true, DetailPasswordLocked: true},
	)

	// Down detail password is a locked gate with code 1001, not an embed form.
	want := copyright.Gate{State: copyright.StateLocked, Reason: copyright.ReasonDetailPassword, Code: copyright.CodeDownNoPopedom}
	if got.DownGate != want {
		t.Errorf("DownGate = %+v, want %+v", got.DownGate, want)
	}
	if !allBlank(got.DownSources) {
		t.Errorf("down sources should be blanked under detail password")
	}
	if !got.AccessRestricted {
		t.Errorf("AccessRestricted = false, want true (down detail password lock)")
	}
}

func testD02G05DownPassword(t *testing.T) {
	down := downFixtures()

	got := vodaccess.Present(nil, down,
		copyright.PlayInput{},
		copyright.DownInput{DownPasswordLocked: true},
	)

	want := copyright.Gate{State: copyright.StateEmbed, Reason: copyright.ReasonDownPassword, Code: copyright.CodeOK}
	if got.DownGate != want {
		t.Errorf("DownGate = %+v, want %+v", got.DownGate, want)
	}
	if !allBlank(got.DownSources) {
		t.Errorf("down sources should be blanked under down password")
	}
	if !got.AccessRestricted {
		t.Errorf("AccessRestricted = false, want true (down password lock)")
	}
}

func testD02G05OK(t *testing.T) {
	play, down := playFixtures(), downFixtures()

	got := vodaccess.Present(play, down, copyright.PlayInput{}, copyright.DownInput{})

	if got.PlayGate.State != copyright.StateOK || got.DownGate.State != copyright.StateOK {
		t.Errorf("gates = %+v / %+v, want ok/ok", got.PlayGate, got.DownGate)
	}
	if got.AccessRestricted {
		t.Errorf("AccessRestricted = true, want false")
	}
	if allBlank(got.PlaySources) || allBlank(got.DownSources) {
		t.Errorf("sources must stay intact for an ok gate")
	}
	if firstURL(got.PlaySources) == "" || firstURL(got.DownSources) == "" {
		t.Errorf("addresses must be preserved for an ok gate")
	}
}

// testD02G05BlankingShape asserts blankSourceURLs semantics: only the URL
// string is cleared; sid/flag/server/note/nid/name are preserved and the
// caller's slice is left untouched.
func testD02G05BlankingShape(t *testing.T) {
	play := playFixtures()
	orig := deepCopySources(play)

	got := vodaccess.Present(play, nil,
		copyright.PlayInput{Blocked: true},
		copyright.DownInput{},
	)

	// Input untouched.
	if !equalSources(play, orig) {
		t.Errorf("Present mutated its input slice")
	}
	// Output blanked but structurally identical: same sids, flags, nids, names.
	if len(got.PlaySources) != len(orig) {
		t.Fatalf("blanked source count = %d, want %d", len(got.PlaySources), len(orig))
	}
	for i := range got.PlaySources {
		g, o := got.PlaySources[i], orig[i]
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
}
