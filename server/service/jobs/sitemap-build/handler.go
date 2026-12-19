// Package sitemapbuild implements the sitemap:build command body (D05,
// reference/raw/commands.tsv:51 — app/common/command/SitemapBuild.php:24),
// the v11 `php think sitemap:build` equivalent. It is a real handler: it runs
// the sibling orchestration service/ssr/sitemapbuild.Service.Build and renders
// its per-domain summary, and it fails closed on any build error — it never
// fabricates a success, never silently no-ops, and never resolves the build
// work itself (the orchestrator owns that).
//
// v11 SitemapBuild::execute() prints one summary line per generated domain and
// returns exit 0 for an empty summary set ("no domains to generate" is a
// legitimate, non-error outcome, not a build failure). A build exception maps
// to a non-zero exit — the command layer surfaces it as a visible failure. This
// handler reproduces exactly that split: a non-nil error is returned to the
// caller (which maps it to a failed schedule run / non-zero exit), while an
// empty result is an info line with a nil error.
//
// # Out of scope (left to the integrator's serial wiring)
//
//   - The schedule registration: the `sitemap_build` ScheduleRegistry entry
//     (command sitemap:build, daily_at 04:50) and the dispatch in the
//     schedule.run worker's Runner belong to the 16 jobs wiring, not this
//     package. The HTTP adapter (api/v1/cmsadmin/sitemaps) already enqueues
//     `sitemap_build` through schedule.ScheduleService.Trigger; this package
//     supplies the command body the worker invokes.
//   - The production adapter assembly: sitemapbuild.Service.New requires the
//     real DomainProvider / ContentStore / ObjectStore GORM+Valkey+object-store
//     adapters, which the integrator wires. This package only holds the
//     command-shaped boundary (Builder), so a test can back it with a fake and
//     production can pass the fully constructed *sitemapbuild.Service.
package sitemapbuild

import (
	"context"
	"errors"
	"fmt"
	"strings"

	ssrsitemap "github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sitemapbuild"
)

// noDomainsInfo is the v11 SitemapBuild::execute empty-summary message (the
// console decoration stripped — Go command output is plain text, matching the
// sibling bufferflush/update command outputs).
const noDomainsInfo = "没有可生成 sitemap 的域名（未配置站点主域，也没有已启用的绑定域名）"

// errNotWired is returned when Run is called on a Handler built without a
// builder — a programming error surfaced as a visible failure, never a panic.
var errNotWired = errors.New("sitemapbuild: builder not wired (missing dependency)")

// Builder is the build boundary the command invokes. A fully constructed
// *ssrsitemap.Service satisfies it; tests back it with a synthetic fake. The
// command never calls any other method, so the boundary is exactly one call.
type Builder interface {
	Build(ctx context.Context) ([]ssrsitemap.Summary, error)
}

// Handler is the sitemap:build command body (v11 SitemapBuild::execute).
type Handler struct {
	builder Builder
}

// New returns a Handler over builder. A nil builder is surfaced by Run as
// errNotWired (fail-closed), not a panic — mirroring the schedule worker's
// validateDeps contract that a missing dependency is a visible error.
func New(builder Builder) *Handler {
	return &Handler{builder: builder}
}

// Run executes one sitemap build pass and renders the v11 command output.
//
// The v11 SitemapBuild::execute contract:
//
//   - build error → returned as a wrapped error (fail-closed; the caller maps a
//     non-nil error to a failed run / non-zero exit), never a fake success;
//   - zero summaries (no site main domain and no enabled bind domain) → the
//     noDomainsInfo line with a nil error (exit 0 — v11 returns 0 here);
//   - otherwise one "domain=… bind_type=… shard_count=… url_count=…" line per
//     summary in build order, with a nil error (exit 0).
//
// Run never mutates the builder and is safe to call again (each call is an
// independent build pass).
func (h *Handler) Run(ctx context.Context) (string, error) {
	if h.builder == nil {
		return "", errNotWired
	}

	summaries, err := h.builder.Build(ctx)
	if err != nil {
		return "", fmt.Errorf("sitemap:build: %w", err)
	}
	if len(summaries) == 0 {
		return noDomainsInfo, nil
	}

	var b strings.Builder
	for i, s := range summaries {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "domain=%s bind_type=%s shard_count=%d url_count=%d",
			s.Domain, s.BindType, s.ShardCount, s.URLCount)
	}
	return b.String(), nil
}
