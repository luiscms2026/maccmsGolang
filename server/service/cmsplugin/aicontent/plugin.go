package aicontent

import (
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/hooks"
)

// Plugin is the compiled-in aicontent hook listener, implementing hooks.Plugin.
// It observes vod.before_save and never contributes to the payload (the plugin
// only queues a pending suggestion; the generated content is applied later by
// an explicit accept, never written back into this save).
//
// It mirrors v11 AicontentPlugin::handle(): only the vod.before_save hook point
// is handled; any other hook returns no contribution. An enqueue error
// (e.g. the daily budget rejection) is returned and isolated by the dispatcher,
// so the save is not blocked.
type Plugin struct {
	svc *Service
}

// NewPlugin returns a Plugin whose Handle delegates to svc. A nil svc yields a
// fully no-op plugin (disabled config + no-op repository and enqueuer).
func NewPlugin(svc *Service) *Plugin {
	if svc == nil {
		svc = New(nil, nil, nil)
	}
	return &Plugin{svc: svc}
}

// Slug implements hooks.Plugin.
func (p *Plugin) Slug() string { return "aicontent" }

// Hooks implements hooks.Plugin. It listens only on the vod.before_save hook
// point (v11 PluginRegistry::HOOK_VOD_BEFORE_SAVE).
func (p *Plugin) Hooks() []string { return []string{hooks.HookVodBeforeSave} }

// Handle implements hooks.Plugin. For vod.before_save it runs the missing-field
// decision and queues pending suggestions; the returned out map is always nil
// (no payload contribution) and drop is always false. A queuing error
// propagates and is isolated by the dispatcher (non-blocking hook). Any other
// hook point is a no-op.
func (p *Plugin) Handle(ctx context.Context, hook string, payload map[string]any) (map[string]any, bool, error) {
	if hook != hooks.HookVodBeforeSave {
		return nil, false, nil
	}
	return nil, false, p.svc.HandleVodBeforeSave(ctx, payload)
}
