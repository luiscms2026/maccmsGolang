package wechat

import (
	"crypto/sha1"
	"crypto/subtle"
	"encoding/hex"
	"sort"
	"strconv"
	"strings"
	"time"
)

// verifySignature mirrors v11 WechatSignatureService::verifySignature: sort
// [token, timestamp, nonce], join with the empty string, SHA1, and compare
// constant-time against the caller-supplied signature. An empty token or an
// empty/missing signature, timestamp or nonce fails immediately.
//
// Sorting note: v11 uses PHP `sort($parts)` (SORT_REGULAR), which compares
// two numeric-looking strings numerically rather than lexicographically. That
// deviates from the official WeChat protocol (字典序, lexicographic) whenever
// two or more of token/timestamp/nonce are numeric strings of different
// lengths — in which case v11 would also reject a correctly-signed WeChat
// request. This implementation uses lexicographic sort (sort.Strings), which
// matches the official protocol and every WeChat SDK, and is identical to v11
// for all inputs with at most one numeric-string part (the normal case: a
// numeric timestamp plus an alphanumeric token and nonce). This is recorded as
// an intentional divergence, mirroring v11's own "架构升级带来的免费加强"
// policy of not re-implementing a clear protocol deviation.
func verifySignature(token, signature, timestamp, nonce string) bool {
	if token == "" {
		return false
	}
	if signature == "" || timestamp == "" || nonce == "" {
		return false
	}

	parts := []string{token, timestamp, nonce}
	sort.Strings(parts)

	sum := sha1.Sum([]byte(strings.Join(parts, "")))
	expected := hex.EncodeToString(sum[:])

	// hash_equals semantics: same length + constant-time compare. A length
	// mismatch (or any byte difference) fails, with no case normalization —
	// WeChat sends lowercase hex and v11 compares verbatim.
	return subtle.ConstantTimeCompare([]byte(expected), []byte(signature)) == 1
}

// isTimestampFresh mirrors v11 WechatSignatureService::isTimestampFresh: a
// non-digit (or empty, or overflowing int64) timestamp is stale; otherwise the
// timestamp is fresh iff |now - timestamp| <= toleranceSeconds, where now is
// the current Unix time in whole seconds (v11 truncates the fractional clock).
func isTimestampFresh(timestamp string, toleranceSeconds int, now time.Time) bool {
	if timestamp == "" || !allDigits(timestamp) {
		return false
	}
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		// A digit-only string that overflows int64 cannot be a real WeChat
		// timestamp; treat it as stale rather than wrap around.
		return false
	}

	nowSec := now.Unix()
	diff := nowSec - ts
	if diff < 0 {
		diff = -diff
	}
	return diff <= int64(toleranceSeconds)
}

// allDigits reports whether s is non-empty and every byte is an ASCII digit,
// matching PHP ctype_digit (which also rejects an empty string).
func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
