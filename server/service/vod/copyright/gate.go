package copyright

// State is the four-state page gate (v11 VodPublicService PAGE_*).
type State string

// The four page-gate states.
const (
	StateOK     State = "ok"
	StateLocked State = "locked"
	StateEmbed  State = "embed"
	StateClosed State = "closed"
)

// Reason is the v11 gate reason string (pageGate's $reason).
type Reason string

// The gate reasons, in v11 order of appearance.
const (
	ReasonCopyright      Reason = "copyright"
	ReasonGroup          Reason = "group"
	ReasonPoints         Reason = "points"
	ReasonDetailPassword Reason = "detail_password"
	ReasonPlayPassword   Reason = "play_password"
	ReasonDownPassword   Reason = "down_password"
	ReasonTrysee         Reason = "trysee"
	ReasonMPT            Reason = "mpt"
)

// Restricted codes carried by Gate.Code (v10 popedom codes).
const (
	// CodeOK is the default code for ok/embed/closed states (pageGate default).
	CodeOK = 1
	// CodePlayNoPopedom is the play "no popedom" code (会员组 3001), also used
	// for the play mpt branch.
	CodePlayNoPopedom = 3001
	// CodeDownNoPopedom is the down "no popedom" code (1001), also used for the
	// down mpt / detail-password locked branch — the spec's "密码 1001".
	CodeDownNoPopedom = 1001
	// CodeTrysee is the trysee embed code (3002), carrying trysee minutes.
	CodeTrysee = 3002
	// CodePoints is the points locked code (3003), carrying the price.
	CodePoints = 3003
)

// Gate is the page-gate verdict produced by PlayPageGate / DownPageGate.
// Points is the price carried when Code == CodePoints; Trysee is the minute
// cap carried when Reason == ReasonTrysee. Both are 0 otherwise.
type Gate struct {
	State  State
	Reason Reason
	Code   int
	Points int
	Trysee int
}

// PlayInput carries the already-resolved access facts for the play page gate
// (webPlayPage → playPageGate). The member/points/password determinations are
// resolved upstream (08 member / 18 points / password services) and injected
// here; this slice only orders them in v11's priority:
//
//	copyright → blocked (group/points/mpt) → per-episode points →
//	detail password → play password → trysee → ok
type PlayInput struct {
	// Copyrighted is vod.copyright == 1; CopyrightStatus is site.copyright_status.
	Copyrighted     bool
	CopyrightStatus Status

	// Blocked is isPlayBlocked(cached, identity, …, ignoreDetailPwd=true,
	// ignorePlayPwd=true): the group/points/mpt block excluding the two
	// passwords this slice orders separately. 待联调 (08/18).
	Blocked bool

	// PlayAllowedByGroup / PlayTrysee are playGroupState (v11
	// userAccess.isAllowed(…,'play') / trysee). The lockedGate "group" branch is
	// taken only when both are false. 待联调 (08).
	PlayAllowedByGroup bool
	PlayTrysee         bool

	// PointsExempt is userAccess.isPointsExempt. 待联调 (18).
	PointsExempt bool
	// ViewPointsStillLocked is `_points_locked && !isUnlocked(view) &&
	// !vodViewPointsBypassedByPlayUnlock`. 待联调 (18).
	ViewPointsStillLocked bool
	ViewPointsPrice       int
	// PlayPointsStillLocked is `_points_play_locked && !requiresCoordinates(play)
	// && !isUnlocked(play)`. 待联调 (18).
	PlayPointsStillLocked bool
	PlayPointsPrice       int

	// EpisodeLocked is episode.locked: the per-episode points lock for the
	// requested episode (v10 applyVodDownEpisodeLocks). 待联调 (18).
	EpisodeLocked      bool
	EpisodePointsPrice int

	// DetailPasswordLocked is `_pwd_set && !isUnlocked('vod','view')`; 待联调
	// (password service). PlayPasswordLocked is the same for 'play'.
	DetailPasswordLocked bool
	PlayPasswordLocked   bool

	// TryseeMinutes is userAccess.tryseeMinutes(try_see), carried when PlayTrysee
	// reaches the final embed branch. 待联调 (08).
	TryseeMinutes int
}

// DownInput carries the already-resolved access facts for the download page
// gate (webDownPage → downPageGate), ordered by v11's priority:
//
//	copyright → blocked (group/points/mpt/detail-password) → down password → ok
type DownInput struct {
	Copyrighted     bool
	CopyrightStatus Status

	// Blocked is isDownBlocked(cached, identity, true). 待联调 (08/18).
	Blocked bool

	// DownAllowedByGroup is userAccess.isAllowed(…,'down'); the lockedGate
	// "group" branch is taken only when it is false. 待联调 (08).
	DownAllowedByGroup bool

	// PointsExempt / view/down points resolution, same shape as PlayInput. 待联调 (18).
	PointsExempt          bool
	ViewPointsStillLocked bool
	ViewPointsPrice       int
	DownPointsStillLocked bool
	DownPointsPrice       int

	// DetailPasswordLocked is `_pwd_set && !isUnlocked('vod','view')`; the down
	// lockedGate maps it to reason detail_password with code 1001. 待联调.
	DetailPasswordLocked bool
	// DownPasswordLocked is `_pwd_down_set && !isUnlocked('vod','down')`. 待联调.
	DownPasswordLocked bool
}

// PlayPageGate mirrors v11 VodPublicService::playPageGate. It applies the
// priority order: copyright (embed/closed) → blocked (locked) → per-episode
// points (locked) → detail password (embed) → play password (embed) → trysee
// (embed) → ok.
func PlayPageGate(in PlayInput) Gate {
	if CopyrightLocks(in.Copyrighted, in.CopyrightStatus, DimensionPlay) {
		if in.CopyrightStatus == StatusPlayer {
			return Gate{State: StateEmbed, Reason: ReasonCopyright, Code: CodeOK}
		}
		return Gate{State: StateClosed, Reason: ReasonCopyright, Code: CodeOK}
	}

	if in.Blocked {
		return lockedGate(CodePlayNoPopedom, in.PlayAllowedByGroup || in.PlayTrysee,
			in.PointsExempt, in.ViewPointsStillLocked, in.ViewPointsPrice,
			in.PlayPointsStillLocked, in.PlayPointsPrice, false)
	}
	if in.EpisodeLocked {
		return Gate{State: StateLocked, Reason: ReasonPoints, Code: CodePoints, Points: in.EpisodePointsPrice}
	}
	if in.DetailPasswordLocked {
		return Gate{State: StateEmbed, Reason: ReasonDetailPassword, Code: CodeOK}
	}
	if in.PlayPasswordLocked {
		return Gate{State: StateEmbed, Reason: ReasonPlayPassword, Code: CodeOK}
	}
	if in.PlayTrysee {
		return Gate{State: StateEmbed, Reason: ReasonTrysee, Code: CodeTrysee, Trysee: in.TryseeMinutes}
	}
	return Gate{State: StateOK, Code: CodeOK}
}

// DownPageGate mirrors v11 VodPublicService::downPageGate. The copyright branch
// is always closed here (down is only locked by status 1), and the detail
// password participates in the blocked branch (reason detail_password, code
// 1001) rather than as an embed.
func DownPageGate(in DownInput) Gate {
	if CopyrightLocks(in.Copyrighted, in.CopyrightStatus, DimensionDown) {
		return Gate{State: StateClosed, Reason: ReasonCopyright, Code: CodeOK}
	}

	if in.Blocked {
		return lockedGate(CodeDownNoPopedom, in.DownAllowedByGroup,
			in.PointsExempt, in.ViewPointsStillLocked, in.ViewPointsPrice,
			in.DownPointsStillLocked, in.DownPointsPrice, in.DetailPasswordLocked)
	}
	if in.DownPasswordLocked {
		return Gate{State: StateEmbed, Reason: ReasonDownPassword, Code: CodeOK}
	}
	return Gate{State: StateOK, Code: CodeOK}
}

// lockedGate mirrors v11 VodPublicService::lockedGate: it resolves the reason
// and code of a blocked page. The group branch is taken when the caller's group
// verdict is false; otherwise a still-locked view points dimension is reported
// first, then the dimension-specific points dimension, and finally mpt (or
// detail_password when detailPasswordLocked, down only) with the noPopedom code.
func lockedGate(noPopedom int, groupAllows, pointsExempt bool, viewStillLocked bool, viewPrice int, dimStillLocked bool, dimPrice int, detailPasswordLocked bool) Gate {
	if !groupAllows {
		return Gate{State: StateLocked, Reason: ReasonGroup, Code: noPopedom}
	}
	if !pointsExempt {
		if viewStillLocked {
			return Gate{State: StateLocked, Reason: ReasonPoints, Code: CodePoints, Points: viewPrice}
		}
		if dimStillLocked {
			return Gate{State: StateLocked, Reason: ReasonPoints, Code: CodePoints, Points: dimPrice}
		}
	}
	reason := ReasonMPT
	if detailPasswordLocked {
		reason = ReasonDetailPassword
	}
	return Gate{State: StateLocked, Reason: reason, Code: noPopedom}
}
