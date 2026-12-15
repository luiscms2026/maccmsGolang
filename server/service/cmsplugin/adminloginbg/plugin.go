package adminloginbg

import (
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/hooks"
)

// Plugin is the compiled-in adminloginbg hook listener, implementing
// hooks.Plugin. It contributes the background-image data under the
// `ext.adminloginbg` key of the admin login-page payload, using the same
// Present strategy as `GET /api/admin-login-bg`.
//
// It mirrors v11 AdminLoginBgPlugin::handle(): the contribution is appended to
// the existing `ext` map with a shallow merge, so a previous listener's `ext`
// keys are preserved rather than overwritten. Only the admin.login_page.data
// hook point is handled; any other hook returns no contribution.
type Plugin struct {
	present func(ctx context.Context) (Result, error)
}

// NewPlugin returns a Plugin whose Handle calls present on every matching hook.
// A nil present yields an empty result (images: []), never an error.
func NewPlugin(present func(ctx context.Context) (Result, error)) *Plugin {
	if present == nil {
		present = func(context.Context) (Result, error) { return Result{Images: []Image{}}, nil }
	}
	return &Plugin{present: present}
}

// Slug implements hooks.Plugin.
func (p *Plugin) Slug() string { return "adminloginbg" }

// Hooks implements hooks.Plugin. It listens only on the admin login-page data
// hook point (v11 PluginRegistry::HOOK_ADMIN_LOGIN_PAGE_DATA).
func (p *Plugin) Hooks() []string { return []string{hooks.HookAdminLoginPageData} }

// Handle implements hooks.Plugin. For the admin login-page data hook it
// computes the background images and merges them into the payload's `ext` map
// under `adminloginbg`, preserving every key a previous listener has already
// written. The drop flag is always false; a Present error propagates and is
// isolated by the dispatcher (non-blocking hook).
func (p *Plugin) Handle(ctx context.Context, hook string, payload map[string]any) (map[string]any, bool, error) {
	if hook != hooks.HookAdminLoginPageData {
		return nil, false, nil
	}

	res, err := p.present(ctx)
	if err != nil {
		return nil, false, err
	}

	existing := extMap(payload["ext"])
	data := map[string]any{"images": res.Images}
	return map[string]any{"ext": mergeExt(existing, "adminloginbg", data)}, false, nil
}

// extMap returns the payload's ext value as a map, treating any non-map value
// as empty (v11 `is_array($payload['ext'] ?? null) ? $payload['ext'] : []`).
func extMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

// mergeExt returns a new map containing every key of existing plus key:val,
// mirroring v11 `array_merge($existingExt, ['adminloginbg' => $data])`. It
// never mutates existing and never drops a previously written key.
func mergeExt(existing map[string]any, key string, val any) map[string]any {
	out := make(map[string]any, len(existing)+1)
	for k, v := range existing {
		out[k] = v
	}
	out[key] = val
	return out
}
