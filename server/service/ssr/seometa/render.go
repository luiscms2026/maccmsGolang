package seometa

import "strings"

// RenderTemplate mirrors v11 SeoTemplateRenderer::render(): a pure strtr()
// byte-level substitution of every `{key}` token in the template with its
// value. No template engine, no code execution — whitelist validation happens
// at config-save time (out of scope here). Values whose key has no placeholder
// in the template, and placeholders with no value, are both left untouched/
// unused, exactly like strtr(array).
func RenderTemplate(template string, values map[string]string) string {
	if template == "" || len(values) == 0 {
		return template
	}
	pairs := make([]string, 0, len(values)*2)
	for key, value := range values {
		pairs = append(pairs, "{"+key+"}", value)
	}
	return strings.NewReplacer(pairs...).Replace(template)
}
