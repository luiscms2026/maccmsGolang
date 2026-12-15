// Package copyright implements the D02 「版权状态及播放门闸优先级」 slice for
// vod (v11 CopyrightNoticeService, app/common/service/CopyrightNoticeService.php,
// and the copyright branch of VodPublicService::copyrightLocks /
// playPageGate / downPageGate, app/common/service/VodPublicService.php:437–566).
//
// It owns exactly the two rules named in the task — the site.copyright_status
// model (which phase locks/clears which dimension's addresses) and the page
// gate's priority ordering (版权 → 积分/mpt/会员组 → 密码 → ok) — and nothing
// else. It is a pure, self-contained slice with no database, cache or network.
//
// The member/points/password verdicts that feed the gate are resolved by the
// 08 member / 18 points / password services and injected here as booleans; this
// package does not call those services (待联调 wiring is the caller's job) and
// does not re-model their rules. It only preserves v11's decision order and the
// v10 restricted codes (会员组 3001、积分 3003 带 points、密码 1001、试看 3002).
package copyright

import "strings"

// Status is the site.copyright_status value (v11 ConfigService definition:
// int, default 1, min 0, max 4). Values 2/3/4 are the CopyrightNoticeService
// notice phases.
type Status int

// The copyright_status values and their notice phases.
const (
	// StatusOff (0): no notice page, addresses not cleared.
	StatusOff Status = 0
	// StatusBlank (1): no notice page, but play/download addresses are cleared
	// (the v10 "资源已关闭" page closed state).
	StatusBlank Status = 1
	// StatusDetail (2): detail page renders the copyright notice (PHASE_DETAIL).
	StatusDetail Status = 2
	// StatusPlay (3): the play page controller renders the notice instead of the
	// page (PHASE_PLAY); addresses themselves are not locked.
	StatusPlay Status = 3
	// StatusPlayer (4): the standalone player page (/vod/player) renders the
	// notice (PHASE_PLAYER); the play address is cleared to an embed iframe.
	StatusPlayer Status = 4
)

// Valid reports whether the status is one of the five defined values.
func (s Status) Valid() bool {
	return s >= StatusOff && s <= StatusPlayer
}

// Dimension is the play/download access dimension.
type Dimension string

// The two address dimensions subject to copyright locking.
const (
	DimensionPlay Dimension = "play"
	DimensionDown Dimension = "down"
)

// CopyrightLocks mirrors v11 VodPublicService::copyrightLocks (issue #831):
// whether a copyright film clears the addresses of the given dimension under
// the current site.copyright_status.
//
//   - play is locked when status is 1 (page "资源已关闭", closed) or 4 (player
//     page notice, embed);
//   - down is locked only when status is 1;
//   - 0, 2 and 3 never lock addresses (2 is detail-page-only, 3 is handled by
//     the play controller rendering the notice page instead of clearing the
//     address).
func CopyrightLocks(copyright bool, status Status, dim Dimension) bool {
	if !copyright {
		return false
	}
	return status == StatusBlank || (dim == DimensionPlay && status == StatusPlayer)
}

// ShouldShow mirrors CopyrightNoticeService::shouldShow: a copyright film shows
// the notice page exactly when the current status equals the requested phase.
func ShouldShow(copyright bool, status Status, phase Status) bool {
	return copyright && status == phase
}

// Notice is the copyright-notice template payload (v11 CopyrightNoticeService::
// payload). Notice is the configured copyright_notice text; JumpURL is the
// sanitized jump target ("" when not allowed); WaitSeconds is the fixed 3
// seconds before the optional redirect.
type Notice struct {
	Notice      string
	JumpURL     string
	WaitSeconds int
}

// DefaultWaitSeconds is the fixed redirect delay v11 uses (CopyrightNoticeService::
// payload hardcodes 3).
const DefaultWaitSeconds = 3

// NoticePayload builds the notice template payload. jumpURL is sanitized through
// SafeJumpURL; only an http(s) absolute URL or a single-slash site path survives.
func NoticePayload(notice, jumpURL string) Notice {
	return Notice{
		Notice:      notice,
		JumpURL:     SafeJumpURL(jumpURL),
		WaitSeconds: DefaultWaitSeconds,
	}
}

// SafeJumpURL mirrors v11 CopyrightNoticeService::safeJumpUrl
// (pattern `#^(https?://|/(?!/))\S+$#i`): an http(s) absolute URL or a
// single-slash site path, with no whitespace. Protocol-relative URLs ("//…"),
// javascript: and other schemes, bare relative paths and whitespace are
// rejected to keep them out of the notice <a href>.
func SafeJumpURL(url string) string {
	lower := strings.ToLower(url)
	switch {
	case strings.HasPrefix(lower, "https://"):
		if safeJumpTail(url, len("https://")) {
			return url
		}
	case strings.HasPrefix(lower, "http://"):
		if safeJumpTail(url, len("http://")) {
			return url
		}
	case strings.HasPrefix(url, "/") && !strings.HasPrefix(url, "//"):
		if safeJumpTail(url, 1) {
			return url
		}
	}
	return ""
}

// safeJumpTail reports whether the suffix from index from is non-empty and free
// of ASCII whitespace (PCRE \S without the /u flag, matching v11's regex).
func safeJumpTail(s string, from int) bool {
	tail := s[from:]
	if tail == "" {
		return false
	}
	for i := 0; i < len(tail); i++ {
		switch tail[i] {
		case ' ', '\t', '\n', '\r', '\f', '\v':
			return false
		}
	}
	return true
}
