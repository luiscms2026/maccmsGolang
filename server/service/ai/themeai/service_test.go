package themeai

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/task"
)

// ───────────────────── fakes ─────────────────────

type fakeJobs struct {
	next int64
	got  []task.EnqueueInput
	err  error
}

func (f *fakeJobs) Enqueue(_ context.Context, in task.EnqueueInput) (int64, error) {
	if f.err != nil {
		return 0, f.err
	}
	f.next++
	f.got = append(f.got, in)
	return f.next, nil
}

type fakeQueue struct {
	got []int64
	err error
}

func (f *fakeQueue) Push(_ context.Context, queue string, taskID int64) error {
	if f.err != nil {
		return f.err
	}
	if queue != QueueTask {
		return errors.New("unexpected queue " + queue)
	}
	f.got = append(f.got, taskID)
	return nil
}

type fakeDesign struct {
	base    map[string]any
	applied []applyCall
	preview string
	err     error
}

type applyCall struct {
	baseDir   string
	targetDir string
	config    map[string]any
	meta      ThemeMeta
}

func (f *fakeDesign) BaseDraft(context.Context) (map[string]any, error) {
	return f.base, nil
}

func (f *fakeDesign) ApplyDesignConfig(_ context.Context, baseDir, targetDir string, config map[string]any, meta ThemeMeta) (BoundaryResult, error) {
	if f.err != nil {
		return BoundaryResult{}, f.err
	}
	f.applied = append(f.applied, applyCall{baseDir: baseDir, targetDir: targetDir, config: config, meta: meta})
	return BoundaryResult{Dir: targetDir, Version: "v1", Created: true}, nil
}

func (f *fakeDesign) PreviewLink(context.Context, string) (string, error) {
	return f.preview, nil
}

func (f *fakeDesign) IsAllowedNewDir(string) bool { return true }

type fakeTasks struct {
	rec   *TaskRecord
	found bool
	err   error
}

func (f *fakeTasks) FindRaw(context.Context, int64) (*TaskRecord, bool, error) {
	return f.rec, f.found, f.err
}

func enabledConfig() Config {
	return Config{
		ThemeAI: ThemeAIConfig{Enabled: true, APIKey: "k", APIBase: "https://example.invalid/v1"},
		Cover:   CoverConfig{Enabled: true, APIKey: "ck", APIBase: "https://cover.invalid/v1", Model: "gpt-image-1"},
		Site:    SiteConfig{Name: "TestSite"},
		Template: TemplateConfig{
			Active: "default",
		},
	}
}

func newTestService(cfg Config, jobs *fakeJobs, queue *fakeQueue, design *fakeDesign) (*Service, *fakeJobs, *fakeQueue, *fakeDesign) {
	if jobs == nil {
		jobs = &fakeJobs{}
	}
	if queue == nil {
		queue = &fakeQueue{}
	}
	if design == nil {
		design = &fakeDesign{base: map[string]any{}, preview: "https://preview.invalid/x"}
	}
	svc := New(NewRateLimiter(NewMemoryStore(), &fakeClock{t: fixedTime(0)}),
		func() Config { return cfg }, jobs, queue, design, nil, nil)
	svc.SetNow(func() time.Time { return fixedTime(0) })
	return svc, jobs, queue, design
}

// ───────────────────── generate-design ─────────────────────

func TestGenerateDesignEnqueues(t *testing.T) {
	ctx := context.Background()
	svc, jobs, queue, _ := newTestService(enabledConfig(), nil, nil, nil)

	id, err := svc.GenerateDesign(ctx, 7, GenerateDesignInput{Spec: "a dark sci-fi theme", NewName: strptr("Neo"), NewDir: strptr("neo")})
	if err != nil {
		t.Fatalf("GenerateDesign: %v", err)
	}
	if id != 1 {
		t.Fatalf("id = %d, want 1", id)
	}
	if len(jobs.got) != 1 {
		t.Fatalf("jobs enqueued = %d, want 1", len(jobs.got))
	}
	in := jobs.got[0]
	if in.Scope != scopeThemeAI || in.TaskKind != TaskKindTheme {
		t.Fatalf("scope/task_kind = %q/%q, want %q/%q", in.Scope, in.TaskKind, scopeThemeAI, TaskKindTheme)
	}
	if !strings.HasPrefix(in.Prompt, "User requirements:\n\na dark sci-fi theme") {
		t.Fatalf("prompt = %q", in.Prompt)
	}
	if in.SystemPrompt == "" || !strings.Contains(in.SystemPrompt, "CATEGORIES") {
		t.Fatalf("system prompt missing CATEGORIES")
	}
	var params map[string]any
	if err := json.Unmarshal([]byte(in.Params), &params); err != nil {
		t.Fatalf("params unmarshal: %v", err)
	}
	if params["action"] != "generate_design" || params["spec"] != "a dark sci-fi theme" {
		t.Fatalf("params = %v", params)
	}
	if params["new_name"] != "Neo" || params["new_dir"] != "neo" {
		t.Fatalf("params new_name/new_dir = %v/%v", params["new_name"], params["new_dir"])
	}
	if len(queue.got) != 1 || queue.got[0] != id {
		t.Fatalf("queue = %v, want [%d]", queue.got, id)
	}
}

func TestGenerateDesignEmptySpec(t *testing.T) {
	ctx := context.Background()
	svc, jobs, _, _ := newTestService(enabledConfig(), nil, nil, nil)

	_, err := svc.GenerateDesign(ctx, 7, GenerateDesignInput{Spec: "   "})
	if Code(err) != CodeValidationFailed {
		t.Fatalf("code = %q, want validation_failed (err=%v)", Code(err), err)
	}
	if len(jobs.got) != 0 {
		t.Fatalf("jobs enqueued = %d, want 0", len(jobs.got))
	}
}

func TestGenerateDesignTruncatesSpec(t *testing.T) {
	ctx := context.Background()
	svc, jobs, _, _ := newTestService(enabledConfig(), nil, nil, nil)

	long := strings.Repeat("x", specMaxLength+500)
	_, err := svc.GenerateDesign(ctx, 7, GenerateDesignInput{Spec: long})
	if err != nil {
		t.Fatalf("GenerateDesign: %v", err)
	}
	var params map[string]any
	if err := json.Unmarshal([]byte(jobs.got[0].Params), &params); err != nil {
		t.Fatal(err)
	}
	if got := runeLen(params["spec"].(string)); got != specMaxLength {
		t.Fatalf("spec length = %d, want %d", got, specMaxLength)
	}
}

func TestGenerateDesignXssFiltered(t *testing.T) {
	ctx := context.Background()
	svc, jobs, _, _ := newTestService(enabledConfig(), nil, nil, nil)

	_, err := svc.GenerateDesign(ctx, 7, GenerateDesignInput{Spec: `<script>alert(1)</script>make it red & blue`})
	if err != nil {
		t.Fatalf("GenerateDesign: %v", err)
	}
	if strings.Contains(jobs.got[0].Prompt, "<script>") {
		t.Fatalf("prompt still contains script tag: %q", jobs.got[0].Prompt)
	}
	if strings.Contains(jobs.got[0].Prompt, "&amp;") == false {
		t.Fatalf("prompt should escape & : %q", jobs.got[0].Prompt)
	}
}

func TestGenerateDesignDisabledAndMissingKey(t *testing.T) {
	ctx := context.Background()

	disabled := enabledConfig()
	disabled.ThemeAI.Enabled = false
	svc, jobs, _, _ := newTestService(disabled, nil, nil, nil)
	_, err := svc.GenerateDesign(ctx, 7, GenerateDesignInput{Spec: "x"})
	if Code(err) != CodeThemeAiDisabled {
		t.Fatalf("disabled code = %q, want theme_ai_disabled (err=%v)", Code(err), err)
	}
	if len(jobs.got) != 0 {
		t.Fatal("disabled must not enqueue")
	}

	noKey := enabledConfig()
	noKey.ThemeAI.APIKey = ""
	svc2, jobs2, _, _ := newTestService(noKey, nil, nil, nil)
	_, err = svc2.GenerateDesign(ctx, 7, GenerateDesignInput{Spec: "x"})
	if Code(err) != CodeThemeAiKeyMissing {
		t.Fatalf("missing key code = %q, want theme_ai_key_missing (err=%v)", Code(err), err)
	}
	if len(jobs2.got) != 0 {
		t.Fatal("missing key must not enqueue")
	}
}

func TestGenerateDesignRateLimitBeforeValidation(t *testing.T) {
	ctx := context.Background()
	// Exhaust the minute bucket: the 6th call must be a 429 even though spec is
	// empty (rate limit fires before spec validation, v10 order).
	svc, jobs, _, _ := newTestService(enabledConfig(), nil, nil, nil)
	for i := 0; i < minuteLimit; i++ {
		_, _ = svc.GenerateDesign(ctx, 7, GenerateDesignInput{Spec: "ok"})
	}
	_, err := svc.GenerateDesign(ctx, 7, GenerateDesignInput{Spec: "   "})
	if Code(err) != CodeTooManyRequests {
		t.Fatalf("code = %q, want too_many_requests (err=%v)", Code(err), err)
	}
	if len(jobs.got) != minuteLimit {
		t.Fatalf("jobs = %d, want %d (rate-limited call must not enqueue)", len(jobs.got), minuteLimit)
	}
}

// ───────────────────── detect ─────────────────────

func TestDetectTextMode(t *testing.T) {
	ctx := context.Background()
	svc, jobs, _, _ := newTestService(enabledConfig(), nil, nil, nil)

	_, err := svc.Detect(ctx, 7, DetectInput{Mode: "text", Spec: "red rounded cards"})
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	var params map[string]any
	if err := json.Unmarshal([]byte(jobs.got[0].Params), &params); err != nil {
		t.Fatal(err)
	}
	if params["mode"] != "text" || params["action"] != "detect" {
		t.Fatalf("params = %v", params)
	}
	if jobs.got[0].Prompt != "red rounded cards" {
		t.Fatalf("prompt = %q", jobs.got[0].Prompt)
	}
}

func TestDetectInvalidModeFallsBackToText(t *testing.T) {
	ctx := context.Background()
	svc, jobs, _, _ := newTestService(enabledConfig(), nil, nil, nil)

	_, err := svc.Detect(ctx, 7, DetectInput{Mode: "bogus", Spec: "hello"})
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	var params map[string]any
	_ = json.Unmarshal([]byte(jobs.got[0].Params), &params)
	if params["mode"] != "text" {
		t.Fatalf("mode = %v, want text", params["mode"])
	}
}

func TestDetectEmptyTextSpec(t *testing.T) {
	ctx := context.Background()
	svc, jobs, _, _ := newTestService(enabledConfig(), nil, nil, nil)

	_, err := svc.Detect(ctx, 7, DetectInput{Mode: "text", Spec: ""})
	if Code(err) != CodeValidationFailed {
		t.Fatalf("code = %q, want validation_failed (err=%v)", Code(err), err)
	}
	if len(jobs.got) != 0 {
		t.Fatal("must not enqueue")
	}
}

func TestDetectImageValidation(t *testing.T) {
	ctx := context.Background()
	validB64 := base64Of("fake-png-bytes")

	cases := []struct {
		name string
		in   DetectInput
		ok   bool
		code string
	}{
		{"valid", DetectInput{Mode: "image", Spec: "s", ImageType: strptr("image/png"), ImageData: strptr(validB64)}, true, ""},
		{"bad type", DetectInput{Mode: "image", ImageType: strptr("image/svg+xml"), ImageData: strptr(validB64)}, false, CodeValidationFailed},
		{"bad base64", DetectInput{Mode: "image", ImageType: strptr("image/png"), ImageData: strptr("!!not-base64!!")}, false, CodeValidationFailed},
		{"empty data", DetectInput{Mode: "image", ImageType: strptr("image/png"), ImageData: strptr("")}, false, CodeValidationFailed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			svc, jobs, _, _ := newTestService(enabledConfig(), nil, nil, nil)
			_, err := svc.Detect(ctx, 7, c.in)
			if c.ok {
				if err != nil {
					t.Fatalf("unexpected error %v", err)
				}
				var params map[string]any
				_ = json.Unmarshal([]byte(jobs.got[0].Params), &params)
				if params["image_type"] != "image/png" || params["image_data"] != validB64 {
					t.Fatalf("params = %v", params)
				}
			} else {
				if Code(err) != c.code {
					t.Fatalf("code = %q, want %q (err=%v)", Code(err), c.code, err)
				}
				if len(jobs.got) != 0 {
					t.Fatal("must not enqueue")
				}
			}
		})
	}
}

func TestDetectDataPrefixStripped(t *testing.T) {
	ctx := context.Background()
	svc, jobs, _, _ := newTestService(enabledConfig(), nil, nil, nil)
	raw := base64Of("bytes")
	_, err := svc.Detect(ctx, 7, DetectInput{Mode: "image", ImageType: strptr("image/png"), ImageData: strptr("data:image/png;base64," + raw)})
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	var params map[string]any
	_ = json.Unmarshal([]byte(jobs.got[0].Params), &params)
	if params["image_data"] != raw {
		t.Fatalf("image_data = %q, want %q", params["image_data"], raw)
	}
}

func TestDetectURLNormalization(t *testing.T) {
	ctx := context.Background()
	svc, jobs, _, _ := newTestService(enabledConfig(), nil, nil, nil)

	_, err := svc.Detect(ctx, 7, DetectInput{Mode: "url", URL: strptr("example.com/design")})
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	var params map[string]any
	_ = json.Unmarshal([]byte(jobs.got[0].Params), &params)
	if params["url"] != "https://example.com/design" {
		t.Fatalf("url = %v", params["url"])
	}
	if !strings.HasPrefix(jobs.got[0].Prompt, "Detect the design from the page at https://") {
		t.Fatalf("prompt = %q", jobs.got[0].Prompt)
	}

	svc2, jobs2, _, _ := newTestService(enabledConfig(), nil, nil, nil)
	_, err = svc2.Detect(ctx, 7, DetectInput{Mode: "url", URL: strptr("")})
	if Code(err) != CodeValidationFailed {
		t.Fatalf("empty url code = %q, want validation_failed", Code(err))
	}
	if len(jobs2.got) != 0 {
		t.Fatal("empty url must not enqueue")
	}
}

// ───────────────────── generate-image ─────────────────────

func TestGenerateImageEnqueuesAndPrompt(t *testing.T) {
	ctx := context.Background()
	svc, jobs, _, _ := newTestService(enabledConfig(), nil, nil, nil)

	id, err := svc.GenerateImage(ctx, 7, GenerateImageInput{Kind: "logo", Message: "minimal"})
	if err != nil {
		t.Fatalf("GenerateImage: %v", err)
	}
	if id != 1 {
		t.Fatalf("id = %d", id)
	}
	in := jobs.got[0]
	if in.Scope != scopeThemeAI || in.TaskKind != TaskKindImage {
		t.Fatalf("scope/task_kind = %q/%q", in.Scope, in.TaskKind)
	}
	if in.SystemPrompt != "" {
		t.Fatalf("system prompt = %q, want empty", in.SystemPrompt)
	}
	if !strings.Contains(in.Prompt, "logo") || !strings.Contains(in.Prompt, "TestSite") {
		t.Fatalf("prompt = %q", in.Prompt)
	}
	var params map[string]any
	_ = json.Unmarshal([]byte(in.Params), &params)
	if params["action"] != "generate_image" || params["kind"] != "logo" {
		t.Fatalf("params = %v", params)
	}
}

func TestGenerateImageKindAndMessageValidation(t *testing.T) {
	ctx := context.Background()
	svc, jobs, _, _ := newTestService(enabledConfig(), nil, nil, nil)

	_, err := svc.GenerateImage(ctx, 7, GenerateImageInput{Kind: "banner", Message: ""})
	if Code(err) != CodeValidationFailed {
		t.Fatalf("bad kind code = %q, want validation_failed", Code(err))
	}
	_, err = svc.GenerateImage(ctx, 7, GenerateImageInput{Kind: "logo", Message: strings.Repeat("x", imageMessageMax+1)})
	if Code(err) != CodeValidationFailed {
		t.Fatalf("long message code = %q, want validation_failed", Code(err))
	}
	if len(jobs.got) != 0 {
		t.Fatal("validation failures must not enqueue")
	}
}

func TestGenerateImageCredentialGate(t *testing.T) {
	ctx := context.Background()

	// theme_ai disabled and no ai_cover → theme_ai_image_disabled.
	disabled := enabledConfig()
	disabled.ThemeAI.Enabled = false
	disabled.Cover.Enabled = false
	svc, jobs, _, _ := newTestService(disabled, nil, nil, nil)
	_, err := svc.GenerateImage(ctx, 7, GenerateImageInput{Kind: "logo"})
	if Code(err) != CodeThemeAiImageDisabled {
		t.Fatalf("code = %q, want theme_ai_image_disabled (err=%v)", Code(err), err)
	}
	if len(jobs.got) != 0 {
		t.Fatal("must not enqueue")
	}

	// theme_ai enabled but no base/key at all (image or text) →
	// theme_ai_image_key_missing.
	noKey := enabledConfig()
	noKey.Cover.Enabled = false
	noKey.ThemeAI.ImageAPIBase = ""
	noKey.ThemeAI.ImageAPIKey = ""
	noKey.ThemeAI.APIBase = ""
	noKey.ThemeAI.APIKey = ""
	svc2, jobs2, _, _ := newTestService(noKey, nil, nil, nil)
	_, err = svc2.GenerateImage(ctx, 7, GenerateImageInput{Kind: "logo"})
	if Code(err) != CodeThemeAiImageKeyMissing {
		t.Fatalf("code = %q, want theme_ai_image_key_missing (err=%v)", Code(err), err)
	}
	if len(jobs2.got) != 0 {
		t.Fatal("must not enqueue")
	}

	// theme_ai text creds fall back for the image gate.
	fallback := enabledConfig()
	fallback.Cover.Enabled = false
	svc3, jobs3, _, _ := newTestService(fallback, nil, nil, nil)
	if _, err := svc3.GenerateImage(ctx, 7, GenerateImageInput{Kind: "logo"}); err != nil {
		t.Fatalf("text-cred fallback: %v", err)
	}
	if len(jobs3.got) != 1 {
		t.Fatal("fallback must enqueue")
	}
}

// ───────────────────── generate-apply (sync, no AI) ─────────────────────

func TestApplyDetectedWritesViaBoundaryWithoutAI(t *testing.T) {
	ctx := context.Background()
	design := &fakeDesign{base: map[string]any{}, preview: "https://preview.invalid/neo"}
	svc, jobs, _, _ := newTestService(enabledConfig(), nil, nil, design)

	out, err := svc.ApplyDetected(ctx, ApplyInput{
		Colors:     map[string]string{"accent": "#ff0000", "bg": "#000000"},
		FontFamily: fontStacks[0],
		FontSize:   18,
		NewName:    strptr("My Theme"),
		NewDir:     strptr("mytheme"),
	})
	if err != nil {
		t.Fatalf("ApplyDetected: %v", err)
	}
	if len(jobs.got) != 0 {
		t.Fatalf("apply must NOT call the AI job service (got %d enqueues)", len(jobs.got))
	}
	if len(design.applied) != 1 {
		t.Fatalf("boundary apply calls = %d, want 1", len(design.applied))
	}
	call := design.applied[0]
	if call.targetDir != "mytheme" {
		t.Fatalf("targetDir = %q", call.targetDir)
	}
	if call.meta.Name != "My Theme" {
		t.Fatalf("meta name = %q", call.meta.Name)
	}
	attrs := call.config["attributes"].(map[string]any)
	if attrs["color_scheme"] != "custom" {
		t.Fatalf("color_scheme = %v", attrs["color_scheme"])
	}
	colors := attrs["colors"].(map[string]any)
	if colors["accent"] != "#ff0000" || colors["bg"] != "#000000" {
		t.Fatalf("colors = %v", colors)
	}
	if out.NewTheme != "mytheme" || !out.NewCreated || out.Version != "v1" {
		t.Fatalf("out = %+v", out)
	}
	if out.Preview != "https://preview.invalid/neo" {
		t.Fatalf("preview = %q", out.Preview)
	}
	if !strings.Contains(out.DesignURL, "theme_design/design?theme=mytheme") {
		t.Fatalf("design_url = %q", out.DesignURL)
	}
	if out.Applied.Colors != 2 || out.Applied.Font != 1 || out.Applied.FontSize != 18 {
		t.Fatalf("applied = %+v", out.Applied)
	}
}

func TestApplyDetectedNoFieldsEffective(t *testing.T) {
	ctx := context.Background()
	design := &fakeDesign{base: map[string]any{}}
	svc, _, _, _ := newTestService(enabledConfig(), nil, nil, design)

	_, err := svc.ApplyDetected(ctx, ApplyInput{
		Colors:     map[string]string{"accent": "not-a-color", "bg": "#12345z"},
		FontFamily: "Comic Sans",
		FontSize:   99,
	})
	if Code(err) != CodeValidationFailed {
		t.Fatalf("code = %q, want validation_failed (err=%v)", Code(err), err)
	}
	if len(design.applied) != 0 {
		t.Fatal("boundary must not be called when nothing applies")
	}
}

func TestApplyDetectedMergesIntoBaseDraft(t *testing.T) {
	ctx := context.Background()
	base := map[string]any{
		"attributes": map[string]any{
			"colors":      map[string]any{"accent": "#111111", "surface": "#222222"},
			"font_family": fontStacks[1],
			"font_size":   float64(14),
		},
		"navbar": map[string]any{"type_ids": []any{float64(1)}},
	}
	design := &fakeDesign{base: base}
	svc, _, _, _ := newTestService(enabledConfig(), nil, nil, design)

	_, err := svc.ApplyDetected(ctx, ApplyInput{Colors: map[string]string{"accent": "#abcdef"}, FontFamily: fontStacks[0], FontSize: 20})
	if err != nil {
		t.Fatalf("ApplyDetected: %v", err)
	}
	call := design.applied[0]
	attrs := call.config["attributes"].(map[string]any)
	colors := attrs["colors"].(map[string]any)
	// accent overwritten; surface (untouched) preserved from base.
	if colors["accent"] != "#abcdef" || colors["surface"] != "#222222" {
		t.Fatalf("colors = %v", colors)
	}
	if call.config["navbar"] == nil {
		t.Fatal("base navbar must be preserved")
	}
}

// ───────────────────── task view / may-resume ─────────────────────

func TestTaskView(t *testing.T) {
	ctx := context.Background()

	tasks := &fakeTasks{found: true, rec: &TaskRecord{
		ID: 5, Status: StatusDone, Scope: scopeThemeAI, TaskKind: TaskKindTheme,
		Result: `{"detected":{"theme_name":"x"}}`,
	}}
	svc, _, _, _ := newTestService(enabledConfig(), nil, nil, nil)
	svc.tasks = tasks

	v, err := svc.TaskView(ctx, 5)
	if err != nil {
		t.Fatalf("TaskView: %v", err)
	}
	if v.State != "done" || v.Kind != TaskKindTheme || v.Result == nil {
		t.Fatalf("view = %+v", v)
	}

	// non-theme scope → not_found
	tasks.rec = &TaskRecord{ID: 6, Scope: "ai"}
	if _, err := svc.TaskView(ctx, 6); Code(err) != CodeNotFound {
		t.Fatalf("scope mismatch code = %q, want not_found", Code(err))
	}

	// missing → not_found
	tasks.found = false
	if _, err := svc.TaskView(ctx, 7); Code(err) != CodeNotFound {
		t.Fatalf("missing code = %q, want not_found", Code(err))
	}
}

func TestTaskViewFailedStateWithError(t *testing.T) {
	ctx := context.Background()
	tasks := &fakeTasks{found: true, rec: &TaskRecord{ID: 1, Status: StatusFailed, Scope: scopeThemeAI, Error: "theme_post_process: gen_bad_response"}}
	svc, _, _, _ := newTestService(enabledConfig(), nil, nil, nil)
	svc.tasks = tasks

	v, err := svc.TaskView(ctx, 1)
	if err != nil {
		t.Fatalf("TaskView: %v", err)
	}
	if v.State != "failed" || v.Error == nil || *v.Error != "theme_post_process: gen_bad_response" {
		t.Fatalf("view = %+v", v)
	}
}

func TestMayResume(t *testing.T) {
	now := fixedTime(0)
	layout := DateTimeLayout

	recent := now.Add(-10 * time.Second).Format(layout)
	stale := now.Add(-(LeaseSeconds + 1) * time.Second).Format(layout)

	cases := []struct {
		name      string
		attempts  int
		updatedAt string
		want      bool
	}{
		{"transient error recorded", 1, recent, true},
		{"lease not expired", 0, recent, false},
		{"lease expired", 0, stale, true},
		{"unparsable timestamp", 0, "not-a-time", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := MayResume(c.attempts, c.updatedAt, now); got != c.want {
				t.Fatalf("MayResume(%d, %q) = %v, want %v", c.attempts, c.updatedAt, got, c.want)
			}
		})
	}
}

// ───────────────────── sanitize / dir / prompts ─────────────────────

func TestFilterXss(t *testing.T) {
	got := filterXss("<b>hi</b> & <i>there</i>")
	if got != "hi &amp; &lt;i&gt;there&lt;/i&gt;" && got != "hi &amp; there" {
		t.Fatalf("filterXss = %q", got)
	}
	if strings.Contains(got, "<") {
		t.Fatalf("filterXss leaked a tag: %q", got)
	}
	// URL-shaped input is only strip-tagged (no escaping).
	url := filterXss("https://example.com/a?b=1&c=2")
	if !strings.HasPrefix(url, "https://") || strings.Contains(url, "&amp;") {
		t.Fatalf("url filterXss = %q", url)
	}

	// A domain at the start is URL-shaped (strip only); a domain mid-string is
	// ordinary text (escaped).
	if got := filterXss("www.example.com/x?y=1&z=2"); strings.Contains(got, "&amp;") {
		t.Fatalf("leading-domain filterXss = %q, want unescaped", got)
	}
	if got := filterXss("see www.example.com for & details"); !strings.Contains(got, "&amp;") {
		t.Fatalf("mid-string-domain filterXss = %q, want escaped", got)
	}
}

func TestNormalizeHex(t *testing.T) {
	cases := map[string]string{
		"#F00":      "#ff0000",
		"#A1B2C3":   "#a1b2c3",
		"#12345678": "#123456",
		"#GGG":      "#ggg",
	}
	for in, want := range cases {
		if got := normalizeHex(in); got != want {
			t.Fatalf("normalizeHex(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestResolveThemeDir(t *testing.T) {
	svc, _, _, _ := newTestService(enabledConfig(), nil, nil, nil)
	svc.SetNow(func() time.Time { return fixedTime(0) })

	// explicit dir wins.
	dir, name := svc.resolveThemeDir(strptr("Neo Theme"), strptr("neo"), nil, nil)
	if dir != "neo" || name != "Neo Theme" {
		t.Fatalf("resolve = (%q, %q)", dir, name)
	}

	// no dir → slug from name.
	dir, _ = svc.resolveThemeDir(strptr("My Cool Theme"), nil, nil, nil)
	if dir != "mycooltheme" {
		t.Fatalf("slug dir = %q", dir)
	}

	// no name, no dir → name "AI Theme" slugged to "aitheme".
	dir, name = svc.resolveThemeDir(nil, nil, nil, nil)
	if name != "AI Theme" || dir != "aitheme" {
		t.Fatalf("fallback = (%q, %q)", dir, name)
	}

	// name starting with a digit can't start the dir → ai<ts>.
	dir, _ = svc.resolveThemeDir(strptr("123 theme"), nil, nil, nil)
	if dir[0] < 'a' || dir[0] > 'z' {
		t.Fatalf("dir must start with a letter: %q", dir)
	}
}

func TestNormalizeRequestedDirAndSlug(t *testing.T) {
	if got := normalizeRequestedDir(strptr("  MyDir_1 ")); got != "mydir_1" {
		t.Fatalf("normalizeRequestedDir = %q", got)
	}
	if got := normalizeRequestedDir(strptr("a!!b c")); got != "abc" {
		t.Fatalf("normalizeRequestedDir = %q", got)
	}
	if got := slugTheme("Hello World!", 123); got != "helloworld" {
		t.Fatalf("slugTheme = %q", got)
	}
}

func TestBuildImagePrompt(t *testing.T) {
	p := buildImagePrompt("logo", "My<b>Site</b>", "#ff0000", "no text")
	if !strings.Contains(p, "MySite") || !strings.Contains(p, "#ff0000") || !strings.Contains(p, "Additional requirements: no text") {
		t.Fatalf("logo prompt = %q", p)
	}
	a := buildImagePrompt("avatar", "", "", "")
	if !strings.Contains(a, "avatar") || strings.Contains(a, "Accent color") {
		t.Fatalf("avatar prompt = %q", a)
	}
}

func TestPermissionPointConstant(t *testing.T) {
	if PermissionGenerate != "theme_ai.generate" {
		t.Fatalf("PermissionGenerate = %q", PermissionGenerate)
	}
	if QueueTask != "ai.task" || TaskKindTheme != "theme_a" || TaskKindImage != "theme_image" {
		t.Fatal("exported constants drifted")
	}
}

// ───────────────────── helpers ─────────────────────

func strptr(s string) *string { return &s }

func base64Of(s string) string {
	const b64 = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	var out strings.Builder
	for i := 0; i < len(s); i += 3 {
		var b [3]byte
		n := copy(b[:], s[i:])
		out.WriteByte(b64[b[0]>>2])
		if n == 1 {
			out.WriteByte(b64[(b[0]&0x03)<<4])
			out.WriteString("==")
		} else if n == 2 {
			out.WriteByte(b64[(b[0]&0x03)<<4|b[1]>>4])
			out.WriteByte(b64[(b[1]&0x0f)<<2])
			out.WriteByte('=')
		} else {
			out.WriteByte(b64[(b[0]&0x03)<<4|b[1]>>4])
			out.WriteByte(b64[(b[1]&0x0f)<<2|b[2]>>6])
			out.WriteByte(b64[b[2]&0x3f])
		}
	}
	return out.String()
}
