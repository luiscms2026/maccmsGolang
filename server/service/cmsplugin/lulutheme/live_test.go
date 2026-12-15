package lulutheme

import "testing"

func TestLiveEnabledCoercion(t *testing.T) {
	enabled := []any{
		nil, // missing key -> default true
		true,
		int(1), int8(1), int16(1), int32(1), int64(1),
		uint(1), uint8(1), uint16(1), uint32(1), uint64(1),
		"1",
	}
	disabled := []any{
		false,
		int(0), int(-1), int(2), int8(0), int64(-1),
		uint(0), uint8(2), uint64(2),
		"0", "", "true", "yes", " 1", "1.0",
		float64(1), float32(1), // strict: float 1.0 does not enable (PHP 1.0 !== 1)
		[]string{"1"},
		map[string]any{"live_enabled": true},
		struct{}{},
	}

	for _, raw := range enabled {
		if !LiveEnabled(raw) {
			t.Errorf("LiveEnabled(%#v) = false, want true", raw)
		}
	}
	for _, raw := range disabled {
		if LiveEnabled(raw) {
			t.Errorf("LiveEnabled(%#v) = true, want false", raw)
		}
	}
}

func TestLiveNavForSeparation(t *testing.T) {
	// Toggling the switch off hides the nav entry but keeps the route.
	off := LiveNavFor(false)
	if off.Show {
		t.Fatalf("LiveNavFor(false).Show = true, want false")
	}
	if off.Route != "/live" {
		t.Fatalf("LiveNavFor(false).Route = %q, want %q", off.Route, "/live")
	}

	// Missing config (nil) defaults to enabled.
	def := LiveNavFor(nil)
	if !def.Show {
		t.Fatalf("LiveNavFor(nil).Show = false, want true (default)")
	}
	if def.Route != "/live" {
		t.Fatalf("LiveNavFor(nil).Route = %q, want %q", def.Route, "/live")
	}

	// Explicitly enabled keeps both.
	on := LiveNavFor("1")
	if !on.Show || on.Route != "/live" {
		t.Fatalf("LiveNavFor(%q) = %+v, want {Show:true Route:%q}", "1", on, "/live")
	}
}

func TestConstants(t *testing.T) {
	if KeyLiveEnabled != "live_enabled" {
		t.Fatalf("KeyLiveEnabled = %q, want %q", KeyLiveEnabled, "live_enabled")
	}
	if !DefaultLiveEnabled {
		t.Fatalf("DefaultLiveEnabled = false, want true")
	}
}
