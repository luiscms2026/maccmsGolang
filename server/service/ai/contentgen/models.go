package contentgen

// modelsCatalog ports v11 AiContentChannel::MODELS (v10 each model class's
// getAvailableModels), provider → ordered id/name list. It backs the Models
// method (GET /admin/ai/content/models). The display names are verbatim from
// v10 and are returned unchanged; the ids are the model strings a configured
// channel would send upstream.
var modelsCatalog = map[string][]Model{
	"claude": {
		{ID: "claude-opus-4-6", Name: "Claude Opus 4.6 (Most powerful)"},
		{ID: "claude-sonnet-4-6", Name: "Claude Sonnet 4.6 (Balanced)"},
		{ID: "claude-haiku-4-5-20251001", Name: "Claude Haiku 4.5 (Fast & cheap)"},
	},
	"openai": {
		{ID: "gpt-4o", Name: "GPT-4o (Latest)"},
		{ID: "gpt-4o-mini", Name: "GPT-4o Mini (Fast)"},
		{ID: "gpt-4-turbo", Name: "GPT-4 Turbo"},
		{ID: "gpt-3.5-turbo", Name: "GPT-3.5 Turbo (Economical)"},
	},
	"gemini": {
		{ID: "gemini-2.0-flash", Name: "Gemini 2.0 Flash (Fast)"},
		{ID: "gemini-1.5-pro", Name: "Gemini 1.5 Pro (Powerful)"},
		{ID: "gemini-1.5-flash", Name: "Gemini 1.5 Flash (Economical)"},
	},
	"deepseek": {
		{ID: "deepseek-chat", Name: "DeepSeek Chat (V3)"},
		{ID: "deepseek-reasoner", Name: "DeepSeek Reasoner (R1)"},
	},
	"qwen": {
		{ID: "qwen-max", Name: "Qwen Max (Most powerful)"},
		{ID: "qwen-plus", Name: "Qwen Plus (Balanced)"},
		{ID: "qwen-turbo", Name: "Qwen Turbo (Fast)"},
		{ID: "qwen-long", Name: "Qwen Long (Long context)"},
	},
	"glm": {
		{ID: "glm-4-plus", Name: "GLM-4 Plus (Most powerful)"},
		{ID: "glm-4", Name: "GLM-4"},
		{ID: "glm-4-flash", Name: "GLM-4 Flash (Free tier)"},
		{ID: "glm-4-air", Name: "GLM-4 Air (Cost-effective)"},
	},
}

// Models returns the provider's model catalog, or ErrValidation when provider
// is not one of the six v10 providers (v11 AiContentProviderService::models).
func (s *Service) Models(provider string) ([]Model, error) {
	items, ok := modelsCatalog[provider]
	if !ok {
		return nil, ErrValidation
	}
	// Defensive copy so callers cannot mutate the shared catalog.
	out := make([]Model, len(items))
	copy(out, items)
	return out, nil
}
