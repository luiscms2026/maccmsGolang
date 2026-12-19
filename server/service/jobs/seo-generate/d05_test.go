package seogenerate

import (
	"context"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/contentseo"
)

// seedVodContent seeds a vod content row for each id (status-agnostic content;
// the command's Store owns the approved set, contentseo's MemoryStore owns the
// row snapshot Prepare reads).
func seedVodContent(store *contentseo.MemoryStore, ids ...int64) {
	for _, id := range ids {
		store.SeedContent(contentseo.MidVod, id, contentseo.Content{
			Name:    "Interstellar",
			Sub:     "A journey",
			Content: "$$$<p>Space <b>exploration</b>.</p>",
			Blurb:   "A crew travels through a wormhole.",
			Year:    "2014",
			Area:    "USA",
			Lang:    "en",
		})
	}
}

// seedArtContent seeds an art content row for each id.
func seedArtContent(store *contentseo.MemoryStore, ids ...int64) {
	for _, id := range ids {
		store.SeedContent(contentseo.MidArt, id, contentseo.Content{
			Name:    "The Art of Go",
			Content: "$$$<p>An in-depth article.</p>",
			Blurb:   "A deep dive into Go.",
			Year:    "2024",
			Area:    "CN",
			Lang:    "zh-Hans",
		})
	}
}

// fallbackConfig returns an ai_seo config where generation is disabled, so the
// command's generate path falls back (status=2) — the v11 "未配置走降级也计 ok"
// path. It never makes a real outbound call.
func fallbackConfig() contentseo.ConfigProvider {
	return func() contentseo.Config { return contentseo.Config{SiteName: "Test Site"} }
}

// TestD05 is the domain acceptance entry for the D05 seo:generate command
// (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD05$'). It
// aggregates the issue #1010 command contract (v11
// tests/Feature/Seo/SeoGenerateCommandIssue1010Test.php):
//
//   - 验收 1: --mid=3 → "invalid mid, use 1 or 2", exit 0, no generation.
//   - 验收 2: --limit=2 on 3 approved + 1 unapproved vods → the top-2 approved
//     ids by id desc, in that order.
//   - 验收 3: --id ignores audit status; --id of a missing row → "<table> not
//     found"; --limit=0 → treated as 1.
//   - 验收 4: --mid=2 processes art; a missing art id → "art not found".
//
// The command has no trace.tsv V id (commands live in reference/raw/commands.tsv,
// not the HTTP V ledger) and no cases.tsv G scenario; its behavior is locked by
// the v11 CLI test above. All assertions run on in-memory stores with synthetic
// data only.
func TestD05(t *testing.T) {
	ctx := context.Background()

	t.Run("E1/invalid_mid_prints_and_generates_nothing", func(t *testing.T) {
		ids := NewMemoryStore()
		ids.SeedApproved(MidVod, 1, 2, 3)
		content := contentseo.NewMemoryStore()
		seedVodContent(content, 1, 2, 3)
		svc := contentseo.New(content, fallbackConfig(), nil, nil)
		cmd := New(ids, svc, nil)

		res, err := cmd.Run(ctx, 3, 100, 0)
		if err != nil {
			t.Fatalf("Run(mid=3) err = %v, want nil (exit 0)", err)
		}
		assertLines(t, res, []string{"invalid mid, use 1 or 2"})
		if content.RowCount() != 0 {
			t.Fatalf("seo_ai_result rows = %d, want 0 (invalid mid generates nothing)", content.RowCount())
		}
	})

	t.Run("E1/limit_2_processes_top_2_approved_desc", func(t *testing.T) {
		// approved vods a=10, b=20, c=30; unapproved d=40 is not in the approved set.
		ids := NewMemoryStore()
		ids.SeedApproved(MidVod, 10, 20, 30)
		content := contentseo.NewMemoryStore()
		seedVodContent(content, 10, 20, 30, 40)
		svc := contentseo.New(content, fallbackConfig(), nil, nil)
		cmd := New(ids, svc, nil)

		res, err := cmd.Run(ctx, MidVod, 2, 0)
		if err != nil {
			t.Fatalf("Run err = %v", err)
		}
		assertLines(t, res, []string{"ok: 30", "ok: 20", "done, success=2, fail=0"})
		// Only the two processed rows persisted; the unapproved id 40 was not
		// listed, and id 10 was beyond the limit.
		if _, err := content.FindResult(ctx, MidVod, 30, "zh-Hans"); err != nil {
			t.Fatalf("FindResult(30): %v", err)
		}
		if row, err := content.FindResult(ctx, MidVod, 10, "zh-Hans"); err != nil || row != nil {
			t.Fatalf("FindResult(10) = (%v, %v), want (nil, nil) — id 10 beyond limit", row, err)
		}
	})

	t.Run("E1/default_limit_and_mid_processes_all_approved_not_unapproved", func(t *testing.T) {
		ids := NewMemoryStore()
		ids.SeedApproved(MidVod, 10, 20, 30) // unapproved 40 absent
		content := contentseo.NewMemoryStore()
		seedVodContent(content, 10, 20, 30, 40)
		svc := contentseo.New(content, fallbackConfig(), nil, nil)
		cmd := New(ids, svc, nil)

		res, err := cmd.Run(ctx, MidVod, 100, 0)
		if err != nil {
			t.Fatalf("Run err = %v", err)
		}
		assertLines(t, res, []string{"ok: 30", "ok: 20", "ok: 10", "done, success=3, fail=0"})
		if row, err := content.FindResult(ctx, MidVod, 40, "zh-Hans"); err != nil || row != nil {
			t.Fatalf("FindResult(40) = (%v, %v), want (nil, nil) — unapproved not listed", row, err)
		}
	})

	t.Run("E1/id_ignores_audit_status", func(t *testing.T) {
		ids := NewMemoryStore() // empty approved set
		content := contentseo.NewMemoryStore()
		seedVodContent(content, 40) // unapproved row, still processable via --id
		svc := contentseo.New(content, fallbackConfig(), nil, nil)
		cmd := New(ids, svc, nil)

		res, err := cmd.Run(ctx, MidVod, 100, 40)
		if err != nil {
			t.Fatalf("Run(id=40) err = %v", err)
		}
		assertLines(t, res, []string{"ok: 40", "done, success=1, fail=0"})
	})

	t.Run("E1/id_missing_reports_vod_not_found", func(t *testing.T) {
		ids := NewMemoryStore()
		content := contentseo.NewMemoryStore()
		svc := contentseo.New(content, fallbackConfig(), nil, nil)
		cmd := New(ids, svc, nil)

		res, err := cmd.Run(ctx, MidVod, 100, 99999999)
		if err != nil {
			t.Fatalf("Run(id=99999999) err = %v", err)
		}
		assertLines(t, res, []string{"fail: 99999999 - vod not found", "done, success=0, fail=1"})
	})

	t.Run("E1/limit_0_treated_as_1", func(t *testing.T) {
		ids := NewMemoryStore()
		ids.SeedApproved(MidVod, 10, 20, 30)
		content := contentseo.NewMemoryStore()
		seedVodContent(content, 10, 20, 30)
		svc := contentseo.New(content, fallbackConfig(), nil, nil)
		cmd := New(ids, svc, nil)

		res, err := cmd.Run(ctx, MidVod, 0, 0)
		if err != nil {
			t.Fatalf("Run(limit=0) err = %v", err)
		}
		assertLines(t, res, []string{"ok: 30", "done, success=1, fail=0"})
	})

	t.Run("E1/mid_2_processes_art_and_missing_art_not_found", func(t *testing.T) {
		ids := NewMemoryStore()
		ids.SeedApproved(MidArt, 11)
		content := contentseo.NewMemoryStore()
		seedArtContent(content, 11)
		svc := contentseo.New(content, fallbackConfig(), nil, nil)
		cmd := New(ids, svc, nil)

		res, err := cmd.Run(ctx, MidArt, 100, 0)
		if err != nil {
			t.Fatalf("Run(mid=2) err = %v", err)
		}
		assertLines(t, res, []string{"ok: 11", "done, success=1, fail=0"})

		miss, err := cmd.Run(ctx, MidArt, 100, 99999999)
		if err != nil {
			t.Fatalf("Run(mid=2, id=99999999) err = %v", err)
		}
		assertLines(t, miss, []string{"fail: 99999999 - art not found", "done, success=0, fail=1"})
	})
}

// assertLines compares the result's line sequence and counts exactly.
func assertLines(t *testing.T, res Result, want []string) {
	t.Helper()
	if len(res.Lines) != len(want) {
		t.Fatalf("lines = %#v, want %#v", res.Lines, want)
	}
	for i := range want {
		if res.Lines[i] != want[i] {
			t.Fatalf("line[%d] = %q, want %q (full: %#v)", i, res.Lines[i], want[i], res.Lines)
		}
	}
}
