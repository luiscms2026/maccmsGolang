package options

import (
	"context"
	"errors"
	"testing"
)

// TestD01 is the D01 domain entry for the options dictionary slice. It
// aggregates the acceptance assertions under the project's domain test name so
// `go test -run '^TestD01$'` runs real cases (no zero-test pass).
//
// The acceptance assertions (issues.md D01 / inventory.json D01.gaps[7]) are:
//   - PUT /admin/options/{key} with a duplicate-element array → 422
//     validation_failed;
//   - GET/PUT /admin/options/{key} for an unknown key → 404 not_found.
//
// This package is the service slice only (HTTP mounting belongs to the
// integrator), so the assertions are verified at the service boundary via the
// sentinel errors and the machine codes the HTTP adapter maps 1:1 to those
// statuses.
func TestD01(t *testing.T) {
	t.Run("G05_duplicate_elements_validation_failed", func(t *testing.T) {
		svc, _ := newSvc()
		if _, err := svc.Update(context.Background(), "vod_year", []string{"2024"}); err != nil {
			t.Fatalf("seed: %v", err)
		}
		_, err := svc.Update(context.Background(), "vod_year", []string{"2025", "2025"})
		if !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("duplicate array must fail with ErrValidationFailed, got %v", err)
		}
		if Code(err) != CodeValidationFailed {
			t.Fatalf("duplicate array must map to %q, got %q", CodeValidationFailed, Code(err))
		}
	})

	t.Run("unknown_key_not_found", func(t *testing.T) {
		svc, _ := newSvc()
		for _, op := range []func() error{
			func() error {
				_, err := svc.Get(context.Background(), "unknown_key")
				return err
			},
			func() error {
				_, err := svc.Update(context.Background(), "unknown_key", []string{"x"})
				return err
			},
		} {
			err := op()
			if !errors.Is(err, ErrUnknownKey) {
				t.Fatalf("unknown key must fail with ErrUnknownKey, got %v", err)
			}
			if Code(err) != CodeNotFound {
				t.Fatalf("unknown key must map to %q, got %q", CodeNotFound, Code(err))
			}
		}
	})

	t.Run("positive_round_trip", func(t *testing.T) {
		svc, _ := newSvc()
		in := []string{" 2025 ", "2024"}
		got, err := svc.Update(context.Background(), "vod_year", in)
		if err != nil {
			t.Fatalf("Update: %v", err)
		}
		if got[0] != "2025" || got[1] != "2024" {
			t.Fatalf("expected trimmed values, got %v", got)
		}
		stored, err := svc.Get(context.Background(), "vod_year")
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if len(stored) != 2 || stored[0] != "2025" || stored[1] != "2024" {
			t.Fatalf("expected persisted [2025 2024], got %v", stored)
		}
	})
}
