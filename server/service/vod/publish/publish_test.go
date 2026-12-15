package publish

import (
	"testing"
	"time"
)

// now is a fixed clock for deterministic assertions.
var now = time.Date(2026, 12, 15, 20, 39, 5, 0, time.UTC)

func at(year int, month time.Month, day, hour, min, sec int) *time.Time {
	t := time.Date(year, month, day, hour, min, sec, 0, time.UTC)
	return &t
}

func TestStatusValid(t *testing.T) {
	for s := Status(0); s <= StatusScheduled; s++ {
		if !s.Valid() {
			t.Fatalf("Status(%d).Valid() = false, want true", s)
		}
	}
	if Status(-1).Valid() || Status(5).Valid() {
		t.Fatal("out-of-range status must be invalid")
	}
}

func TestValidatePreconditions(t *testing.T) {
	future := at(2026, 12, 15, 21, 0, 0)
	past := at(2026, 12, 15, 20, 0, 0)

	cases := []struct {
		name        string
		status      Status
		remark      string
		publishedAt *time.Time
		touched     bool
		wantCode    string
	}{
		{name: "reject without remark", status: StatusRejected, remark: "", touched: true, wantCode: CodeRejectRemarkRequired},
		{name: "reject with whitespace remark", status: StatusRejected, remark: "   ", touched: true, wantCode: CodeRejectRemarkRequired},
		{name: "reject with remark ok", status: StatusRejected, remark: "原因", touched: true},
		{name: "scheduled without time", status: StatusScheduled, touched: true, wantCode: CodePublishTimeRequired},
		{name: "scheduled with past time", status: StatusScheduled, publishedAt: past, touched: true, wantCode: CodePublishTimeFuture},
		{name: "scheduled with now time", status: StatusScheduled, publishedAt: &now, touched: true, wantCode: CodePublishTimeFuture},
		{name: "scheduled with future time ok", status: StatusScheduled, publishedAt: future, touched: true},
		{name: "pending ok", status: StatusPending, touched: true},
		{name: "draft ok", status: StatusDraft, touched: true},
		// Counter-example: the P2-1 gate — untouched requests never fail.
		{name: "untouched reject without remark ok", status: StatusRejected, remark: "", touched: false},
		{name: "untouched scheduled without time ok", status: StatusScheduled, touched: false},
		{name: "untouched scheduled with past time ok", status: StatusScheduled, publishedAt: past, touched: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidatePreconditions(tc.status, tc.remark, tc.publishedAt, now, tc.touched)
			if got := PreconditionCode(err); got != tc.wantCode {
				t.Fatalf("ValidatePreconditions() code = %q, want %q (err=%v)", got, tc.wantCode, err)
			}
		})
	}
}

func TestNormalize(t *testing.T) {
	future := at(2026, 12, 15, 21, 0, 0)
	past := at(2026, 12, 15, 20, 0, 0)

	cases := []struct {
		name        string
		status      Status
		publishedAt *time.Time
		wantStatus  Status
		wantAt      *time.Time
	}{
		{name: "approved clears time", status: StatusApproved, publishedAt: future, wantStatus: StatusApproved, wantAt: nil},
		{name: "rejected clears time", status: StatusRejected, publishedAt: future, wantStatus: StatusRejected, wantAt: nil},
		{name: "draft clears time", status: StatusDraft, publishedAt: future, wantStatus: StatusDraft, wantAt: nil},
		{name: "future time promotes to scheduled", status: StatusPending, publishedAt: future, wantStatus: StatusScheduled, wantAt: future},
		{name: "scheduled keeps future time", status: StatusScheduled, publishedAt: future, wantStatus: StatusScheduled, wantAt: future},
		{name: "scheduled without time degrades to draft", status: StatusScheduled, wantStatus: StatusDraft, wantAt: nil},
		{name: "scheduled keeps past time", status: StatusScheduled, publishedAt: past, wantStatus: StatusScheduled, wantAt: past},
		{name: "pending keeps status with no time", status: StatusPending, wantStatus: StatusPending, wantAt: nil},
		{name: "pending drops past time", status: StatusPending, publishedAt: past, wantStatus: StatusPending, wantAt: nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotStatus, gotAt := Normalize(tc.status, tc.publishedAt, now)
			if gotStatus != tc.wantStatus {
				t.Fatalf("Normalize() status = %v, want %v", gotStatus, tc.wantStatus)
			}
			if !sameTime(gotAt, tc.wantAt) {
				t.Fatalf("Normalize() published_at = %v, want %v", gotAt, tc.wantAt)
			}
		})
	}
}

func TestNormalizeTouchedGate(t *testing.T) {
	future := at(2026, 12, 15, 21, 0, 0)
	past := at(2026, 12, 15, 20, 0, 0)

	// Touched: preconditions + correction apply.
	if _, _, err := NormalizeTouched(StatusScheduled, "", nil, now, true); PreconditionCode(err) != CodePublishTimeRequired {
		t.Fatalf("NormalizeTouched(touched, scheduled, no time) = %v, want CodePublishTimeRequired", err)
	}

	// Untouched: identity, no error, no correction.
	gotStatus, gotAt, err := NormalizeTouched(StatusScheduled, "", past, now, false)
	if err != nil {
		t.Fatalf("NormalizeTouched(untouched) err = %v, want nil", err)
	}
	if gotStatus != StatusScheduled || !sameTime(gotAt, past) {
		t.Fatalf("NormalizeTouched(untouched) = (%v, %v), want identity (scheduled, past)", gotStatus, gotAt)
	}

	// Touched valid scheduled keeps future time.
	gotStatus, gotAt, err = NormalizeTouched(StatusScheduled, "x", future, now, true)
	if err != nil || gotStatus != StatusScheduled || !sameTime(gotAt, future) {
		t.Fatalf("NormalizeTouched(touched, future) = (%v, %v, %v), want (scheduled, future, nil)", gotStatus, gotAt, err)
	}
}

func TestApplyAudit(t *testing.T) {
	t.Run("terminal statuses skip rules", func(t *testing.T) {
		rules := []Rule{{ID: 1, Type: RuleTitleKeyword, Pattern: "片", Action: ActionReject, Remark: "违规"}}
		for _, s := range []Status{StatusApproved, StatusDraft, StatusScheduled} {
			got := ApplyAudit(s, "旧备注", true, rules, "测试片", "", "", "")
			if got.Status != s || got.RuleID != 0 {
				t.Fatalf("ApplyAudit(%v) = %+v, want status unchanged and no rule", s, got)
			}
			if s == StatusApproved && got.Remark != "" {
				t.Fatalf("ApplyAudit(approved) remark = %q, want empty", got.Remark)
			}
		}
	})

	t.Run("existing rejected skips rules", func(t *testing.T) {
		rules := []Rule{{ID: 1, Type: RuleTitleKeyword, Pattern: "片", Action: ActionReject}}
		got := ApplyAudit(StatusRejected, "保留", false, rules, "测试片", "", "", "")
		if got.Status != StatusRejected || got.Remark != "保留" || got.RuleID != 0 {
			t.Fatalf("ApplyAudit(existing rejected) = %+v, want status/remark unchanged", got)
		}
	})

	t.Run("title keyword reject uses rule remark", func(t *testing.T) {
		rules := []Rule{{ID: 7, Type: RuleTitleKeyword, Pattern: "广告|赌博，暴力", Action: ActionReject, Remark: "命中关键词"}}
		got := ApplyAudit(StatusPending, "", true, rules, "这是广告内容", "", "", "")
		if got.Status != StatusRejected || got.Remark != "命中关键词" || got.RuleID != 7 {
			t.Fatalf("ApplyAudit(title reject) = %+v", got)
		}
	})

	t.Run("title keyword trims surrounding whitespace", func(t *testing.T) {
		rules := []Rule{{ID: 8, Type: RuleTitleKeyword, Pattern: " 广告 | 赌博 ", Action: ActionReject, Remark: "命中关键词"}}
		got := ApplyAudit(StatusPending, "", true, rules, "这是广告内容", "", "", "")
		if got.Status != StatusRejected || got.Remark != "命中关键词" || got.RuleID != 8 {
			t.Fatalf("ApplyAudit(trimmed keyword) = %+v, want rejected by rule 8", got)
		}
	})

	t.Run("title keyword reject falls back to default remark", func(t *testing.T) {
		old := DefaultRejectRemark
		DefaultRejectRemark = "vod.auto_reject"
		defer func() { DefaultRejectRemark = old }()

		rules := []Rule{{ID: 1, Type: RuleTitleKeyword, Pattern: "广告", Action: ActionReject}}
		got := ApplyAudit(StatusPending, "", true, rules, "广告片", "", "", "")
		if got.Status != StatusRejected || got.Remark != "vod.auto_reject" || got.RuleID != 1 {
			t.Fatalf("ApplyAudit(default reject) = %+v", got)
		}
	})

	t.Run("approve rule clears remark", func(t *testing.T) {
		rules := []Rule{{ID: 2, Type: RuleTitleKeyword, Pattern: "精品", Action: ActionApprove}}
		got := ApplyAudit(StatusPending, "旧备注", true, rules, "精品大片", "", "", "")
		if got.Status != StatusApproved || got.Remark != "" || got.RuleID != 2 {
			t.Fatalf("ApplyAudit(approve) = %+v, want approved, empty remark, rule 2", got)
		}
	})

	t.Run("pending rule keeps rule remark", func(t *testing.T) {
		rules := []Rule{{ID: 3, Type: RuleTitleKeyword, Pattern: "待核", Action: ActionPending, Remark: "需人工复核"}}
		got := ApplyAudit(StatusPending, "旧", true, rules, "待核片", "", "", "")
		if got.Status != StatusPending || got.Remark != "需人工复核" || got.RuleID != 3 {
			t.Fatalf("ApplyAudit(pending) = %+v", got)
		}
	})

	t.Run("pic empty and pic invalid", func(t *testing.T) {
		empty := Rule{ID: 4, Type: RulePicEmpty, Action: ActionReject, Remark: "缺图"}
		invalid := Rule{ID: 5, Type: RulePicInvalid, Action: ActionReject, Remark: "图无效"}

		if got := ApplyAudit(StatusPending, "", true, []Rule{empty}, "片", "", "", ""); got.Status != StatusRejected || got.RuleID != 4 {
			t.Fatalf("pic_empty = %+v, want reject rule 4", got)
		}
		if got := ApplyAudit(StatusPending, "", true, []Rule{invalid}, "片", "", "not-a-url", ""); got.Status != StatusRejected || got.RuleID != 5 {
			t.Fatalf("pic_invalid = %+v, want reject rule 5", got)
		}
		// Counter-examples: valid pic URLs are not flagged.
		if got := ApplyAudit(StatusPending, "", true, []Rule{invalid}, "片", "", "https://x/a.jpg", ""); got.Status != StatusPending {
			t.Fatalf("pic_invalid(valid url) = %+v, want pending", got)
		}
		if got := ApplyAudit(StatusPending, "", true, []Rule{empty}, "片", "", "https://x/a.jpg", ""); got.Status != StatusPending {
			t.Fatalf("pic_empty(has pic) = %+v, want pending", got)
		}
	})

	t.Run("no rule matched keeps status", func(t *testing.T) {
		rules := []Rule{{ID: 1, Type: RuleTitleKeyword, Pattern: "广告", Action: ActionReject}}
		got := ApplyAudit(StatusPending, "备注", true, rules, "普通片", "", "", "")
		if got.Status != StatusPending || got.Remark != "备注" || got.RuleID != 0 {
			t.Fatalf("ApplyAudit(no match) = %+v", got)
		}
	})

	t.Run("default reject remark truncates to column width", func(t *testing.T) {
		long := make([]rune, 300)
		for i := range long {
			long[i] = '长'
		}
		rules := []Rule{{ID: 1, Type: RuleTitleKeyword, Pattern: "片", Action: ActionReject, Remark: string(long)}}
		got := ApplyAudit(StatusPending, "", true, rules, "片", "", "", "")
		if got.Status != StatusRejected {
			t.Fatalf("ApplyAudit = %+v, want rejected", got)
		}
		if n := len([]rune(got.Remark)); n != remarkMaxLength {
			t.Fatalf("remark length = %d, want %d", n, remarkMaxLength)
		}
	})
}

func TestEvaluateTitleKeyword(t *testing.T) {
	cases := []struct {
		name     string
		pattern  string
		hayName  string
		haySub   string
		expected bool
	}{
		{name: "ascii case insensitive", pattern: "ADS", hayName: "some ads here", expected: true},
		{name: "multi keyword split", pattern: "a|b，c;d；e\nf", hayName: "xx c yy", expected: true},
		{name: "keyword surrounding whitespace trimmed", pattern: " 广告 | 违规 ", hayName: "这是广告内容", expected: true},
		{name: "sub included", pattern: "导演", hayName: "片", haySub: "张导演", expected: true},
		{name: "no match", pattern: "广告", hayName: "普通片", expected: false},
		{name: "empty pattern no match", pattern: "|，;；", hayName: "片", expected: false},
		{name: "empty keyword skipped", pattern: ",片,", hayName: "片", expected: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rule := Rule{Type: RuleTitleKeyword, Pattern: tc.pattern}
			if got := rule.Evaluate(tc.hayName, tc.haySub, "", ""); got != tc.expected {
				t.Fatalf("Evaluate(title_keyword) = %v, want %v", got, tc.expected)
			}
		})
	}
}

// sameTime reports whether two *time.Time are both nil or both point to equal
// instants.
func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}
