package themepreset

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/pagebuilder"
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/themedesign"
)

// Result is the CreateFromPreset payload, mirroring v11 createFromPreset's
// return shape {dir, new_theme, version, history_ts}. NewTheme is the same as
// Dir (the freshly cloned package); it is kept as a distinct field so the HTTP
// adapter can serialise the v11 wire shape without extra mapping.
type Result struct {
	Dir       string
	NewTheme  string
	Version   string
	HistoryTS string
}

// Service implements CreateFromPreset: clone the Page Builder scaffold into a
// brand-new theme package and write it to object storage.
type Service struct {
	store   storage.ObjectStore
	cloner  themedesign.Cloner
	presets *pagebuilder.PresetApplier
	now     func() time.Time
}

// Option configures a Service.
type Option func(*Service)

// WithCloner injects the package version writer (default: a
// storage.Service-backed scaffold cloner — the fresh-scaffold write, i.e. the
// objectStoreCloner.Clone(ctx, "", target, files, provenance) shape). The
// integrator wires the production themedesign objectStoreCloner here.
func WithCloner(c themedesign.Cloner) Option { return func(s *Service) { s.cloner = c } }

// WithPresetApplier injects the scaffold materialiser (default:
// pagebuilder.NewPresetApplier(nil) — RebaseChanges does not need a
// PackageWriter).
func WithPresetApplier(p *pagebuilder.PresetApplier) Option {
	return func(s *Service) { s.presets = p }
}

// WithClock injects the time source (default: time.Now).
func WithClock(now func() time.Time) Option { return func(s *Service) { s.now = now } }

// New returns a Service backed by store. Production wires the D16a object
// storage and the themedesign objectStoreCloner; the default scaffold cloner
// writes through storage.Service against the same store.
func New(store storage.ObjectStore, opts ...Option) *Service {
	s := &Service{
		store:   store,
		cloner:  scaffoldCloner{svc: storage.New(store)},
		presets: pagebuilder.NewPresetApplier(nil),
		now:     time.Now,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// scaffoldCloner is the default Cloner for a fresh scaffold: it writes files as
// a brand-new version of targetDir and switches current.json last, without
// reading any source package (the scaffold already carries the full starter kit
// produced by PresetApplier.RebaseChanges). It is the objectStoreCloner.Clone
// shape specialised to an empty source.
type scaffoldCloner struct{ svc *storage.Service }

// Clone implements themedesign.Cloner.
func (c scaffoldCloner) Clone(ctx context.Context, _ string, targetDir string, files map[string]string, provenance map[string]any) (*string, error) {
	version, err := c.svc.InstallMarketVersion(ctx, targetDir, files, provenance)
	if err != nil {
		return nil, err
	}
	if err := c.svc.SetCurrent(ctx, targetDir, version); err != nil {
		return nil, err
	}
	return &version, nil
}

// CreateFromPreset clones the Page Builder scaffold into a brand-new theme
// package (v11 ThemeDesignService::createFromPreset). It validates the new dir
// name (lowercase, /^[a-z][a-z0-9_-]{1,31}$/, not a reserved dir, not an
// existing dir) and the non-empty name before writing anything; a clone failure
// leaves no draft.json / published.json / history snapshot; the source package
// is never read or modified.
func (s *Service) CreateFromPreset(ctx context.Context, presetID, newDir, newName, newIntro string) (*Result, error) {
	target, err := s.assertNewDirAvailable(ctx, newDir)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(newName)
	intro := strings.TrimSpace(newIntro)
	presetID = pagebuilder.NormalizePresetID(presetID)
	if name == "" {
		return nil, themedesign.ErrValidation
	}

	config := buildDefaults(target)
	pagebuilder.MergePbDraftAttributes(config, presetID)
	pagebuilder.ApplyHomepageSeed(config, presetID)
	config["meta"] = map[string]any{"name": name, "intro": intro}
	pagebuilder.BootstrapPbPagesConfig(config, presetID)
	config["theme"] = target
	config["updated_at"] = s.now().Unix()

	designArtifacts := map[string]string{
		cssPath:  buildOverrideCss(config),
		jsonPath: buildDesignJson(config),
	}
	changes := s.presets.RebaseChanges(presetID, designArtifacts)
	if changes == nil {
		return nil, pagebuilder.ErrStarterKitMissing
	}
	files := make(map[string]string, len(changes)+1)
	for relpath, content := range changes {
		// nil content is a stale-file deletion marker (relevant only when
		// rebasing an existing package); a fresh clone drops them.
		if content != nil {
			files[relpath] = *content
		}
	}
	files["info.ini"] = buildInfoIni(name, intro, s.now(), presetID)

	provenance := map[string]any{
		"source":    "create_from_preset",
		"preset_id": presetID,
		"name":      name,
		"intro":     intro,
	}

	// The version write happens first: a failure here returns before any design
	// blob is written, so no draft.json / published.json / history is left
	// behind (v11 "克隆失败不落草稿").
	version, err := s.cloner.Clone(ctx, "", target, files, provenance)
	if err != nil {
		return nil, err
	}

	if err := s.writeJSON(ctx, draftKey(target), config); err != nil {
		return nil, err
	}
	if err := s.writeJSON(ctx, publishedKey(target), config); err != nil {
		return nil, err
	}
	ts, err := s.writeHistory(ctx, target, config)
	if err != nil {
		return nil, err
	}

	ver := ""
	if version != nil {
		ver = *version
	}
	return &Result{Dir: target, NewTheme: target, Version: ver, HistoryTS: ts}, nil
}

// assertNewDirAvailable mirrors v11 assertNewDirAvailable: lowercase + trim,
// reject invalid / reserved names (validation_failed) and reject an existing
// dir (theme_design_dir_exists).
func (s *Service) assertNewDirAvailable(ctx context.Context, newDir string) (string, error) {
	d := normalizeNewDir(newDir)
	if !isAllowedNewDir(d) {
		return "", themedesign.ErrValidation
	}
	exists, err := dirExists(ctx, s.store, d)
	if err != nil {
		return "", err
	}
	if exists {
		return "", themedesign.ErrDirExists
	}
	return d, nil
}

// dirExists reports whether a theme dir exists: any object directly under its
// prefix. The trailing "/" prevents dir "foo" from matching a sibling
// "foobar".
func dirExists(ctx context.Context, store storage.ObjectStore, dir string) (bool, error) {
	keys, err := store.List(ctx, storage.DirPrefix(dir)+"/")
	if err != nil {
		return false, err
	}
	return len(keys) > 0, nil
}

func (s *Service) writeJSON(ctx context.Context, key string, v any) error {
	return s.store.Put(ctx, key, marshalJSON(v))
}

// writeHistory writes a snapshot under history/{ts}.json and returns the
// 17-digit timestamp (YmdHis + 3 millisecond digits, v11 newHistoryTimestamp).
// The existence check retries a fresh timestamp instead of overwriting; a fresh
// dir can only ever hold one snapshot per call, so the collision budget is a
// defensive edge case.
func (s *Service) writeHistory(ctx context.Context, dir string, config map[string]any) (string, error) {
	ts := historyTimestamp(s.now())
	for attempt := 0; ; attempt++ {
		exists, err := s.store.Exists(ctx, designHistoryKey(dir, ts))
		if err != nil {
			return "", err
		}
		if !exists {
			break
		}
		if attempt >= maxHistoryCollisionRetries {
			return "", errHistoryCollision
		}
		ts = historyTimestamp(s.now())
	}
	if err := s.writeJSON(ctx, designHistoryKey(dir, ts), config); err != nil {
		return "", err
	}
	return ts, nil
}

// historyTimestamp formats t as a 17-digit history timestamp.
func historyTimestamp(t time.Time) string {
	return t.Format("20060102150405") + fmt.Sprintf("%03d", t.Nanosecond()/1e6)
}
