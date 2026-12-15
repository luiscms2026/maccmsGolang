package versionledger

import "testing"

// TestValidateRejectsDuplicateAndOutOfOrder locks the list-level rejection
// guarantees: duplicate versions and non-ascending order are rejected before
// any storage is touched.
func TestValidateRejectsDuplicateAndOutOfOrder(t *testing.T) {
	cases := []struct {
		name string
		list []Migration
		want string
	}{
		{
			name: "duplicate version",
			list: []Migration{{Version: 1, Name: "a"}, {Version: 1, Name: "b"}},
			want: Code(ErrDuplicateVersion),
		},
		{
			name: "out of order list",
			list: []Migration{{Version: 2, Name: "b"}, {Version: 1, Name: "a"}},
			want: Code(ErrOutOfOrder),
		},
		{
			name: "non positive version",
			list: []Migration{{Version: 0, Name: "a"}},
			want: Code(ErrInvalidVersion),
		},
		{
			name: "negative version",
			list: []Migration{{Version: -3, Name: "a"}},
			want: Code(ErrInvalidVersion),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := Validate(tc.list)
			if err == nil {
				t.Fatalf("Validate(%v) = nil, want %s", tc.list, tc.want)
			}
			if got := Code(err); got != tc.want {
				t.Fatalf("Code(Validate) = %q, want %q (err=%v)", got, tc.want, err)
			}
		})
	}
}

// TestValidateAcceptsAscendingUnique locks the happy path.
func TestValidateAcceptsAscendingUnique(t *testing.T) {
	if err := Validate([]Migration{
		{Version: 1, Name: "core"},
		{Version: 2, Name: "audit"},
		{Version: 10, Name: "indexes"},
	}); err != nil {
		t.Fatalf("Validate(ascending unique) = %v, want nil", err)
	}
}

// TestCodeMatchesSentinelWithoutWrap locks the Code helper's sentinel mapping.
func TestCodeMatchesSentinelWithoutWrap(t *testing.T) {
	if Code(ErrOutOfOrder) != "migration_out_of_order" {
		t.Fatalf("Code(ErrOutOfOrder) = %q", Code(ErrOutOfOrder))
	}
	if Code(nil) != "" {
		t.Fatalf("Code(nil) = %q, want empty", Code(nil))
	}
}
