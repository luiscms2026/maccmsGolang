package bufferflush

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/buffer"
	livehits "github.com/flipped-aurora/gin-vue-admin/server/service/live/hits"
	vodcounter "github.com/flipped-aurora/gin-vue-admin/server/service/vod/counter"
	"gorm.io/gorm"
)

// The three delivered hit-count buffers map onto the two already-delivered
// merge transforms:
//
//   - vod_hits       → vodcounter.Merge      (rolling four-segment reset)
//   - vod_hits_total → vodcounter.MergeTotal (hits column only, issue #7)
//   - live_hits      → livehits.Merge        (non-rolling four-column add)
//
// This package reuses those pure transforms verbatim; it only owns the
// read/modify/write against the real vod / live columns. Every other v11
// buffer name (art_hits, manga_hits, *_digg, *_score, search_query_log, …) has
// no delivered Go counter slice yet and is therefore NOT registered — those
// names are unsupported, not silently flushed.
//
// The v11 ContentHitsFlusher emits one atomic UPDATE ... JOIN (VALUES ...)
// statement for a whole chunk; SQLite has no MySQL VALUES-join and no
// LEAST/CAST(x AS SIGNED), so each flusher applies the same per-row result with
// a read (SELECT the five counter columns) + merge + UPDATE, wrapped in the
// caller's transaction. The saturation is applied by the merge transforms, so
// the SQL stays a plain SET and is portable to MySQL via GORM's dialect.
// A member whose row no longer exists is dropped (v11 UPDATE ... JOIN never
// re-inserts), and n==0 members are skipped (v11 `if ($n <= 0) continue`).

// hitFlusher is the shared read/merge/write adapter for the four-segment hit
// counters. mode selects which already-delivered merge transform runs.
type hitFlusher struct {
	name  string
	table string
	mode  hitMergeMode
	now   func() time.Time
}

type hitMergeMode int

const (
	mergeVodRolling  hitMergeMode = iota // vod_hits
	mergeVodTotal                        // vod_hits_total
	mergeLiveRolling                     // live_hits (non-rolling four-column add)
)

// Name implements buffer.Flusher.
func (f *hitFlusher) Name() string { return f.name }

// UpsertChunk implements buffer.Flusher.
func (f *hitFlusher) UpsertChunk(ctx context.Context, tx *gorm.DB, rows map[string]map[string]uint32) error {
	for member, fields := range rows {
		n := fields["hits"]
		if n == 0 {
			continue
		}
		id, err := strconv.ParseUint(member, 10, 32)
		if err != nil {
			return fmt.Errorf("bufferflush: %s: malformed member %q: %w", f.name, member, err)
		}
		snap, ok, err := f.findSnapshot(ctx, tx, uint32(id))
		if err != nil {
			return err
		}
		if !ok {
			continue // deleted row: dropped, not re-inserted
		}
		merged := f.merge(snap, n)
		if err := tx.WithContext(ctx).Exec(
			"UPDATE "+f.table+" SET hits = ?, hits_day = ?, hits_week = ?, hits_month = ?, hits_at = ? WHERE id = ?",
			merged.Hits, merged.HitsDay, merged.HitsWeek, merged.HitsMonth,
			time.Unix(merged.HitsAt, 0).UTC(), uint32(id),
		).Error; err != nil {
			return err
		}
	}
	return nil
}

// findSnapshot reads the five counter columns for id and reports whether the
// row exists. A missing row yields (zero, false, nil); only a storage failure
// yields a non-nil error.
func (f *hitFlusher) findSnapshot(ctx context.Context, tx *gorm.DB, id uint32) (counterSnapshot, bool, error) {
	var row struct {
		Hits      uint32     `gorm:"column:hits"`
		HitsDay   uint32     `gorm:"column:hits_day"`
		HitsWeek  uint32     `gorm:"column:hits_week"`
		HitsMonth uint32     `gorm:"column:hits_month"`
		HitsAt    *time.Time `gorm:"column:hits_at"`
	}
	err := tx.WithContext(ctx).Table(f.table).
		Select("hits", "hits_day", "hits_week", "hits_month", "hits_at").
		Where("id = ?", id).
		Take(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return counterSnapshot{}, false, nil
		}
		return counterSnapshot{}, false, err
	}
	snap := counterSnapshot{
		Hits:      row.Hits,
		HitsDay:   row.HitsDay,
		HitsWeek:  row.HitsWeek,
		HitsMonth: row.HitsMonth,
		HitsAt:    unixOrZero(row.HitsAt),
	}
	return snap, true, nil
}

// merge applies the mode's already-delivered transform.
func (f *hitFlusher) merge(snap counterSnapshot, n uint32) counterSnapshot {
	switch f.mode {
	case mergeVodTotal:
		out := vodcounter.MergeTotal(vodcounter.Snapshot{
			Hits: snap.Hits, HitsDay: snap.HitsDay, HitsWeek: snap.HitsWeek, HitsMonth: snap.HitsMonth, HitsAt: snap.HitsAt,
		}, n)
		return counterSnapshot{Hits: out.Hits, HitsDay: out.HitsDay, HitsWeek: out.HitsWeek, HitsMonth: out.HitsMonth, HitsAt: out.HitsAt}
	case mergeLiveRolling:
		out := livehits.Merge(livehits.Snapshot{
			Hits: snap.Hits, HitsDay: snap.HitsDay, HitsWeek: snap.HitsWeek, HitsMonth: snap.HitsMonth, HitsAt: snap.HitsAt,
		}, n, f.now())
		return counterSnapshot{Hits: out.Hits, HitsDay: out.HitsDay, HitsWeek: out.HitsWeek, HitsMonth: out.HitsMonth, HitsAt: out.HitsAt}
	default: // mergeVodRolling
		out := vodcounter.Merge(vodcounter.Snapshot{
			Hits: snap.Hits, HitsDay: snap.HitsDay, HitsWeek: snap.HitsWeek, HitsMonth: snap.HitsMonth, HitsAt: snap.HitsAt,
		}, n, f.now())
		return counterSnapshot{Hits: out.Hits, HitsDay: out.HitsDay, HitsWeek: out.HitsWeek, HitsMonth: out.HitsMonth, HitsAt: out.HitsAt}
	}
}

// counterSnapshot is the package-local counter column view (identical shape to
// vodcounter.Snapshot / livehits.Snapshot; kept local so the merge transforms
// are the only cross-package dependency).
type counterSnapshot struct {
	Hits      uint32
	HitsDay   uint32
	HitsWeek  uint32
	HitsMonth uint32
	HitsAt    int64
}

// unixOrZero converts an optional DATETIME to a unix timestamp in seconds; nil
// (hits_at NULL) maps to 0, mirroring v11 HitsRoller::unixTs.
func unixOrZero(t *time.Time) int64 {
	if t == nil {
		return 0
	}
	return t.Unix()
}

// VodHitsFlusher returns the registered flusher for buffer name "vod_hits"
// (rolling four-segment merge into the vod table).
func VodHitsFlusher() buffer.Flusher {
	return &hitFlusher{name: "vod_hits", table: "vod", mode: mergeVodRolling, now: time.Now}
}

// VodHitsTotalFlusher returns the registered flusher for "vod_hits_total"
// (hits column only, issue #7).
func VodHitsTotalFlusher() buffer.Flusher {
	return &hitFlusher{name: "vod_hits_total", table: "vod", mode: mergeVodTotal, now: time.Now}
}

// LiveHitsFlusher returns the registered flusher for "live_hits" (non-rolling
// four-column add into the live table).
func LiveHitsFlusher() buffer.Flusher {
	return &hitFlusher{name: "live_hits", table: "live", mode: mergeLiveRolling, now: time.Now}
}
