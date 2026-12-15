package lifecycle

import "github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/hooks"

// Registry is the compile-time registry of built-in plugins, keyed by slug. It
// mirrors v11 PluginRegistry::PLUGINS with the three fixture slugs
// (demo/demo-second/demo-bad-hook) excluded, leaving the seven business
// plugins: adminloginbg, aicontent, aivideo, kanjutheme, lulutheme, mpt,
// socialws. The registry is data only — it does not scan directories or load
// code, matching v11's "静态注册表" decision.
type Registry struct {
	bySlug map[string]*Plugin
	order  []string
}

// NewRegistry builds a Registry from the given plugins. Plugins are indexed by
// slug; the declaration order is preserved for Slugs.
func NewRegistry(plugins ...*Plugin) *Registry {
	r := &Registry{
		bySlug: make(map[string]*Plugin, len(plugins)),
		order:  make([]string, 0, len(plugins)),
	}
	for _, p := range plugins {
		if _, dup := r.bySlug[p.Slug]; dup {
			continue
		}
		r.bySlug[p.Slug] = p
		r.order = append(r.order, p.Slug)
	}
	return r
}

// Get returns the plugin with the given slug.
func (r *Registry) Get(slug string) (*Plugin, bool) {
	p, ok := r.bySlug[slug]
	return p, ok
}

// Has reports whether the slug is registered.
func (r *Registry) Has(slug string) bool {
	_, ok := r.bySlug[slug]
	return ok
}

// Slugs returns the registered slugs in declaration order.
func (r *Registry) Slugs() []string {
	return append([]string(nil), r.order...)
}

// Builtin returns the registry of the seven built-in business plugins.
func Builtin() *Registry {
	return NewRegistry(
		&Plugin{
			Slug:           "socialws",
			Name:           "实时社交推送（socialws）",
			Version:        "1.0.0",
			Author:         "cmsai",
			Hooks:          []string{hooks.HookSseBeforePublish},
			MigrationsPath: "plugin/socialws/migrations",
		},
		&Plugin{
			Slug:           "adminloginbg",
			Name:           "后台登录背景",
			Version:        "1.0.0",
			Author:         "cmsai",
			Hooks:          []string{hooks.HookAdminLoginPageData},
			MigrationsPath: "plugin/adminloginbg/migrations",
		},
		&Plugin{
			Slug:           "aicontent",
			Name:           "AI 内容生成",
			Version:        "1.0.0",
			Author:         "cmsai",
			Hooks:          []string{hooks.HookVodBeforeSave},
			MigrationsPath: "plugin/aicontent/migrations",
		},
		&Plugin{
			Slug:           "mpt",
			Name:           "会员付费点播（mpt）",
			Version:        "1.0.0",
			Author:         "cmsai",
			Hooks:          []string{hooks.HookVodDetailOutput, hooks.HookOrderAfterPay},
			MigrationsPath: "plugin/mpt/migrations",
		},
		&Plugin{
			Slug:           "aivideo",
			Name:           "AI 短视频",
			Version:        "1.0.0",
			Author:         "MagicBlack",
			Hooks:          []string{},
			MigrationsPath: "plugin/aivideo/migrations",
		},
		&Plugin{
			Slug:           "kanjutheme",
			Name:           "Kanju 主题配套路由",
			Version:        "1.0.0",
			Author:         "maccmsAI",
			Hooks:          []string{},
			MigrationsPath: "plugin/kanjutheme/migrations",
		},
		&Plugin{
			Slug:           "lulutheme",
			Name:           "Lulu 主题配套",
			Version:        "1.0.0",
			Author:         "maccmsAI",
			Hooks:          []string{},
			MigrationsPath: "plugin/lulutheme/migrations",
		},
	)
}
