// Package danmaku implements the D11 「弹幕时间及内容输入约束」 slice: the
// input constraints on the POST /api/danmaku play_time (time) and text
// (content) fields, mirroring v11 DanmakuCreateValidate plus the text checks
// in DanmakuService::send()
// (app/common/service/social/DanmakuService.php:169).
//
// It owns exactly the rules named in the task — the play_time non-negative
// float constraint and the text non-empty / column-width / config-max-length /
// word-filter / black-keyword constraints — and nothing else. It is a pure,
// self-contained slice with no database, cache or network: it turns a decoded
// create payload into the stored text (after word-filter replacement) or a
// machine-code Error the HTTP adapter maps 1:1 to 422.
//
// The word filter and black-keyword checks consume the shared
// WordFilterService (filter) and GbookText::filterXss (xss) components via
// injected contracts. Those shared components are not implemented yet; until
// they are wired the slice degrades to the pure length/emptiness checks
// (filter == nil skips both word-filter and black-keyword rejection).
package danmaku

import (
	"errors"
	"math"
	"unicode/utf8"
)

// Machine codes for the two input-constraint failures. They match v11
// ErrorCode strings so the HTTP adapter can map them 1:1 to 422 responses.
const (
	// CodeValidationFailed covers every shape/length violation
	// (v11 ErrorCode::ValidationFailed): negative/non-finite play_time, empty
	// text, text longer than the column or the configured max_length.
	CodeValidationFailed = "validation_failed"
	// CodeWordFilterRejected covers a word-filter reject (strategy=reject) and
	// a black-keyword hit (v11 ErrorCode::WordFilterRejected).
	CodeWordFilterRejected = "word_filter_rejected"
)

// TextColumnMax is the danmaku.text column width (v11 DanmakuCreateValidate
// `text.max:200`); config.danmaku.max_length cannot exceed it.
const TextColumnMax = 200

// Error is a structured input-constraint failure. Code is one of the Code*
// constants and mirrors a v11 ErrorCode machine name so the HTTP adapter maps
// it 1:1.
type Error struct {
	Code string
}

func (e *Error) Error() string { return e.Code }

// Code returns the machine code of an Error, or "" if err is not one. It is
// the cheap assertion hook for tests and HTTP adapters.
func Code(err error) string {
	var ce *Error
	if errors.As(err, &ce) {
		return ce.Code
	}
	return ""
}

// ContentFilter is the injected word-filter contract (v11 WordFilterService),
// owned by the shared social component. This slice only consumes it:
//
//   - Filter mirrors WordFilterService::filter(): allowed=false rejects the
//     whole text (strategy=reject); otherwise filtered is the stored text
//     (strategy=replace turns hits into ***).
//   - HitsBlackKeyword mirrors WordFilterService::hitsBlackKeyword(): it is
//     evaluated against the XSS-filtered raw text (see XSSFilter), not the
//     word-filter output.
type ContentFilter interface {
	Filter(text string) (allowed bool, filtered string)
	HitsBlackKeyword(subject string) bool
}

// XSSFilter is the injected HTML/XSS sanitizer (v11 GbookText::filterXss),
// applied to the raw text before the black-keyword check. It is a separate
// shared component from ContentFilter.
type XSSFilter func(string) string

// ValidatePlayTime enforces v11 play_time: require|float|egt:0. A negative or
// non-finite time is CodeValidationFailed. (Presence — the "require" half — is
// enforced by the HTTP adapter's JSON decode; this slice checks the value.)
func ValidatePlayTime(playTime float64) error {
	if math.IsNaN(playTime) || math.IsInf(playTime, 0) || playTime < 0 {
		return &Error{Code: CodeValidationFailed}
	}
	return nil
}

// TextLengthLimit clamps the configured danmaku.max_length into
// [1, TextColumnMax] (v11 config danmaku.max_length min 1, max 200). The
// caller passes the raw config value; the returned value is the effective
// rune cap ValidateText enforces.
func TextLengthLimit(maxLength int) int {
	if maxLength < 1 {
		return 1
	}
	if maxLength > TextColumnMax {
		return TextColumnMax
	}
	return maxLength
}

// ValidateText enforces the content input constraints in v11 send() order:
// non-empty text, rune length ≤ TextLengthLimit(maxLength), word filter, then
// black keyword against the XSS-filtered raw text. It returns the word-filter
// output — the text the persistence layer stores verbatim — or an Error.
//
// filter may be nil (shared word filter not wired yet), in which case both the
// word-filter and black-keyword checks are skipped and the input text is
// returned unchanged. When filter is non-nil the black-keyword check always
// runs: a nil xss filter falls back to the raw text so the blacklist gate can
// never be silently bypassed (the shared GbookText::filterXss component should
// still be injected in production for exact v11 parity).
func ValidateText(text string, maxLength int, filter ContentFilter, xss XSSFilter) (string, error) {
	if text == "" {
		return "", &Error{Code: CodeValidationFailed}
	}
	if utf8.RuneCountInString(text) > TextLengthLimit(maxLength) {
		return "", &Error{Code: CodeValidationFailed}
	}

	if filter == nil {
		return text, nil
	}

	allowed, filtered := filter.Filter(text)
	if !allowed {
		return "", &Error{Code: CodeWordFilterRejected}
	}
	subject := text
	if xss != nil {
		subject = xss(text)
	}
	if filter.HitsBlackKeyword(subject) {
		return "", &Error{Code: CodeWordFilterRejected}
	}
	return filtered, nil
}
