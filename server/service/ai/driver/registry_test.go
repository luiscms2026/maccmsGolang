package driver

import "testing"

func TestRegistryIsRegistered(t *testing.T) {
	for _, d := range []string{DriverOpenAICompatible, DriverAnthropic, DriverGemini} {
		if !IsRegistered(d) {
			t.Errorf("IsRegistered(%q) = false, want true", d)
		}
	}

	for _, d := range []string{"", "openai", "gpt-4", "OpenAI_COMPATIBLE", " foo "} {
		if IsRegistered(d) {
			t.Errorf("IsRegistered(%q) = true, want false", d)
		}
	}
}

func TestRegistryCapabilities(t *testing.T) {
	cases := []struct {
		driver string
		stream bool
		tools  bool
	}{
		{DriverOpenAICompatible, true, true},
		{DriverAnthropic, false, false},
		{DriverGemini, false, false},
		// Unknown drivers have no capabilities.
		{"does_not_exist", false, false},
		{"", false, false},
	}
	for _, c := range cases {
		if got := SupportsStreaming(c.driver); got != c.stream {
			t.Errorf("SupportsStreaming(%q) = %v, want %v", c.driver, got, c.stream)
		}
		if got := SupportsTools(c.driver); got != c.tools {
			t.Errorf("SupportsTools(%q) = %v, want %v", c.driver, got, c.tools)
		}
	}
}

func TestCapabilitiesMirrorRegistry(t *testing.T) {
	// Every registered driver must have an explicit capability entry, and every
	// capability entry must name a registered driver.
	if len(Capabilities) != len(RegisteredDrivers) {
		t.Fatalf("Capabilities has %d entries, RegisteredDrivers has %d; they must mirror 1:1", len(Capabilities), len(RegisteredDrivers))
	}
	for _, d := range RegisteredDrivers {
		if _, ok := Capabilities[d]; !ok {
			t.Errorf("Capabilities missing entry for registered driver %q", d)
		}
	}
	for d := range Capabilities {
		if !IsRegistered(d) {
			t.Errorf("Capabilities has entry for unregistered driver %q", d)
		}
	}
}
