package seogenerate

import (
	"context"
	"errors"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/contentseo"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/driver"
)

// aiConfig returns an ai_seo config with generation enabled, so the command's
// generate path actually calls the (fake) driver. The fake driver never makes a
// real outbound call.
func aiConfig() contentseo.ConfigProvider {
	return func() contentseo.Config {
		return contentseo.Config{
			Enabled:  true,
			APIKey:   "synthetic-key",
			Provider: "openai",
			APIBase:  "https://example.invalid/v1",
			Model:    "gpt-4o-mini",
			Timeout:  20,
			SiteName: "Test Site",
		}
	}
}

// TestRunAISuccessPathWritesStatus1 locks the v11 "AI 成功写入 status=1" path
// (issue #1010 验收 4): with ai_seo enabled and the driver returning a valid
// JSON triple, each processed row persists a status=1 seo_ai_result with the AI
// title, and the driver is called once per row.
func TestRunAISuccessPathWritesStatus1(t *testing.T) {
	ctx := context.Background()
	ids := NewMemoryStore()
	ids.SeedApproved(MidVod, 20, 30)
	content := contentseo.NewMemoryStore()
	seedVodContent(content, 20, 30)
	fake := &driver.FakeDriver{Result: driver.Result{Text: `{"title":"AI 标题","keywords":"k1,k2","description":"AI 描述"}`, OutputTokens: 12}}
	svc := contentseo.New(content, aiConfig(), fake, nil)
	cmd := New(ids, svc, nil)

	res, err := cmd.Run(ctx, MidVod, 2, 0)
	if err != nil {
		t.Fatalf("Run err = %v", err)
	}
	assertLines(t, res, []string{"ok: 30", "ok: 20", "done, success=2, fail=0"})
	if len(fake.Calls) != 2 {
		t.Fatalf("driver calls = %d, want 2", len(fake.Calls))
	}
	for _, rid := range []int64{20, 30} {
		row, err := content.FindResult(ctx, MidVod, rid, "zh-Hans")
		if err != nil {
			t.Fatalf("FindResult(%d): %v", rid, err)
		}
		if row == nil || row.Status != contentseo.StatusGenerated {
			t.Fatalf("row(%d) status = %v, want generated(1)", rid, rowStatus(row))
		}
		if row != nil && row.Title != "AI 标题" {
			t.Fatalf("row(%d).Title = %q, want %q", rid, row.Title, "AI 标题")
		}
	}
}

// TestRunFallbackStillCountsOk locks the v11 "未配置/调用失败走降级也计 ok" path:
// with ai_seo disabled the generate falls back (status=2) but still counts as
// ok, never a failure.
func TestRunFallbackStillCountsOk(t *testing.T) {
	ctx := context.Background()
	ids := NewMemoryStore()
	ids.SeedApproved(MidVod, 10)
	content := contentseo.NewMemoryStore()
	seedVodContent(content, 10)
	svc := contentseo.New(content, fallbackConfig(), nil, nil)
	cmd := New(ids, svc, nil)

	res, err := cmd.Run(ctx, MidVod, 100, 0)
	if err != nil {
		t.Fatalf("Run err = %v", err)
	}
	assertLines(t, res, []string{"ok: 10", "done, success=1, fail=0"})
	row, err := content.FindResult(ctx, MidVod, 10, "zh-Hans")
	if err != nil {
		t.Fatalf("FindResult: %v", err)
	}
	if row == nil || row.Status != contentseo.StatusFallback {
		t.Fatalf("row status = %v, want fallback(2)", rowStatus(row))
	}
}

// errStore is a Store whose listing always fails.
type errStore struct{ err error }

func (e *errStore) ApprovedIDs(context.Context, int64, int) ([]int64, error) {
	return nil, e.err
}

// TestRunStoreErrorPropagates locks the fail-closed listing path: a failed id
// listing returns a non-nil error (the CLI layer maps it to a non-zero exit),
// and no "done" summary is produced — the pass is never reported as completed.
func TestRunStoreErrorPropagates(t *testing.T) {
	ctx := context.Background()
	content := contentseo.NewMemoryStore()
	svc := contentseo.New(content, fallbackConfig(), nil, nil)
	boom := errors.New("db unavailable")
	cmd := New(&errStore{err: boom}, svc, nil)

	res, err := cmd.Run(ctx, MidVod, 100, 0)
	if !errors.Is(err, boom) {
		t.Fatalf("Run err = %v, want the raw store error", err)
	}
	if len(res.Lines) != 0 || res.Success != 0 || res.Fail != 0 {
		t.Fatalf("Run res = %+v, want zero (no partial summary on listing failure)", res)
	}
}

// fakeGenerator records lang and scripts per-row errors for the error-path
// tests.
type fakeGenerator struct {
	prepareLang  []string
	prepareErr   error
	generateErr  error
	generateCall int
}

func (f *fakeGenerator) Prepare(_ context.Context, _, _ int64, lang string) (contentseo.Payload, error) {
	f.prepareLang = append(f.prepareLang, lang)
	return contentseo.Payload{}, f.prepareErr
}

func (f *fakeGenerator) Generate(context.Context, contentseo.Payload) (contentseo.SEO, error) {
	f.generateCall++
	return contentseo.SEO{}, f.generateErr
}

// TestRunGenerateErrorReportsFail locks the fail-closed generation path: a
// generate failure is reported as "fail: <id> - <reason>", never as "ok".
func TestRunGenerateErrorReportsFail(t *testing.T) {
	ctx := context.Background()
	ids := NewMemoryStore()
	ids.SeedApproved(MidVod, 10)
	gen := &fakeGenerator{generateErr: errors.New("upsert failed")}
	cmd := New(ids, gen, nil)

	res, err := cmd.Run(ctx, MidVod, 100, 0)
	if err != nil {
		t.Fatalf("Run err = %v, want nil (per-row failure is not a command error)", err)
	}
	assertLines(t, res, []string{"fail: 10 - upsert failed", "done, success=0, fail=1"})
	if gen.generateCall != 1 {
		t.Fatalf("generate calls = %d, want 1", gen.generateCall)
	}
}

// TestRunPrepareValidationReportsFail locks the lang-validation fail-closed
// path: an unknown lang (config.lang.default misconfigured) surfaces as
// "fail: <id> - validation_failed" and is never reported ok.
func TestRunPrepareValidationReportsFail(t *testing.T) {
	ctx := context.Background()
	ids := NewMemoryStore()
	ids.SeedApproved(MidVod, 10)
	gen := &fakeGenerator{prepareErr: contentseo.ErrValidation}
	cmd := New(ids, gen, func() string { return "xx" }) // not one of the nine languages

	res, err := cmd.Run(ctx, MidVod, 100, 0)
	if err != nil {
		t.Fatalf("Run err = %v", err)
	}
	assertLines(t, res, []string{"fail: 10 - validation_failed", "done, success=0, fail=1"})
}

// TestRunPrepareNotFoundReportsTableNotFound locks the v11 not-found wording:
// a missing row surfaces as "<table> not found" (vod/art), never a silent ok.
func TestRunPrepareNotFoundReportsTableNotFound(t *testing.T) {
	ctx := context.Background()
	ids := NewMemoryStore()
	ids.SeedApproved(MidArt, 11)
	gen := &fakeGenerator{prepareErr: contentseo.ErrNotFound}
	cmd := New(ids, gen, nil)

	res, err := cmd.Run(ctx, MidArt, 100, 0)
	if err != nil {
		t.Fatalf("Run err = %v", err)
	}
	assertLines(t, res, []string{"fail: 11 - art not found", "done, success=0, fail=1"})
}

// TestRunNilDependenciesFailClosed locks the fail-closed construction path: a
// nil store or generator makes Run return a visible error (non-nil), never a
// fake success or a panic.
func TestRunNilDependenciesFailClosed(t *testing.T) {
	ctx := context.Background()
	ids := NewMemoryStore()
	ids.SeedApproved(MidVod, 10)

	res, err := New(nil, &fakeGenerator{}, nil).Run(ctx, MidVod, 100, 0)
	if err == nil || len(res.Lines) != 0 {
		t.Fatalf("nil store: err = %v, res = %+v, want non-nil error and zero result", err, res)
	}

	res, err = New(ids, nil, nil).Run(ctx, MidVod, 100, 0)
	if err == nil || len(res.Lines) != 0 {
		t.Fatalf("nil generator: err = %v, res = %+v, want non-nil error and zero result", err, res)
	}
}

// TestRunLangResolution locks the v11 lang resolution: the configured
// lang.default is passed through, and an empty value falls back to "zh-Hans".
func TestRunLangResolution(t *testing.T) {
	ctx := context.Background()
	ids := NewMemoryStore()
	ids.SeedApproved(MidVod, 10)

	t.Run("configured_lang_passed_through", func(t *testing.T) {
		gen := &fakeGenerator{}
		cmd := New(ids, gen, func() string { return "en" })
		if _, err := cmd.Run(ctx, MidVod, 100, 0); err != nil {
			t.Fatalf("Run err = %v", err)
		}
		if len(gen.prepareLang) != 1 || gen.prepareLang[0] != "en" {
			t.Fatalf("prepare lang = %v, want [en]", gen.prepareLang)
		}
	})

	t.Run("empty_lang_falls_back_to_zh-Hans", func(t *testing.T) {
		gen := &fakeGenerator{}
		cmd := New(ids, gen, func() string { return "" })
		if _, err := cmd.Run(ctx, MidVod, 100, 0); err != nil {
			t.Fatalf("Run err = %v", err)
		}
		if len(gen.prepareLang) != 1 || gen.prepareLang[0] != "zh-Hans" {
			t.Fatalf("prepare lang = %v, want [zh-Hans]", gen.prepareLang)
		}
	})

	t.Run("nil_lang_defaults", func(t *testing.T) {
		gen := &fakeGenerator{}
		cmd := New(ids, gen, nil)
		if _, err := cmd.Run(ctx, MidVod, 100, 0); err != nil {
			t.Fatalf("Run err = %v", err)
		}
		if len(gen.prepareLang) != 1 || gen.prepareLang[0] != "zh-Hans" {
			t.Fatalf("prepare lang = %v, want [zh-Hans]", gen.prepareLang)
		}
	})
}

// TestResultStringRendersLines locks the output rendering: each line on its own
// line, no trailing newline.
func TestResultStringRendersLines(t *testing.T) {
	r := Result{Lines: []string{"ok: 1", "done, success=1, fail=0"}, Success: 1}
	if got := r.String(); got != "ok: 1\ndone, success=1, fail=0" {
		t.Fatalf("String() = %q, want %q", got, "ok: 1\ndone, success=1, fail=0")
	}
}

// rowStatus formats a row's status (nil-safe) for failure messages.
func rowStatus(row *contentseo.Row) any {
	if row == nil {
		return "<nil>"
	}
	return row.Status
}
