package coupon

import (
	"reflect"
	"testing"
	"time"
)

// now is a fixed second-precision instant used across tests (v11 compares
// DATETIME strings at second precision).
func now() time.Time { return time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC) }

// ts parses a "2006-01-02 15:04:05" string into a *time.Time for StartAt/EndAt.
func ts(s string) *time.Time {
	t, err := time.Parse("2006-01-02 15:04:05", s)
	if err != nil {
		panic(err)
	}
	return &t
}

func TestWithinWindow(t *testing.T) {
	cases := []struct {
		name    string
		startAt *time.Time
		endAt   *time.Time
		want    bool
	}{
		{"open both ends", nil, nil, true},
		{"inside", ts("2026-12-01 00:00:00"), ts("2026-12-31 23:59:59"), true},
		{"not started", ts("2026-12-16 00:00:00"), nil, false},
		{"expired", nil, ts("2026-12-14 23:59:59"), false},
		{"start boundary inclusive", ts("2026-12-15 12:00:00"), nil, true},
		{"end boundary inclusive", nil, ts("2026-12-15 12:00:00"), true},
		{"open start, future end", nil, ts("2026-12-31 00:00:00"), true},
		{"past start, open end", ts("2026-01-01 00:00:00"), nil, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := WithinWindow(c.startAt, c.endAt, now()); got != c.want {
				t.Fatalf("WithinWindow(%v, %v) = %v, want %v", c.startAt, c.endAt, got, c.want)
			}
		})
	}
}

func TestUnavailableReasonFor(t *testing.T) {
	enabled := &Coupon{ID: 1, Status: StatusEnabled}

	cases := []struct {
		name string
		c    *Coupon
		want string
	}{
		{"nil coupon offline", nil, UnavailableOffline},
		{"disabled offline", &Coupon{ID: 1, Status: StatusDisabled}, UnavailableOffline},
		{"not started", &Coupon{ID: 1, Status: StatusEnabled, StartAt: ts("2026-12-16 00:00:00")}, UnavailableNotStarted},
		{"expired", &Coupon{ID: 1, Status: StatusEnabled, EndAt: ts("2026-12-14 23:59:59")}, UnavailableExpired},
		{"in window means out of stock", enabled, UnavailableOutOfStock},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := UnavailableReasonFor(c.c, now()); got != c.want {
				t.Fatalf("UnavailableReasonFor = %q, want %q", got, c.want)
			}
		})
	}

	// Priority: a disabled coupon that is also expired still reports offline,
	// matching v11's status-first ordering.
	both := &Coupon{ID: 2, Status: StatusDisabled, EndAt: ts("2026-12-01 00:00:00")}
	if got := UnavailableReasonFor(both, now()); got != UnavailableOffline {
		t.Fatalf("disabled+expired = %q, want %q", got, UnavailableOffline)
	}
}

func TestApplyDiscountAmount(t *testing.T) {
	cases := []struct {
		name   string
		value  string
		amount int64
		want   int64
	}{
		{"exact deduction", "50.00", 100, 50},
		{"floor at zero", "50.00", 30, 0},
		{"exact zero", "100.00", 100, 0},
		{"rounds half up", "49.99", 100, 50},
		{"integer value", "50", 100, 50},
		{"one decimal", "50.5", 100, 49},
		{"three decimals rounded by column", "49.999", 100, 50},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ApplyDiscount(TypeAmount, c.value, c.amount)
			if err != nil {
				t.Fatalf("ApplyDiscount(amount, %q, %d): %v", c.value, c.amount, err)
			}
			if got != c.want {
				t.Fatalf("ApplyDiscount(amount, %q, %d) = %d, want %d", c.value, c.amount, got, c.want)
			}
		})
	}
}

func TestApplyDiscountDiscount(t *testing.T) {
	cases := []struct {
		name   string
		value  string
		amount int64
		want   int64
	}{
		{"nine discount", "0.90", 100, 90},
		{"nine discount truncated", "0.90", 99, 89},
		{"85 discount", "0.85", 100, 85},
		{"floor below one", "0.90", 1, 0},
		{"one decimal ratio", "0.9", 100, 90},
		{"half ratio", "0.50", 99, 49},
		{"small ratio", "0.05", 100, 5},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ApplyDiscount(TypeDiscount, c.value, c.amount)
			if err != nil {
				t.Fatalf("ApplyDiscount(discount, %q, %d): %v", c.value, c.amount, err)
			}
			if got != c.want {
				t.Fatalf("ApplyDiscount(discount, %q, %d) = %d, want %d", c.value, c.amount, got, c.want)
			}
		})
	}
}

func TestApplyDiscountRejectsMalformed(t *testing.T) {
	cases := []struct {
		name  string
		typ   string
		value string
	}{
		{"unknown type", "cash", "50.00"},
		{"empty amount value", TypeAmount, ""},
		{"negative amount value", TypeAmount, "-5"},
		{"malformed amount value", TypeAmount, "1e2"},
		{"trailing dot", TypeDiscount, "0."},
		{"empty discount value", TypeDiscount, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := ApplyDiscount(c.typ, c.value, 100)
			if Code(err) != CodeValidationFailed {
				t.Fatalf("ApplyDiscount(%q, %q) err = %v, want validation_failed", c.typ, c.value, err)
			}
		})
	}
}

func TestMinPrice(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want int64
	}{
		{"zero no minimum", "0.00", 0},
		{"whole", "100.00", 100},
		{"round half up", "99.50", 100},
		{"round down", "99.49", 99},
		{"integer string", "100", 100},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := MinPrice(&Coupon{MinPrice: c.raw})
			if err != nil {
				t.Fatalf("MinPrice(%q): %v", c.raw, err)
			}
			if got != c.want {
				t.Fatalf("MinPrice(%q) = %d, want %d", c.raw, got, c.want)
			}
		})
	}
}

func TestComputePrice(t *testing.T) {
	below := &Coupon{Type: TypeAmount, Value: "20.00", MinPrice: "100.00"}
	meets := &Coupon{Type: TypeAmount, Value: "20.00", MinPrice: "80.00"}
	boundary := &Coupon{Type: TypeAmount, Value: "20.00", MinPrice: "100.00"}
	zeroByAmount := &Coupon{Type: TypeAmount, Value: "50.00", MinPrice: "0.00"}
	zeroByDiscount := &Coupon{Type: TypeDiscount, Value: "0.90", MinPrice: "0.00"}

	cases := []struct {
		name     string
		c        *Coupon
		amount   int64
		want     int64
		wantCode string
		wantRsn  string
	}{
		{"below threshold", below, 99, 0, CodeCouponNotApplicable, ReasonMinPrice},
		{"meets threshold", meets, 100, 80, "", ""},
		{"boundary equals threshold", boundary, 100, 80, "", ""},
		{"zero price by amount", zeroByAmount, 30, 0, CodeCouponNotApplicable, ReasonZero},
		{"zero price by discount", zeroByDiscount, 1, 0, CodeCouponNotApplicable, ReasonZero},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ComputePrice(c.c, c.amount)
			if c.wantCode != "" {
				if Code(err) != c.wantCode || Reason(err) != c.wantRsn {
					t.Fatalf("ComputePrice = (%d, code=%q reason=%q), want code=%q reason=%q",
						got, Code(err), Reason(err), c.wantCode, c.wantRsn)
				}
				return
			}
			if err != nil {
				t.Fatalf("ComputePrice: %v", err)
			}
			if got != c.want {
				t.Fatalf("ComputePrice = %d, want %d", got, c.want)
			}
		})
	}
}

func TestValidate(t *testing.T) {
	validAmount := &Coupon{Type: TypeAmount, Value: "50.00", Scene: SceneAll}
	validDiscount := &Coupon{Type: TypeDiscount, Value: "0.90", Scene: SceneVIP}

	if err := Validate(validAmount); err != nil {
		t.Fatalf("Validate(validAmount): %v", err)
	}
	if err := Validate(validDiscount); err != nil {
		t.Fatalf("Validate(validDiscount): %v", err)
	}

	cases := []struct {
		name string
		c    *Coupon
	}{
		{"unknown type", &Coupon{Type: "cash", Value: "50.00", Scene: SceneAll}},
		{"empty type", &Coupon{Type: "", Value: "50.00", Scene: SceneAll}},
		{"amount zero", &Coupon{Type: TypeAmount, Value: "0", Scene: SceneAll}},
		{"amount zero padded", &Coupon{Type: TypeAmount, Value: "0.00", Scene: SceneAll}},
		{"amount negative", &Coupon{Type: TypeAmount, Value: "-1", Scene: SceneAll}},
		{"amount malformed", &Coupon{Type: TypeAmount, Value: "abc", Scene: SceneAll}},
		{"discount zero", &Coupon{Type: TypeDiscount, Value: "0", Scene: SceneAll}},
		{"discount one", &Coupon{Type: TypeDiscount, Value: "1", Scene: SceneAll}},
		{"discount above one", &Coupon{Type: TypeDiscount, Value: "1.5", Scene: SceneAll}},
		{"invalid scene", &Coupon{Type: TypeAmount, Value: "50.00", Scene: "mall"}},
		{"start equals end", &Coupon{Type: TypeAmount, Value: "50.00", Scene: SceneAll, StartAt: ts("2026-12-15 12:00:00"), EndAt: ts("2026-12-15 12:00:00")}},
		{"start after end", &Coupon{Type: TypeAmount, Value: "50.00", Scene: SceneAll, StartAt: ts("2026-12-20 00:00:00"), EndAt: ts("2026-12-19 00:00:00")}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if Code(Validate(c.c)) != CodeValidationFailed {
				t.Fatalf("Validate(%+v) err = %v, want validation_failed", c.c, Validate(c.c))
			}
		})
	}

	// start < end is accepted even with a wide window.
	ok := &Coupon{Type: TypeAmount, Value: "50.00", Scene: SceneRecharge, StartAt: ts("2026-12-01 00:00:00"), EndAt: ts("2026-12-31 00:00:00")}
	if err := Validate(ok); err != nil {
		t.Fatalf("Validate(start<end): %v", err)
	}
}

func TestUsableForVip(t *testing.T) {
	cases := []struct {
		name     string
		c        *Coupon
		groupID  int64
		duration string
		wantCode string
		wantRsn  string
	}{
		{"scene all usable", &Coupon{Scene: SceneAll}, 3, "month", "", ""},
		{"scene vip empty target usable", &Coupon{Scene: SceneVIP}, 3, "month", "", ""},
		{"scene vip groups hit", &Coupon{Scene: SceneVIP, Target: `{"groups":[3,4]}`}, 3, "month", "", ""},
		{"scene vip groups miss", &Coupon{Scene: SceneVIP, Target: `{"groups":[4,5]}`}, 3, "month", CodeCouponNotApplicable, ReasonTargetMismatch},
		{"scene vip longs hit", &Coupon{Scene: SceneVIP, Target: `{"longs":["month","year"]}`}, 3, "month", "", ""},
		{"scene vip longs miss", &Coupon{Scene: SceneVIP, Target: `{"longs":["year"]}`}, 3, "month", CodeCouponNotApplicable, ReasonTargetMismatch},
		{"scene vip both hit", &Coupon{Scene: SceneVIP, Target: `{"groups":[3,4],"longs":["month"]}`}, 3, "month", "", ""},
		{"scene vip one dimension miss", &Coupon{Scene: SceneVIP, Target: `{"groups":[3],"longs":["year"]}`}, 3, "month", CodeCouponNotApplicable, ReasonTargetMismatch},
		{"scene recharge mismatch", &Coupon{Scene: SceneRecharge}, 3, "month", CodeCouponNotApplicable, ReasonSceneMismatch},
		{"scene empty mismatch", &Coupon{Scene: ""}, 3, "month", CodeCouponNotApplicable, ReasonSceneMismatch},
		{"malformed target unlimited", &Coupon{Scene: SceneVIP, Target: `{"groups":`}, 3, "month", "", ""},
		{"non-object target unlimited", &Coupon{Scene: SceneVIP, Target: `[1,2,3]`}, 3, "month", "", ""},
		{"missing keys unlimited", &Coupon{Scene: SceneVIP, Target: `{}`}, 3, "month", "", ""},
		{"groups string numbers coerced hit", &Coupon{Scene: SceneVIP, Target: `{"groups":["3","4"]}`}, 3, "month", "", ""},
		{"groups string numbers coerced miss", &Coupon{Scene: SceneVIP, Target: `{"groups":["3","4"]}`}, 5, "month", CodeCouponNotApplicable, ReasonTargetMismatch},
		{"numeric longs coerced hit", &Coupon{Scene: SceneVIP, Target: `{"longs":[1]}`}, 3, "1", "", ""},
		{"malformed groups key still gates longs", &Coupon{Scene: SceneVIP, Target: `{"groups":"3","longs":["month"]}`}, 3, "year", CodeCouponNotApplicable, ReasonTargetMismatch},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := UsableForVip(c.c, c.groupID, c.duration)
			if c.wantCode == "" {
				if err != nil {
					t.Fatalf("UsableForVip = %v, want nil", err)
				}
				return
			}
			if Code(err) != c.wantCode || Reason(err) != c.wantRsn {
				t.Fatalf("UsableForVip err = code %q reason %q, want code %q reason %q",
					Code(err), Reason(err), c.wantCode, c.wantRsn)
			}
		})
	}
}

func TestDecodeVipTarget(t *testing.T) {
	cases := []struct {
		name   string
		target string
		groups []int64
		longs  []string
	}{
		{"empty string", "", nil, nil},
		{"object both", `{"groups":[3,4],"longs":["month","year"]}`, []int64{3, 4}, []string{"month", "year"}},
		{"groups only", `{"groups":[5]}`, []int64{5}, nil},
		{"longs only", `{"longs":["day"]}`, nil, []string{"day"}},
		{"empty object", `{}`, nil, nil},
		{"empty arrays", `{"groups":[],"longs":[]}`, []int64{}, []string{}},
		{"malformed", `{`, nil, nil},
		{"non-object", `[1,2]`, nil, nil},
		{"groups string numbers coerced", `{"groups":["3","4"]}`, []int64{3, 4}, nil},
		{"groups floats truncated", `{"groups":[3.9]}`, []int64{3}, nil},
		{"longs numbers coerced", `{"longs":[1,2]}`, nil, []string{"1", "2"}},
		{"groups non-array keeps longs", `{"groups":"3","longs":["month"]}`, nil, []string{"month"}},
		{"groups null keeps longs", `{"groups":null,"longs":["month"]}`, nil, []string{"month"}},
		{"groups bool coerced", `{"groups":[true,false]}`, []int64{1, 0}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			groups, longs := decodeVipTarget(c.target)
			if !reflect.DeepEqual(groups, c.groups) || !reflect.DeepEqual(longs, c.longs) {
				t.Fatalf("decodeVipTarget(%q) = (%v, %v), want (%v, %v)",
					c.target, groups, longs, c.groups, c.longs)
			}
		})
	}
}

func TestCodeAndReason(t *testing.T) {
	if Code(ErrValidation) != CodeValidationFailed {
		t.Fatalf("Code(ErrValidation) = %q", Code(ErrValidation))
	}
	if Code(NotApplicable(ReasonMinPrice)) != CodeCouponNotApplicable {
		t.Fatalf("Code(NotApplicable(min_price)) = %q", Code(NotApplicable(ReasonMinPrice)))
	}
	if Reason(NotApplicable(ReasonZero)) != ReasonZero {
		t.Fatalf("Reason(NotApplicable(zero)) = %q", Reason(NotApplicable(ReasonZero)))
	}
	if Reason(ErrValidation) != "" {
		t.Fatalf("Reason(ErrValidation) = %q, want empty", Reason(ErrValidation))
	}
	if Code(nil) != "" {
		t.Fatalf("Code(nil) = %q, want empty", Code(nil))
	}
	if Reason(nil) != "" {
		t.Fatalf("Reason(nil) = %q, want empty", Reason(nil))
	}
}
