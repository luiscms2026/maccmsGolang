package hot

import (
	"context"
	"reflect"
	"testing"
	"time"
)

// TestD04 is the D04 domain acceptance entry for the production hot.Repository
// GORM adapter (docs/AGENTS.md requires a TestDxx entry per slice; run with
// `go test ./service/search/... -run '^TestD04$' -count=1 -v`). It aggregates
// the card assertions from 04-search.md A3 + G7 owned by this slice:
//
//  1. search_query_log rows within the rolling created_at >= since window
//     aggregate into count-ordered hot words (empty keywords and rows before
//     the window are dropped);
//  2. the legacy.search_hot config words are read as count-always-0 config
//     items, merged after the aggregated items.
//
// The granular TestXxx tests in gorm_test.go cover the individual adapter
// branches; this entry drives the real hot.Service over the production
// GormRepository against SQLite, so a `-run '^TestD04$'` run is never empty and
// never delegates to the in-memory memRepo.
func TestD04(t *testing.T) {
	ctx := context.Background()

	t.Run("G07/log_rows_aggregate_and_window_filter", func(t *testing.T) {
		db := openHotDB(t)
		svc := New(NewGormRepository(db))
		now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
		svc.now = func() time.Time { return now }

		seedLogRow(t, db, "alpha", now.Add(-time.Hour))
		seedLogRow(t, db, "alpha", now.Add(-2*time.Hour))
		seedLogRow(t, db, "beta", now.Add(-3*time.Hour))
		seedLogRow(t, db, "", now.Add(-time.Hour))            // empty keyword dropped
		seedLogRow(t, db, "stale", now.Add(-31*24*time.Hour)) // before the 30-day window

		got, err := svc.HotWords(ctx, 15, 30)
		if err != nil {
			t.Fatalf("HotWords: %v", err)
		}
		want := []HotWord{{Keyword: "alpha", Count: 2}, {Keyword: "beta", Count: 1}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("HotWords = %#v, want %#v", got, want)
		}
	})

	t.Run("G07/config_words_merge_as_count_zero", func(t *testing.T) {
		db := openHotDB(t)
		svc := New(NewGormRepository(db))
		now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
		svc.now = func() time.Time { return now }

		seedLogRow(t, db, "logged", now.Add(-time.Hour))
		seedConfig(t, db, "legacy", "search_hot", `["站长词，另一个词"]`)

		got, err := svc.Hot(ctx, 15, 30)
		if err != nil {
			t.Fatalf("Hot: %v", err)
		}
		wantItems := []HotWord{{Keyword: "logged", Count: 1}}
		if !reflect.DeepEqual(got.Items, wantItems) {
			t.Fatalf("Hot().Items = %#v, want %#v", got.Items, wantItems)
		}
		wantConfig := []HotWord{{Keyword: "站长词", Count: 0}, {Keyword: "另一个词", Count: 0}}
		if !reflect.DeepEqual(got.ConfigItems, wantConfig) {
			t.Fatalf("Hot().ConfigItems = %#v, want %#v", got.ConfigItems, wantConfig)
		}
	})
}
