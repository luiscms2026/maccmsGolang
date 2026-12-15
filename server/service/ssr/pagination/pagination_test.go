package pagination

import "testing"

// TestValidatePage mirrors the v11 `page` rule `integer|egt:1|elt:PAGE_MAX`
// (PaginationValidateTest and PageUpperBoundIssue1249HttpTest): PAGE_MAX itself
// is accepted, PAGE_MAX+1 and below 1 are rejected.
func TestValidatePage(t *testing.T) {
	tests := []struct {
		name  string
		page  int
		valid bool
	}{
		{"first page", 1, true},
		{"PageMax accepted", PageMax, true},
		{"PageMax-1 accepted", PageMax - 1, true},
		{"zero rejected", 0, false},
		{"negative rejected", -1, false},
		{"PageMax+1 rejected", PageMax + 1, false},
		{"beyond total pages but not overflow", 99999999, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidatePage(tt.page)
			if (err == nil) != tt.valid {
				t.Fatalf("ValidatePage(%d) err=%v, want valid=%v", tt.page, err, tt.valid)
			}
		})
	}
}

// TestValidatePerPage mirrors the v11 `per_page` rule `integer|between:1,100`.
func TestValidatePerPage(t *testing.T) {
	tests := []struct {
		name    string
		perPage int
		valid   bool
	}{
		{"lower bound", 1, true},
		{"default", 20, true},
		{"upper bound", 100, true},
		{"zero rejected", 0, false},
		{"negative rejected", -5, false},
		{"upper bound+1 rejected", 101, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidatePerPage(tt.perPage)
			if (err == nil) != tt.valid {
				t.Fatalf("ValidatePerPage(%d) err=%v, want valid=%v", tt.perPage, err, tt.valid)
			}
		})
	}
}

// TestValidate checks the combined page+per_page validation order.
func TestValidate(t *testing.T) {
	if err := Validate(1, 20); err != nil {
		t.Fatalf("Validate(1,20) = %v, want nil", err)
	}
	if err := Validate(0, 20); err == nil {
		t.Fatal("Validate(0,20) = nil, want page rejection")
	}
	if err := Validate(1, 101); err == nil {
		t.Fatal("Validate(1,101) = nil, want per_page rejection")
	}
}

// TestAssertPageWithinMax mirrors Pagination::assertPageWithinMax: only the
// upper bound is checked; values at or below 1 are the caller's concern.
func TestAssertPageWithinMax(t *testing.T) {
	for _, page := range []int{0, 1, -1, PageMax} {
		if err := AssertPageWithinMax(page); err != nil {
			t.Fatalf("AssertPageWithinMax(%d) = %v, want nil (only > PageMax rejects)", page, err)
		}
	}
	if err := AssertPageWithinMax(PageMax + 1); err == nil {
		t.Fatal("AssertPageWithinMax(PageMax+1) = nil, want rejection")
	}
}

// TestParsePage mirrors the wire-level overflow boundary from
// PageUpperBoundIssue1249HttpTest: integers beyond int range must be rejected,
// never truncated, and the PAGE_MAX boundary is inclusive.
func TestParsePage(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    int
		wantErr bool
	}{
		{"plain page", "1", 1, false},
		{"leading zeros accepted like PHP is_numeric", "007", 7, false},
		{"PageMax accepted", "1000000000", PageMax, false},
		{"PageMax+1 rejected", "1000000001", 0, true},
		{"zero rejected", "0", 0, true},
		{"negative rejected", "-1", 0, true},
		{"beyond total pages but not overflow", "99999999", 99999999, false},
		{"int64-range value over PageMax", "461168601842738792", 0, true},
		{"beyond int range rejected not truncated", "99999999999999999999", 0, true},
		{"empty rejected", "", 0, true},
		{"non numeric rejected", "abc", 0, true},
		{"fraction rejected", "1.5", 0, true},
		{"exponent rejected", "1e2", 0, true},
		{"surrounding whitespace rejected", " 1", 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParsePage(tt.raw)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ParsePage(%q) err=%v, wantErr=%v", tt.raw, err, tt.wantErr)
			}
			if err == nil && got != tt.want {
				t.Fatalf("ParsePage(%q) = %d, want %d", tt.raw, got, tt.want)
			}
		})
	}
}

// TestParsePerPage mirrors the per_page range [1,100] at the string boundary.
func TestParsePerPage(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    int
		wantErr bool
	}{
		{"default", "20", 20, false},
		{"lower bound", "1", 1, false},
		{"upper bound", "100", 100, false},
		{"upper bound+1 rejected", "101", 0, true},
		{"zero rejected", "0", 0, true},
		{"negative rejected", "-1", 0, true},
		{"non numeric rejected", "abc", 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParsePerPage(tt.raw)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ParsePerPage(%q) err=%v, wantErr=%v", tt.raw, err, tt.wantErr)
			}
			if err == nil && got != tt.want {
				t.Fatalf("ParsePerPage(%q) = %d, want %d", tt.raw, got, tt.want)
			}
		})
	}
}

// TestParsePageSegment mirrors the `[1-9]\d{0,8}` article reading-page route
// pattern: 1..9 digits, no leading zero, and 999999999 (9 digits) is the last
// accepted value — 1000000000 (10 digits) falls through to 404.
func TestParsePageSegment(t *testing.T) {
	tests := []struct {
		name    string
		segment string
		want    int
		ok      bool
	}{
		{"single digit", "1", 1, true},
		{"two digits", "10", 10, true},
		{"nine digits max", "999999999", 999999999, true},
		{"eight digits", "99999999", 99999999, true},
		{"empty rejected", "", 0, false},
		{"zero rejected", "0", 0, false},
		{"leading zero rejected", "01", 0, false},
		{"ten digits rejected", "1000000000", 0, false},
		{"beyond int rejected", "99999999999999999999", 0, false},
		{"sign rejected", "-1", 0, false},
		{"plus sign rejected", "+1", 0, false},
		{"fraction rejected", "1.5", 0, false},
		{"non numeric rejected", "abc", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := ParsePageSegment(tt.segment)
			if ok != tt.ok {
				t.Fatalf("ParsePageSegment(%q) ok=%v, want %v", tt.segment, ok, tt.ok)
			}
			if ok && got != tt.want {
				t.Fatalf("ParsePageSegment(%q) = %d, want %d", tt.segment, got, tt.want)
			}
		})
	}
}

// TestPageMaxPerPageNoOverflow pins the issue #1249 rationale in Go terms:
// (PageMax-1)*PerPageMax must stay well within the platform int so the
// offset calculation can never overflow. This is the exact bound the v11
// PaginationValidateTest asserts for PHP.
func TestPageMaxPerPageNoOverflow(t *testing.T) {
	product := (PageMax - 1) * PerPageMax
	if product != 99999999900 {
		t.Fatalf("(PageMax-1)*PerPageMax = %d, want 99999999900 (no int overflow)", product)
	}
}

// TestCode ensures every rejection maps to the single v11 machine code.
func TestCode(t *testing.T) {
	if Code(ErrValidationFailed) != "validation_failed" {
		t.Fatalf("Code(ErrValidationFailed) = %q, want validation_failed", Code(ErrValidationFailed))
	}
	if Code(nil) != "" {
		t.Fatalf("Code(nil) = %q, want empty", Code(nil))
	}
}
