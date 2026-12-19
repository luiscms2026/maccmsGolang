package sitemapbuild

import (
	"context"
	"errors"
	"strings"
	"testing"

	ssrsitemap "github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sitemapbuild"
)

// fakeBuilder is the synthetic Builder the tests inject. It records the context
// it was called with so a test can assert the command propagates the caller's
// context, and returns the configured summaries/error.
type fakeBuilder struct {
	summaries []ssrsitemap.Summary
	err       error
	gotCtx    context.Context
}

func (f *fakeBuilder) Build(ctx context.Context) ([]ssrsitemap.Summary, error) {
	f.gotCtx = ctx
	return f.summaries, f.err
}

// TestD05 is the D05 domain entry for the sitemap:build command body. It
// aggregates the command's positive and negative cases so
// `go test -run '^TestD05$'` runs real cases (no zero-test pass).
func TestD05(t *testing.T) {
	t.Run("build_error_fails_closed", TestRunBuildErrorFailsClosed)
	t.Run("nil_builder_fails_closed", TestRunNilBuilderFailsClosed)
	t.Run("empty_summaries_info_line", TestRunEmptySummariesInfoLine)
	t.Run("single_summary_line", TestRunSingleSummaryLine)
	t.Run("multiple_summary_lines_in_order", TestRunMultipleSummaryLines)
	t.Run("context_forwarded_to_builder", TestRunForwardsContext)
}

// TestRunBuildErrorFailsClosed pins the fail-closed contract: a build error is
// returned (wrapped) so the command layer maps it to a failed run / non-zero
// exit. It must never be swallowed into a success.
func TestRunBuildErrorFailsClosed(t *testing.T) {
	ctx := context.Background()
	buildErr := errors.New("object store write failed")
	h := New(&fakeBuilder{err: buildErr})

	out, err := h.Run(ctx)
	if err == nil {
		t.Fatalf("Run = (%q, nil), want a wrapped build error", out)
	}
	if !errors.Is(err, buildErr) {
		t.Fatalf("Run error = %v, want it to wrap %v", err, buildErr)
	}
	if !strings.Contains(err.Error(), "sitemap:build") {
		t.Fatalf("Run error %q does not carry the sitemap:build command prefix", err)
	}
	if out != "" {
		t.Fatalf("Run output on error = %q, want empty", out)
	}
}

// TestRunNilBuilderFailsClosed pins the missing-dependency contract: a Handler
// built with a nil builder reports errNotWired instead of panicking or faking a
// success.
func TestRunNilBuilderFailsClosed(t *testing.T) {
	ctx := context.Background()
	h := New(nil)

	out, err := h.Run(ctx)
	if !errors.Is(err, errNotWired) {
		t.Fatalf("Run(nil builder) = (%q, %v), want errNotWired", out, err)
	}
	if out != "" {
		t.Fatalf("Run(nil builder) output = %q, want empty", out)
	}
}

// TestRunEmptySummariesInfoLine pins the v11 empty-summary contract: no
// participating domains is a legitimate exit-0 outcome rendered as the info
// line, not an error.
func TestRunEmptySummariesInfoLine(t *testing.T) {
	ctx := context.Background()
	h := New(&fakeBuilder{summaries: []ssrsitemap.Summary{}})

	out, err := h.Run(ctx)
	if err != nil {
		t.Fatalf("Run(empty) = %v, want nil (exit 0)", err)
	}
	if out != noDomainsInfo {
		t.Fatalf("Run(empty) output = %q, want %q", out, noDomainsInfo)
	}
}

// TestRunSingleSummaryLine pins the v11 per-domain summary format for one
// domain.
func TestRunSingleSummaryLine(t *testing.T) {
	ctx := context.Background()
	h := New(&fakeBuilder{summaries: []ssrsitemap.Summary{
		{Domain: "main.example", BindType: "site", ShardCount: 3, URLCount: 1250},
	}})

	out, err := h.Run(ctx)
	if err != nil {
		t.Fatalf("Run = %v, want nil", err)
	}
	want := "domain=main.example bind_type=site shard_count=3 url_count=1250"
	if out != want {
		t.Fatalf("Run output = %q, want %q", out, want)
	}
}

// TestRunMultipleSummaryLines pins build order preservation and newline
// joining for multiple domains.
func TestRunMultipleSummaryLines(t *testing.T) {
	ctx := context.Background()
	h := New(&fakeBuilder{summaries: []ssrsitemap.Summary{
		{Domain: "main.example", BindType: "site", ShardCount: 2, URLCount: 900},
		{Domain: "drama.example", BindType: "type", ShardCount: 1, URLCount: 120},
	}})

	out, err := h.Run(ctx)
	if err != nil {
		t.Fatalf("Run = %v, want nil", err)
	}
	want := "domain=main.example bind_type=site shard_count=2 url_count=900\n" +
		"domain=drama.example bind_type=type shard_count=1 url_count=120"
	if out != want {
		t.Fatalf("Run output = %q, want %q", out, want)
	}
}

// TestRunForwardsContext pins that the command hands the caller's context to
// the builder unchanged (cancellation / timeouts reach the orchestrator).
func TestRunForwardsContext(t *testing.T) {
	ctx := context.Background()
	f := &fakeBuilder{summaries: []ssrsitemap.Summary{
		{Domain: "main.example", BindType: "site", ShardCount: 1, URLCount: 1},
	}}
	h := New(f)

	if _, err := h.Run(ctx); err != nil {
		t.Fatalf("Run = %v, want nil", err)
	}
	if f.gotCtx != ctx {
		t.Fatalf("builder received a different context than the caller's")
	}
}
