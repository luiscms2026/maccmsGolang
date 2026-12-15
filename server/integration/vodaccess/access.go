// Package vodaccess is the D02 「版权及播放门闸优先级」 integration slice for
// the vod play/download page access control. It composes two already-implemented
// service slices with real calls, adding only the v11 present() address-clearing
// glue that no other package owns:
//
//   - service/vod/copyright: the page-gate priority (PlayPageGate/DownPageGate)
//     and the copyright lock rule (CopyrightLocks);
//   - service/vod/sources: the normalized play/download source + episode model.
//
// It mirrors v11 VodPublicService::present / webPlayPage / webDownPage
// (app/common/service/VodPublicService.php:366–566, 1371–1480): the page gate
// verdict and the address clearing are two views of the same resolved access
// facts and must not drift. No gate or lock rule is re-modeled here.
//
// 待联调 (pending wiring):
//
//   - The member/points/password facts feeding PlayInput/DownInput are resolved
//     upstream (08 member / 18 points / password services) and injected here as
//     booleans — this slice does not call those services (they are not built
//     yet) and does not re-model their rules.
//   - The episode selection (v11 episodePage: sid/nid lookup with missing
//     fallback) and the HTTP page rendering are out of scope for this slice.
package vodaccess

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/copyright"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/sources"
)

// Presented is the access-cleared output of Present: the source lists with the
// restricted dimension's episode addresses cleared to "", the access_restricted
// flag, and the play/download page-gate verdicts.
type Presented struct {
	PlaySources      []sources.Source
	DownSources      []sources.Source
	AccessRestricted bool
	PlayGate         copyright.Gate
	DownGate         copyright.Gate
}

// Present composes the copyright gate priority with the v11 present() address
// clearing over the sources model.
//
// playIn/downIn carry the already-resolved access facts for the play and
// download dimensions. Their Copyrighted/CopyrightStatus fields are the single
// source of truth here (v11's one $cached entry); callers must pass consistent
// values.
//
// Semantics (v11 VodPublicService::present):
//
//   - a dimension's addresses are blanked when it is fully blocked
//     (member/points/mpt/password — the full isPlayBlocked/isDownBlocked,
//     which includes the passwords the gate orders into its own embed branch)
//     or copyright-locked (copyrightLocks);
//   - access_restricted is the two full blocks only — copyright blanking alone
//     does not set it (v11 does not fold copyrightLocks into access_restricted).
func Present(play, down []sources.Source, playIn copyright.PlayInput, downIn copyright.DownInput) Presented {
	// Full blocks: the present() variant of isPlayBlocked/isDownBlocked does not
	// ignore the passwords (the gate's Blocked does). Reconstruct the full block
	// from the gate inputs so the two views cannot drift.
	playBlocked := playIn.Blocked || playIn.DetailPasswordLocked || playIn.PlayPasswordLocked
	downBlocked := downIn.Blocked || downIn.DownPasswordLocked

	blankPlay := playBlocked || copyright.CopyrightLocks(playIn.Copyrighted, playIn.CopyrightStatus, copyright.DimensionPlay)
	blankDown := downBlocked || copyright.CopyrightLocks(downIn.Copyrighted, downIn.CopyrightStatus, copyright.DimensionDown)

	out := Presented{
		PlayGate:         copyright.PlayPageGate(playIn),
		DownGate:         copyright.DownPageGate(downIn),
		AccessRestricted: playBlocked || downBlocked,
	}
	if blankPlay {
		out.PlaySources = blankSourceURLs(play)
	} else {
		out.PlaySources = play
	}
	if blankDown {
		out.DownSources = blankSourceURLs(down)
	} else {
		out.DownSources = down
	}
	return out
}

// blankSourceURLs mirrors v11 blankSourceUrls: returns a copy of src with every
// episode URL cleared to "" while preserving sid/flag/server/note/nid/name.
// The input slice is not mutated (v11 blankSourceUrls operates on a fresh
// copy-on-write array; the cached raw sources stay intact).
func blankSourceURLs(src []sources.Source) []sources.Source {
	out := make([]sources.Source, len(src))
	copy(out, src)
	for i := range out {
		urls := make([]sources.URL, len(out[i].URLs))
		copy(urls, out[i].URLs)
		for j := range urls {
			urls[j].URL = ""
		}
		out[i].URLs = urls
	}
	return out
}
