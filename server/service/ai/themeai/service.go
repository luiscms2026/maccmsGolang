package themeai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/task"
)

// JobService is the boundary to the D14 ai_task enqueue
// (server/service/ai/task). task.Service already satisfies it. The theme
// service enqueues a queued ai_task row; the worker (wired by the integrator)
// consumes it and dispatches on TaskKind (theme_a vs theme_image).
type JobService interface {
	Enqueue(ctx context.Context, in task.EnqueueInput) (int64, error)
}

// QueuePusher pushes a theme job onto the ai.task queue (v11
// `Queue::push(..., 'ai.task')`). The payload is the task id; the worker reads
// ai_task.task_kind to choose the handler.
type QueuePusher interface {
	Push(ctx context.Context, queue string, taskID int64) error
}

// GenerateDesignInput is the generate-design request body after binding.
type GenerateDesignInput struct {
	Spec    string
	NewName *string
	NewDir  *string
}

// DetectInput is the detect request body after binding.
type DetectInput struct {
	Mode      string
	Spec      string
	ImageType *string
	ImageData *string
	URL       *string
}

// GenerateImageInput is the generate-image request body after binding.
type GenerateImageInput struct {
	Kind    string
	Message string
}

// ApplyInput is the generate-apply request body after binding. Colors maps the
// 8 semantic color keys to hex strings; non-hex entries are ignored by the
// whitelist sanitizer (v11 validHex per key).
type ApplyInput struct {
	Colors     map[string]string
	FontFamily string
	FontSize   int
	NewName    *string
	NewDir     *string
}

// Service implements the theme-ai enqueue + synchronous-apply slice.
type Service struct {
	rate       *RateLimiter
	config     ConfigProvider
	jobs       JobService
	queue      QueuePusher
	design     ThemeDesignBoundary
	categories CategoryProvider
	tasks      TaskFinder
	now        func() time.Time
}

// New returns a Service. Any nil dependency falls back to a documented
// no-op/test implementation so the slice stays exercisable without a full
// wiring; production must wire real ConfigProvider / JobService / QueuePusher /
// ThemeDesignBoundary / TaskFinder. A nil rate limiter defaults to an
// in-memory limiter (local dev only — production must use NewValkeyStore).
func New(rate *RateLimiter, config ConfigProvider, jobs JobService, queue QueuePusher, design ThemeDesignBoundary, categories CategoryProvider, tasks TaskFinder) *Service {
	if rate == nil {
		rate = NewRateLimiter(NewMemoryStore(), SystemClock{})
	}
	if config == nil {
		config = func() Config { return Config{} }
	}
	if jobs == nil {
		jobs = &noopJobs{}
	}
	if queue == nil {
		queue = noopQueue{}
	}
	if design == nil {
		design = noopDesign{}
	}
	if categories == nil {
		categories = func() []Category { return nil }
	}
	if tasks == nil {
		tasks = noopTasks{}
	}
	return &Service{
		rate:       rate,
		config:     config,
		jobs:       jobs,
		queue:      queue,
		design:     design,
		categories: categories,
		tasks:      tasks,
		now:        func() time.Time { return time.Now().UTC() },
	}
}

// SetNow overrides the service clock (dir fallback timestamp + MayResume). It
// is a test helper.
func (s *Service) SetNow(now func() time.Time) {
	if now != nil {
		s.now = now
	}
}

// GenerateDesign implements POST /admin/theme-ai/generate-design (v11
// enqueueGenerateDesign): rate limit → XSS-filter + trim → empty 422 → truncate
// to 12000 runes → theme_ai usable gate → enqueue (scope=theme_ai,
// task_kind=theme_a) → push ai.task. It returns the ai_task id.
func (s *Service) GenerateDesign(ctx context.Context, adminID int64, in GenerateDesignInput) (int64, error) {
	if err := s.rate.Consume(ctx, adminID); err != nil {
		return 0, err
	}

	spec := filterXss(in.Spec)
	if spec == "" {
		return 0, ErrValidation
	}
	if runeLen(spec) > specMaxLength {
		spec = truncateRunes(spec, specMaxLength)
	}

	if err := s.assertThemeAiUsable(); err != nil {
		return 0, err
	}

	params, err := json.Marshal(map[string]any{
		"action":   "generate_design",
		"spec":     spec,
		"new_name": trimName(in.NewName),
		"new_dir":  normalizeRequestedDir(in.NewDir),
	})
	if err != nil {
		return 0, err
	}

	return s.enqueue(ctx, "User requirements:\n\n"+spec, s.buildGenerateSystemPrompt(), TaskKindTheme, string(params))
}

// Detect implements POST /admin/theme-ai/detect (v11 enqueueDetect): rate limit
// → mode normalize (invalid → text) → spec truncate → image/url evidence
// validation → text empty 422 → usable gate → enqueue → push.
func (s *Service) Detect(ctx context.Context, adminID int64, in DetectInput) (int64, error) {
	if err := s.rate.Consume(ctx, adminID); err != nil {
		return 0, err
	}

	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	if mode != "text" && mode != "image" && mode != "url" {
		mode = "text"
	}

	spec := filterXss(in.Spec)
	if runeLen(spec) > detectSpecMaxLength {
		spec = truncateRunes(spec, detectSpecMaxLength)
	}

	params := map[string]any{"action": "detect", "mode": mode, "spec": spec}

	switch mode {
	case "image":
		typ := strings.ToLower(strings.TrimSpace(deref(in.ImageType)))
		data := strings.TrimSpace(detectStripDataPrefix(deref(in.ImageData)))
		if !inStrings(detectImageTypes, typ) || data == "" || len(data) > detectImageMaxBytes {
			return 0, ErrValidation
		}
		if _, err := base64.StdEncoding.DecodeString(data); err != nil {
			return 0, ErrValidation
		}
		params["image_type"] = typ
		params["image_data"] = data
	case "url":
		u := strings.TrimSpace(deref(in.URL))
		if u == "" {
			return 0, ErrValidation
		}
		if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			u = "https://" + u
		}
		params["url"] = u
	}

	if mode == "text" && spec == "" {
		return 0, ErrValidation
	}

	if err := s.assertThemeAiUsable(); err != nil {
		return 0, err
	}

	// ai_task.prompt records an enqueue-side summary; detect's full user prompt
	// (URL evidence / screenshot) is assembled in the worker.
	promptHint := spec
	switch mode {
	case "image":
		promptHint = "A screenshot of the target design is attached."
	case "url":
		promptHint = "Detect the design from the page at " + params["url"].(string)
	}

	p, err := json.Marshal(params)
	if err != nil {
		return 0, err
	}
	return s.enqueue(ctx, promptHint, s.buildDetectSystemPrompt(), TaskKindTheme, string(p))
}

// GenerateImage implements POST /admin/theme-ai/generate-image (v11
// enqueueGenerateImage): kind whitelist → message length 422 → rate limit →
// image-credential gate → prompt build → enqueue (task_kind=theme_image) →
// push.
func (s *Service) GenerateImage(ctx context.Context, adminID int64, in GenerateImageInput) (int64, error) {
	if in.Kind != "logo" && in.Kind != "avatar" {
		return 0, ErrValidation
	}
	if runeLen(in.Message) > imageMessageMax {
		return 0, ErrValidation
	}

	if err := s.rate.Consume(ctx, adminID); err != nil {
		return 0, err
	}
	if err := s.assertImageUsable(); err != nil {
		return 0, err
	}

	cfg := s.config()
	accent, err := s.currentDraftAccent(ctx)
	if err != nil {
		return 0, err
	}
	prompt := buildImagePrompt(in.Kind, cfg.Site.Name, accent, in.Message)

	params, err := json.Marshal(map[string]any{"action": "generate_image", "kind": in.Kind})
	if err != nil {
		return 0, err
	}
	return s.enqueue(ctx, prompt, "", TaskKindImage, string(params))
}

// ApplyDetected implements POST /admin/theme-ai/generate-apply (v11
// applyDetected): sanitize the reviewed detection result (colors / font_family
// / font_size), reject when nothing takes effect, resolve the theme dir, then
// write the theme object through the D06 boundary — synchronously and with no
// AI call and no rate limit.
func (s *Service) ApplyDetected(ctx context.Context, in ApplyInput) (ApplyOutcome, error) {
	base, err := s.design.BaseDraft(ctx)
	if err != nil {
		return ApplyOutcome{}, err
	}
	if base == nil {
		base = map[string]any{}
	}

	cfg, applied := mergeDetected(base, in.Colors, in.FontFamily, in.FontSize)
	if applied.Colors == 0 && applied.Font == 0 && applied.FontSize == 0 {
		return ApplyOutcome{}, ErrValidation
	}

	dir, name := s.resolveThemeDir(in.NewName, in.NewDir, nil, nil)

	res, err := s.design.ApplyDesignConfig(ctx, s.baseThemeDir(), dir, cfg, ThemeMeta{
		Name:  name,
		Intro: "Generated by Theme AI (detected from screenshot/URL)",
	})
	if err != nil {
		return ApplyOutcome{}, err
	}

	preview, err := s.design.PreviewLink(ctx, res.Dir)
	if err != nil {
		return ApplyOutcome{}, err
	}

	return ApplyOutcome{
		Applied:    applied,
		NewTheme:   res.Dir,
		NewCreated: res.Created,
		Version:    res.Version,
		Preview:    preview,
		DesignURL:  designURL(res.Dir),
	}, nil
}

// TaskView implements GET /admin/theme-ai/tasks/{id} (v11 taskView): a missing
// row or a non-theme_ai scope is not_found; otherwise the state/kind/result/
// error view.
func (s *Service) TaskView(ctx context.Context, id int64) (TaskView, error) {
	rec, found, err := s.tasks.FindRaw(ctx, id)
	if err != nil {
		return TaskView{}, err
	}
	if !found || rec.Scope != scopeThemeAI {
		return TaskView{}, ErrNotFound
	}

	var result any
	if strings.TrimSpace(rec.Result) != "" {
		var decoded any
		if json.Unmarshal([]byte(rec.Result), &decoded) == nil {
			result = decoded
		}
	}

	var errStr *string
	if rec.Error != "" {
		errStr = &rec.Error
	}

	return TaskView{
		ID:     rec.ID,
		State:  rec.Status.State(),
		Kind:   rec.TaskKind,
		Result: result,
		Error:  errStr,
	}, nil
}

// enqueue writes the ai_task row and pushes the job, returning the task id.
func (s *Service) enqueue(ctx context.Context, prompt, systemPrompt, taskKind, params string) (int64, error) {
	id, err := s.jobs.Enqueue(ctx, task.EnqueueInput{
		Prompt:        prompt,
		PromptVersion: promptVersion,
		Scope:         scopeThemeAI,
		SystemPrompt:  systemPrompt,
		TaskKind:      taskKind,
		Params:        params,
	})
	if err != nil {
		return 0, err
	}
	if err := s.queue.Push(ctx, QueueTask, id); err != nil {
		return 0, err
	}
	return id, nil
}

// assertThemeAiUsable mirrors v11 assertThemeAiUsable: theme_ai.enabled must be
// true and api_key / api_base must both be non-empty (no fallback to the ai
// scope's credentials).
func (s *Service) assertThemeAiUsable() error {
	cfg := s.config().ThemeAI
	if !cfg.Enabled {
		return ErrThemeAiDisabled
	}
	if strings.TrimSpace(cfg.APIKey) == "" || strings.TrimSpace(cfg.APIBase) == "" {
		return ErrThemeAiKeyMissing
	}
	return nil
}

// assertImageUsable mirrors v11 ImageAiConfigResolver::resolve()'s gate, used
// only to decide "can we generate images" at enqueue time (the credential is
// re-resolved in the worker). Priority: ai_cover (enabled + key), then
// theme_ai.image_* (falling back to theme_ai.api_*). theme_ai disabled →
// theme_ai_image_disabled; otherwise missing base/key → theme_ai_image_key_missing.
func (s *Service) assertImageUsable() error {
	cfg := s.config()
	if cfg.Cover.Enabled && strings.TrimSpace(cfg.Cover.APIKey) != "" {
		return nil
	}
	if !cfg.ThemeAI.Enabled {
		return ErrThemeAiImageDisabled
	}
	base := firstNonEmpty(cfg.ThemeAI.ImageAPIBase, cfg.ThemeAI.APIBase)
	key := firstNonEmpty(cfg.ThemeAI.ImageAPIKey, cfg.ThemeAI.APIKey)
	if base == "" || key == "" {
		return ErrThemeAiImageKeyMissing
	}
	return nil
}

// currentDraftAccent returns the current active theme draft's accent color when
// it is a valid hex, or "" (omit) otherwise (v11 currentDraftAccent). An empty
// draft falls back to the default scheme's accent.
func (s *Service) currentDraftAccent(ctx context.Context) (string, error) {
	draft, err := s.design.BaseDraft(ctx)
	if err != nil {
		return "", err
	}
	accent := ""
	if len(draft) == 0 {
		accent = defaultScheme["accent"]
	} else if attrs, ok := draft["attributes"].(map[string]any); ok {
		if colors, ok := attrs["colors"].(map[string]any); ok {
			if a, ok := colors["accent"].(string); ok {
				accent = a
			}
		}
	}
	if validHex(accent) {
		return accent, nil
	}
	return "", nil
}

// baseThemeDir returns the active theme dir (clone base), defaulting to
// "default" (v11 baseThemeDir).
func (s *Service) baseThemeDir() string {
	active := strings.TrimSpace(s.config().Template.Active)
	if active == "" {
		return "default"
	}
	return active
}

// resolveThemeDir mirrors v11 resolveThemeDir: name from UI input > AI name >
// "AI Theme"; dir from UI input > AI dir > slugged name > "ai<timestamp>".
func (s *Service) resolveThemeDir(uiName, uiDir, aiName, aiDir *string) (string, string) {
	name := trimName(uiName)
	if name == "" && aiName != nil && *aiName != "" {
		name = truncateRunes(*aiName, themeNameMax)
	}
	if name == "" {
		name = "AI Theme"
	}

	dir := normalizeRequestedDir(uiDir)
	if dir == "" && aiDir != nil && *aiDir != "" {
		dir = dirLowerAlnumRe.ReplaceAllString(*aiDir, "")
	}
	if dir == "" {
		dir = slugTheme(name, s.now().Unix())
	}
	if dir == "" || dir[0] < 'a' || dir[0] > 'z' {
		dir = "ai" + itoa(s.now().Unix())
	}
	return truncateRunes(dir, dirMaxLen), name
}

// buildGenerateSystemPrompt mirrors v11 buildGenerateSystemPrompt (v11 vocab).
func (s *Service) buildGenerateSystemPrompt() string {
	fonts, _ := json.Marshal(fontStacks)
	keys, _ := json.Marshal(sectionKeys)
	cats, _ := json.Marshal(s.categoriesForPrompt())

	return "You are a theme configuration generator for a MacCMS video/article/manga CMS front-end.\n" +
		"Read the user's requirements (freeform text OR a filled request form) and output ONE JSON object ONLY — no prose, no markdown fences.\n\n" +
		"Output schema:\n" +
		"{\n" +
		"  \"design\": {\n" +
		"    \"attributes\": {\n" +
		"      \"colors\": {\"accent\":\"#hex\",\"accent_ink\":\"#hex\",\"bg\":\"#hex\",\"surface\":\"#hex\",\"surface_2\":\"#hex\",\"text\":\"#hex\",\"text_muted\":\"#hex\",\"border\":\"#hex\"},\n" +
		"      \"font_family\": \"<one exact string from FONTS>\",\n" +
		"      \"font_size\": <integer 12..22>\n" +
		"    },\n" +
		"    \"navbar\": {\"type_ids\": [<category ids from CATEGORIES>]},\n" +
		"    \"homepage\": {\"sections\": [ {\"key\":\"<SECTION_KEYS item or 'custom'>\",\"enabled\":true,\"num\":12,\"layout\":\"slider|grid|list|''\",\"by\":\"hits|time|score (hero only)\",\"period\":\"day|week|month|all (rank_week only)\",\"type_id\":<optional category id>,\"content_type\":\"vod|art|manga|rank (custom only)\",\"title\":\"<custom only>\"} ] }\n" +
		"  },\n" +
		"  \"theme_name\": \"<short human theme name>\",\n" +
		"  \"theme_dir\": \"<lowercase Latin folder name, 2-32 chars, starts with a letter>\",\n" +
		"  \"coverage\": [ {\"requirement\":\"<short label>\",\"status\":\"implemented|partial|skipped\",\"note\":\"<short reason>\"} ]\n" +
		"}\n\n" +
		"Rules:\n" +
		"- colors MUST be 3- or 6-digit hex. For a dark theme set bg/surface/surface_2 dark and text light.\n" +
		"- Keep readable contrast: text on bg, and accent_ink on accent.\n" +
		"- font_family MUST be copied verbatim from FONTS. font_size is an integer 12..22.\n" +
		"- Only use section keys from SECTION_KEYS (extra blocks use key \"custom\"). The sections array order = top-to-bottom on the page. Disable unwanted sections with enabled:false or omit them.\n" +
		"- navbar.type_ids MUST be ids from CATEGORIES only, in the desired order.\n" +
		"- A category may be referenced by its numeric id OR its exact name; ALWAYS output the numeric id from CATEGORIES (for navbar.type_ids entries and for a section's type_id). To limit a section to one category, set that section's type_id. Omit any category we cannot match.\n" +
		"- coverage: list EVERY distinct requirement the user asked for and whether you implemented it. Things this theme system cannot do via config must be marked \"skipped\" with a brief note.\n\n" +
		"FONTS = " + string(fonts) + "\n" +
		"SECTION_KEYS = " + string(keys) + "\n" +
		"CATEGORIES = " + string(cats) + "\n"
}

// buildDetectSystemPrompt mirrors v11 buildDetectSystemPrompt (v11 vocab).
func (s *Service) buildDetectSystemPrompt() string {
	fonts, _ := json.Marshal(fontStacks)

	return "You are a visual theme extractor for a MacCMS video/article/manga CMS front-end.\n" +
		"From the provided input (a screenshot image, and/or colors/fonts extracted from a website, and/or a text description), detect the design's color palette and typography. Output ONE JSON object ONLY — no prose, no markdown fences.\n\n" +
		"Output schema:\n" +
		"{\n" +
		"  \"colors\": {\"accent\":\"#hex\",\"accent_ink\":\"#hex\",\"bg\":\"#hex\",\"surface\":\"#hex\",\"surface_2\":\"#hex\",\"text\":\"#hex\",\"text_muted\":\"#hex\",\"border\":\"#hex\"},\n" +
		"  \"font_family\": \"<one exact string from FONTS>\",\n" +
		"  \"font_size\": <integer 12..22>,\n" +
		"  \"is_dark\": <true|false>,\n" +
		"  \"theme_name\": \"<short human theme name fitting the look>\",\n" +
		"  \"notes\": [\"<short observation>\"]\n" +
		"}\n\n" +
		"Map the design's REAL colors onto these 8 semantic tokens:\n" +
		"- accent: primary brand / call-to-action color.\n" +
		"- accent_ink: text color placed ON accent (usually #ffffff or #111111 for contrast).\n" +
		"- bg: page background.\n" +
		"- surface: card / panel background.\n" +
		"- surface_2: secondary or subtle surface (slightly different from surface).\n" +
		"- text: primary body text color.\n" +
		"- text_muted: secondary / muted text color.\n" +
		"- border: hairline / divider color.\n\n" +
		"Rules:\n" +
		"- All colors MUST be 3- or 6-digit hex (#rgb or #rrggbb). Never output rgb() or color names.\n" +
		"- If the design is dark, set bg/surface/surface_2 to dark values and text/text_muted to light values, and is_dark=true. Keep readable contrast.\n" +
		"- font_family MUST be copied verbatim from FONTS — pick the closest match.\n" +
		"- font_size = detected body text size in px, integer 12..22 (use 16 if unsure).\n" +
		"- notes: 1 to 5 very short strings on what you detected.\n\n" +
		"FONTS = " + string(fonts) + "\n"
}

// categoriesForPrompt mirrors v11 categoriesForPrompt: id + name, ordered by id
// ascending, capped at 100.
func (s *Service) categoriesForPrompt() []Category {
	cats := s.categories()
	if len(cats) > 100 {
		cats = cats[:100]
	}
	return cats
}

// mergeDetected sanitizes the reviewed detection result into the base draft
// (v11 sanitizeGeneratedDraft restricted to the colors/font/font_size fields
// that generate-apply accepts). It returns the merged config and the applied
// tally.
func mergeDetected(base map[string]any, colors map[string]string, fontFamily string, fontSize int) (map[string]any, AppliedCounts) {
	var applied AppliedCounts

	attrs, _ := base["attributes"].(map[string]any)
	if attrs == nil {
		attrs = map[string]any{}
		base["attributes"] = attrs
	}

	baseColors, _ := attrs["colors"].(map[string]any)
	if baseColors == nil {
		baseColors = stringMapToAny(defaultScheme)
	}

	hits := 0
	for _, k := range colorKeys {
		if v, ok := colors[k]; ok && validHex(v) {
			baseColors[k] = v
			hits++
		} else if cur, ok := baseColors[k].(string); !ok || !validHex(cur) {
			baseColors[k] = defaultScheme[k]
		}
	}
	if hits > 0 {
		attrs["colors"] = baseColors
		attrs["color_scheme"] = "custom"
	}
	applied.Colors = hits

	if f := strings.TrimSpace(fontFamily); f != "" && inStrings(fontStacks, f) {
		attrs["font_family"] = f
		applied.Font = 1
	}

	if fontSize >= fontSizeMin && fontSize <= fontSizeMax {
		attrs["font_size"] = fontSize
		applied.FontSize = fontSize
	}

	return base, applied
}

// buildImagePrompt mirrors v11 ThemeImagePrompt::build.
func buildImagePrompt(kind, siteName, accent, message string) string {
	siteName = strings.TrimSpace(stripTags(stripControl(siteName, false)))
	if !validHex(accent) {
		accent = ""
	}
	extra := truncateRunes(strings.TrimSpace(filterXss(stripControl(message, true))), imageMessageMax)

	var p string
	if kind == "logo" {
		p = "Design a clean, modern website logo"
		if siteName != "" {
			p += " for a site named \"" + truncateRunes(siteName, imageSiteNameMax) + "\""
		}
		p += ". Flat vector style, simple and memorable, centered composition, transparent background, high contrast, no photorealism, no stock-photo look, no watermark, no border."
		if accent != "" {
			p += " Use " + accent + " as the primary brand color."
		}
	} else {
		p = "Design a friendly, generic default user avatar (profile picture). Flat illustrative style, simple, single centered subject, works well as a small circular avatar, subtle solid background, no text, no watermark."
		if accent != "" {
			p += " Accent color " + accent + "."
		}
	}
	if extra != "" {
		p += "\n\nAdditional requirements: " + extra
	}
	return truncateRunes(p, imageTotalMax)
}

// trimName mirrors v11 trimName: trim + truncate to themeNameMax runes.
func trimName(name *string) string {
	return truncateRunes(strings.TrimSpace(deref(name)), themeNameMax)
}

// normalizeRequestedDir mirrors v11 normalizeRequestedDir: lowercase, trim,
// strip to [a-z0-9_-], truncate to 32; empty input yields "".
func normalizeRequestedDir(dir *string) string {
	d := strings.ToLower(strings.TrimSpace(deref(dir)))
	if d == "" {
		return ""
	}
	return truncateRunes(dirLowerAlnumRe.ReplaceAllString(d, ""), dirMaxLen)
}

// slugTheme mirrors v11 slugTheme: derive a legal dir from a name, falling back
// to "ai<timestamp>".
func slugTheme(name string, ts int64) string {
	s := strings.ToLower(name)
	s = dirLowerAlnumRe.ReplaceAllString(s, "")
	s = truncateRunes(s, dirMaxLen)
	if s == "" || s[0] < 'a' || s[0] > 'z' {
		s = "ai" + itoa(ts)
	}
	return truncateRunes(s, dirMaxLen)
}

// designURL mirrors v11 designUrl: the admin SPA designer hash route.
func designURL(dir string) string {
	const designerURL = "/admin/#/mac/7/theme_design/design?theme="
	return designerURL + urlQueryEscape(dir)
}

// urlQueryEscape is a minimal rawurlencode (alphanumerics and _- pass through).
func urlQueryEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-', r == '.', r == '~':
			b.WriteRune(r)
		default:
			for _, oct := range []byte(string(r)) {
				b.WriteString("%" + strings.ToUpper(hexByte(oct)))
			}
		}
	}
	return b.String()
}

func hexByte(b byte) string {
	const hexDigits = "0123456789ABCDEF"
	return string([]byte{hexDigits[b>>4], hexDigits[b&0x0F]})
}

// MayResume reports whether a processing theme task may be resumed by a
// duplicate delivery (v11 ThemeAiImageService::mayResume): true when attempts
// > 0 (a recorded transient error awaits retry) or when the lease has expired
// (updated_at older than now-LeaseSeconds, i.e. the previous processor is
// presumed dead); false otherwise (a concurrent duplicate delivery that must
// not call the model/image API a second time). An unparsable updated_at is
// treated as expired (v11 strtotime === false → resume).
func MayResume(attempts int, updatedAt string, now time.Time) bool {
	if attempts > 0 {
		return true
	}
	t, err := time.Parse(DateTimeLayout, updatedAt)
	if err != nil {
		return true
	}
	return t.Before(now.Add(-LeaseSeconds * time.Second))
}

// ───────────────────── helpers ─────────────────────

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func inStrings(list []string, v string) bool {
	for _, e := range list {
		if e == v {
			return true
		}
	}
	return false
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func stringMapToAny(m map[string]string) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// detectStripDataPrefix strips an optional data:<mime>;base64, prefix (v11
// `preg_replace('#^data:[^,]+,#', ”, ...)`).
func detectStripDataPrefix(s string) string {
	if i := strings.Index(s, ","); i >= 0 && strings.HasPrefix(s[:i+1], "data:") {
		return s[i+1:]
	}
	return s
}

// ───────────────────── noop fallbacks ─────────────────────

type noopJobs struct{ next int64 }

func (n *noopJobs) Enqueue(_ context.Context, _ task.EnqueueInput) (int64, error) {
	n.next++
	return n.next, nil
}

type noopQueue struct{}

func (noopQueue) Push(context.Context, string, int64) error { return nil }

type noopDesign struct{}

func (noopDesign) BaseDraft(context.Context) (map[string]any, error) {
	return map[string]any{}, nil
}
func (noopDesign) ApplyDesignConfig(context.Context, string, string, map[string]any, ThemeMeta) (BoundaryResult, error) {
	return BoundaryResult{}, errors.New("themeai: theme design boundary not wired")
}
func (noopDesign) PreviewLink(context.Context, string) (string, error) { return "", nil }
func (noopDesign) IsAllowedNewDir(string) bool                         { return false }

type noopTasks struct{}

func (noopTasks) FindRaw(context.Context, int64) (*TaskRecord, bool, error) {
	return nil, false, nil
}
