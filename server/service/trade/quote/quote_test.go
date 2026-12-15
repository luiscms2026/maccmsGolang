package quote

import (
	"errors"
	"math"
	"testing"
)

func TestParse(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want int64
		ok   bool
	}{
		{"整数", "10", 1000, true},
		{"两位零", "10.00", 1000, true},
		{"一位小数", "12.5", 1250, true},
		{"两位小数", "12.50", 1250, true},
		{"带分", "0.07", 7, true},
		{"三位小数", "12.505", 0, false},
		{"负数", "-1", 0, false},
		{"科学计数法", "1e2", 0, false},
		{"空串", "", 0, false},
		{"只有点", "10.", 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := Parse(c.raw)
			if ok != c.ok || (ok && got != c.want) {
				t.Fatalf("Parse(%q) = (%d, %v), want (%d, %v)", c.raw, got, ok, c.want, c.ok)
			}
		})
	}
}

func TestToCents(t *testing.T) {
	cases := []struct {
		in   string
		want int64
	}{
		{"19.99", 1999},
		{"0.29", 29},
		// Go has no float input; the v11 float case toCents(0.1+0.2)==30 is the
		// exact-parse equivalent of the decimal string "0.3".
		{"0.3", 30},
		{"0.30", 30},
		{"19.999", 2000}, // rounds half up on the third decimal
		{"19.994", 1999},
		{"+5", 500},
		{"0", 0},
	}
	for _, c := range cases {
		t.Run(c.in, func(t *testing.T) {
			got, err := ToCents(c.in)
			if err != nil {
				t.Fatalf("ToCents(%q) error = %v", c.in, err)
			}
			if got != c.want {
				t.Fatalf("ToCents(%q) = %d, want %d", c.in, got, c.want)
			}
		})
	}
}

func TestToCentsRejectsInvalid(t *testing.T) {
	for _, in := range []string{"", "-1", "1e2", "10.", "12.5055abc"} {
		if _, err := ToCents(in); !errors.Is(err, ErrInvalidAmount) {
			t.Fatalf("ToCents(%q) error = %v, want ErrInvalidAmount", in, err)
		}
	}
}

func TestParseOverflow(t *testing.T) {
	// whole parses into int64 but whole×100 overflows; the exact int64 boundary
	// is the largest representable cents value (92233720368547758.07 元).
	for _, raw := range []string{
		"92233720368547758.08",
		"92233720368547759",
		"9223372036854775807",
		"9223372036854775808", // exceeds int64 before ×100
	} {
		if cents, ok := Parse(raw); ok {
			t.Fatalf("Parse(%q) = (%d, true), want overflow rejection", raw, cents)
		}
	}
	if cents, ok := Parse("92233720368547758.07"); !ok || cents != math.MaxInt64 {
		t.Fatalf("Parse(boundary) = (%d, %v), want (%d, true)", cents, ok, math.MaxInt64)
	}
}

func TestToCentsOverflow(t *testing.T) {
	for _, in := range []string{
		"92233720368547758.08",
		"92233720368547759",
		"9223372036854775807",
		"9223372036854775808",
	} {
		if _, err := ToCents(in); !errors.Is(err, ErrInvalidAmount) {
			t.Fatalf("ToCents(%q) error = %v, want ErrInvalidAmount", in, err)
		}
	}
	if got, err := ToCents("92233720368547758.07"); err != nil || got != math.MaxInt64 {
		t.Fatalf("ToCents(boundary) = (%d, %v), want (%d, nil)", got, err, math.MaxInt64)
	}
}

func TestFromCents(t *testing.T) {
	cases := []struct {
		in   int64
		want string
	}{
		{1050, "10.5"},
		{1000, "10"},
		{1005, "10.05"},
		{7, "0.07"},
		{0, "0"},
	}
	for _, c := range cases {
		if got := FromCents(c.in); got != c.want {
			t.Fatalf("FromCents(%d) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestFormatCents(t *testing.T) {
	cases := []struct {
		in   int64
		want string
	}{
		{1000, "10.00"},
		{1050, "10.50"},
		{1005, "10.05"},
		{7, "0.07"},
		{0, "0.00"},
	}
	for _, c := range cases {
		if got := FormatCents(c.in); got != c.want {
			t.Fatalf("FormatCents(%d) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestNormalize(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"20.00", "20"},
		{"19.90", "19.9"},
		{"19.99", "19.99"},
		{"19.999", "20"},
	}
	for _, c := range cases {
		t.Run(c.in, func(t *testing.T) {
			got, err := Normalize(c.in)
			if err != nil {
				t.Fatalf("Normalize(%q) error = %v", c.in, err)
			}
			if got != c.want {
				t.Fatalf("Normalize(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func TestNormalizeRejectsInvalid(t *testing.T) {
	if _, err := Normalize("10."); !errors.Is(err, ErrInvalidAmount) {
		t.Fatalf("Normalize(\"10.\") error = %v, want ErrInvalidAmount", err)
	}
}

func TestQuote(t *testing.T) {
	cases := []struct {
		name        string
		amountCents int64
		scale       int64
		minCents    int64
		wantPoints  int64
		wantPrice   string
		wantErr     bool
	}{
		{"10元×scale100", 1000, 100, 100, 1000, "10", false},
		{"10元×scale10", 1000, 10, 0, 100, "10", false},
		{"10.5元×scale10", 1050, 10, 0, 105, "10.5", false},
		{"0.07元×scale1", 7, 1, 0, 0, "0.07", false},
		{"分数点截断0.34×3", 34, 3, 0, 1, "0.34", false},
		{"分数点截断0.33×3", 33, 3, 0, 0, "0.33", false},
		{"等于最低额", 500, 100, 500, 500, "5", false},
		{"低于最低额", 400, 100, 500, 0, "", true},
		{"无最低额不校验", 50, 10, 0, 5, "0.5", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			q, err := Quote(c.amountCents, c.scale, c.minCents)
			if c.wantErr {
				if !errors.Is(err, ErrValidationFailed) {
					t.Fatalf("Quote(%d, %d, %d) error = %v, want ErrValidationFailed", c.amountCents, c.scale, c.minCents, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Quote(%d, %d, %d) error = %v", c.amountCents, c.scale, c.minCents, err)
			}
			if q.Points != c.wantPoints || q.Price != c.wantPrice || q.AmountCents != c.amountCents {
				t.Fatalf("Quote(%d, %d, %d) = %+v, want points=%d price=%q amount=%d",
					c.amountCents, c.scale, c.minCents, q, c.wantPoints, c.wantPrice, c.amountCents)
			}
		})
	}
}

func TestQuotePointsOverflow(t *testing.T) {
	if _, err := Quote(math.MaxInt64, 2, 0); !errors.Is(err, ErrPointsOverflow) {
		t.Fatalf("Quote(MaxInt64, 2, 0) error = %v, want ErrPointsOverflow", err)
	}
	// scale=1 with the maximum cents does not overflow: points = MaxInt64/100.
	q, err := Quote(math.MaxInt64, 1, 0)
	if err != nil {
		t.Fatalf("Quote(MaxInt64, 1, 0) error = %v", err)
	}
	if q.Points != math.MaxInt64/100 {
		t.Fatalf("points = %d, want %d", q.Points, math.MaxInt64/100)
	}
}

func TestCode(t *testing.T) {
	if got := Code(ErrValidationFailed); got != CodeValidationFailed {
		t.Fatalf("Code(ErrValidationFailed) = %q, want %q", got, CodeValidationFailed)
	}
	if got := Code(errors.New("other")); got != "" {
		t.Fatalf("Code(other) = %q, want empty", got)
	}
	if got := Code(nil); got != "" {
		t.Fatalf("Code(nil) = %q, want empty", got)
	}
}
