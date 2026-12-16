package driver

// Registered driver codes (v11 AiDriverRegistry). config.ai.driver must be one
// of these; an unregistered code is rejected as ai_driver_invalid before any
// call is made (the production caller re-checks via IsRegistered, mirroring
// AiJobService::enqueue's defensive re-check). Only the OpenAI-compatible code
// has a production implementation today; anthropic and gemini are registered
// but not yet implemented (their streaming/tool shapes differ), so callers
// must downgrade per Capabilities.
const (
	// DriverOpenAICompatible is the OpenAI-compatible chat/completions HTTP
	// JSON shape (v11 AiDriverRegistry::DRIVER_OPENAI_COMPATIBLE).
	DriverOpenAICompatible = "openai_compatible"
	// DriverAnthropic is registered but not implemented (v11 DRIVER_ANTHROPIC).
	DriverAnthropic = "anthropic"
	// DriverGemini is registered but not implemented (v11 DRIVER_GEMINI).
	DriverGemini = "gemini"
)

// RegisteredDrivers is the v11 AiDriverRegistry::DRIVERS list, in registration
// order.
var RegisteredDrivers = []string{
	DriverOpenAICompatible,
	DriverAnthropic,
	DriverGemini,
}

// Capability is one driver's capability bits (v11 AiDriverRegistry::CAPABILITIES
// value): Stream = implements StreamingDriver.Stream; Tools = the request may
// carry tools/tool turns and the response may yield tool_calls.
type Capability struct {
	Stream bool
	Tools  bool
}

// Capabilities mirrors v11 AiDriverRegistry::CAPABILITIES (issue #1176): only
// the OpenAI-compatible driver supports streaming and tools. Anthropic and
// Gemini are registered but not implemented, so both capabilities are false
// and callers must downgrade (no tools, non-streaming Complete) rather than
// silently drop them.
var Capabilities = map[string]Capability{
	DriverOpenAICompatible: {Stream: true, Tools: true},
	DriverAnthropic:        {Stream: false, Tools: false},
	DriverGemini:           {Stream: false, Tools: false},
}

// IsRegistered reports whether driver is one of the registered codes (v11
// AiDriverRegistry::isRegistered). It never derives a class/type name from the
// code — the caller selects the implementation from the fixed registry, so an
// attacker-supplied value cannot name an arbitrary class.
func IsRegistered(driver string) bool {
	for _, d := range RegisteredDrivers {
		if d == driver {
			return true
		}
	}
	return false
}

// SupportsStreaming reports whether the driver implements streaming (v11
// AiDriverRegistry::supportsStreaming). Unknown drivers report false.
func SupportsStreaming(driver string) bool {
	return Capabilities[driver].Stream
}

// SupportsTools reports whether the driver supports tools/tool calls (v11
// AiDriverRegistry::supportsTools). Unknown drivers report false.
func SupportsTools(driver string) bool {
	return Capabilities[driver].Tools
}
