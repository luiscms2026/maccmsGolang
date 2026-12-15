package danmaku

import (
	"math"
	"strings"
	"testing"
)

func TestValidatePlayTime(t *testing.T) {
	cases := []struct {
		name     string
		playTime float64
		wantCode string
	}{
		{name: "zero valid", playTime: 0},
		{name: "fractional valid", playTime: 12.5},
		{name: "large valid", playTime: 3600},
		{name: "negative rejected", playTime: -0.5, wantCode: CodeValidationFailed},
		{name: "nan rejected", playTime: math.NaN(), wantCode: CodeValidationFailed},
		{name: "positive inf rejected", playTime: math.Inf(1), wantCode: CodeValidationFailed},
		{name: "negative inf rejected", playTime: math.Inf(-1), wantCode: CodeValidationFailed},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidatePlayTime(tc.playTime)
			if got := Code(err); got != tc.wantCode {
				t.Fatalf("ValidatePlayTime(%v) code = %q, want %q (err=%v)", tc.playTime, got, tc.wantCode, err)
			}
		})
	}
}

func TestTextLengthLimit(t *testing.T) {
	cases := []struct {
		name      string
		maxLength int
		want      int
	}{
		{name: "default stays", maxLength: 200, want: 200},
		{name: "smaller config kept", maxLength: 100, want: 100},
		{name: "one kept", maxLength: 1, want: 1},
		{name: "zero clamps to one", maxLength: 0, want: 1},
		{name: "negative clamps to one", maxLength: -5, want: 1},
		{name: "above column clamps", maxLength: 300, want: TextColumnMax},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := TextLengthLimit(tc.maxLength); got != tc.want {
				t.Fatalf("TextLengthLimit(%d) = %d, want %d", tc.maxLength, got, tc.want)
			}
		})
	}
}

// fakeFilter is a minimal ContentFilter double: it rejects words in the reject
// list (reject strategy), replaces words in the words list with "***" (replace
// strategy), and drives black-keyword hits from the black list.
type fakeFilter struct {
	reject []string
	words  []string
	black  []string
}

func (f *fakeFilter) Filter(text string) (bool, string) {
	for _, w := range f.reject {
		if strings.Contains(text, w) {
			return false, ""
		}
	}
	out := text
	for _, w := range f.words {
		out = strings.ReplaceAll(out, w, "***")
	}
	return true, out
}

func (f *fakeFilter) HitsBlackKeyword(subject string) bool {
	for _, w := range f.black {
		if strings.Contains(subject, w) {
			return true
		}
	}
	return false
}

// noXSS is the identity XSS filter for tests that only exercise the
// black-keyword contract; the real shared component owns the HTML stripping.
var noXSS XSSFilter = func(s string) string { return s }

func TestValidateTextLength(t *testing.T) {
	long := strings.Repeat("字", TextColumnMax+1)
	atLimit := strings.Repeat("字", TextColumnMax)

	cases := []struct {
		name      string
		text      string
		maxLength int
		wantCode  string
	}{
		{name: "empty rejected", text: "", maxLength: 200, wantCode: CodeValidationFailed},
		{name: "normal valid", text: "一条弹幕", maxLength: 200},
		{name: "at column limit valid", text: atLimit, maxLength: 200},
		{name: "over column limit rejected", text: long, maxLength: 200, wantCode: CodeValidationFailed},
		{name: "over config limit rejected", text: strings.Repeat("字", 101), maxLength: 100, wantCode: CodeValidationFailed},
		{name: "whitespace-only not treated empty", text: "   ", maxLength: 200},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ValidateText(tc.text, tc.maxLength, nil, nil)
			if code := Code(err); code != tc.wantCode {
				t.Fatalf("ValidateText(%q) code = %q, want %q (err=%v)", tc.text, code, tc.wantCode, err)
			}
			if tc.wantCode == "" && got != tc.text {
				t.Fatalf("ValidateText(%q) = %q, want identity (no filter)", tc.text, got)
			}
		})
	}
}

func TestValidateTextWordFilter(t *testing.T) {
	t.Run("reject strategy rejects", func(t *testing.T) {
		f := &fakeFilter{reject: []string{"坏词"}}
		_, err := ValidateText("含坏词的话", 200, f, noXSS)
		if got := Code(err); got != CodeWordFilterRejected {
			t.Fatalf("code = %q, want %q (err=%v)", got, CodeWordFilterRejected, err)
		}
	})

	t.Run("replace strategy returns replaced text", func(t *testing.T) {
		f := &fakeFilter{words: []string{"坏词"}}
		got, err := ValidateText("这是一句含坏词的话", 200, f, noXSS)
		if err != nil {
			t.Fatalf("ValidateText() err = %v, want nil", err)
		}
		if got != "这是一句含***的话" {
			t.Fatalf("ValidateText() = %q, want %q", got, "这是一句含***的话")
		}
	})

	t.Run("black keyword rejects", func(t *testing.T) {
		f := &fakeFilter{black: []string{"黑词"}}
		_, err := ValidateText("含黑词", 200, f, noXSS)
		if got := Code(err); got != CodeWordFilterRejected {
			t.Fatalf("code = %q, want %q (err=%v)", got, CodeWordFilterRejected, err)
		}
	})

	// issue #689 contract: the black-keyword check runs against the raw text,
	// not the word-filter output — a word in both lists is still rejected even
	// though Filter() would have replaced it.
	t.Run("black keyword checks raw text not replaced output", func(t *testing.T) {
		f := &fakeFilter{words: []string{"普通词"}, black: []string{"普通词"}}
		_, err := ValidateText("含普通词", 200, f, noXSS)
		if got := Code(err); got != CodeWordFilterRejected {
			t.Fatalf("code = %q, want %q (raw text must be checked)", got, CodeWordFilterRejected)
		}
	})

	t.Run("black keyword checks xss filtered text", func(t *testing.T) {
		f := &fakeFilter{black: []string{"<script>"}}
		strip := func(s string) string { return strings.ReplaceAll(s, "<script>", "") }
		// Raw text has the tag, XSS-stripped text does not: no black hit.
		if _, err := ValidateText("<script>安全", 200, f, XSSFilter(strip)); err != nil {
			t.Fatalf("ValidateText(xss-stripped) err = %v, want nil", err)
		}
		// Raw text still carrying the tag hits through the identity XSS filter.
		if _, err := ValidateText("<script>", 200, f, noXSS); Code(err) != CodeWordFilterRejected {
			t.Fatalf("ValidateText(identity xss) err = %v, want black-keyword reject", err)
		}
	})

	t.Run("nil xss still rejects black keyword against raw text", func(t *testing.T) {
		f := &fakeFilter{black: []string{"黑词"}}
		_, err := ValidateText("含黑词", 200, f, nil)
		if got := Code(err); got != CodeWordFilterRejected {
			t.Fatalf("code = %q, want %q (err=%v)", got, CodeWordFilterRejected, err)
		}
	})

	t.Run("nil xss allows non-matching text", func(t *testing.T) {
		f := &fakeFilter{black: []string{"黑词"}}
		got, err := ValidateText("安全文本", 200, f, nil)
		if err != nil || got != "安全文本" {
			t.Fatalf("ValidateText(nil xss) = (%q, %v), want identity", got, err)
		}
	})

	t.Run("nil filter skips checks and returns identity", func(t *testing.T) {
		got, err := ValidateText("任意文本", 200, nil, nil)
		if err != nil || got != "任意文本" {
			t.Fatalf("ValidateText(nil filter) = (%q, %v), want identity", got, err)
		}
	})
}
