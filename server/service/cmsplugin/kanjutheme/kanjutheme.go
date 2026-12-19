// Package kanjutheme implements the D07 built-in plugin `kanjutheme` business
// slice (v11 plugin/kanjutheme + app/common/service/plugin/kanjutheme): the
// member playlists (片单) and the watch calendar (追剧日历周快照), plus the
// per-member playback skip settings (跳过片头片尾). The theme route plugin
// itself (13 GET routes) is declared elsewhere (integration/pluginstate); this
// package owns the business tables and their rules.
//
// The slice owns exactly what the task names — the six tables and their rules:
//
//   - plugin_kanjutheme_playlist: user playlists. UK (user_id, system_key) and
//     UK share_code. A per-user system playlist (system_key="fav") is created
//     lazily and is undeletable / forced private. Ownership is enforced on
//     every write and every read of a private playlist (会员数据隔离).
//   - plugin_kanjutheme_playlist_item: UK (playlist_id, vod_id); cascade delete
//     with its playlist in one logical transaction.
//   - plugin_kanjutheme_playlist_favorite: UK (user_id, playlist_id); fav_count
//     is incremented/decremented atomically with the favorite row.
//   - plugin_kanjutheme_watch_calendar_snapshot: UK week_start_date (Monday).
//     Rebuilding a week reuses the same snapshot row — never a second row for
//     the same week — and only rewrites the reschedulable days, so a rebuild
//     never produces duplicate rows (周快照 UK week_start_date 重建覆盖不重复).
//   - plugin_kanjutheme_watch_calendar_item: UK (snapshot_id, bucket_date,
//     vod_id). Frozen days (<= today) keep their rows; future days are
//     recomputed each build.
//   - plugin_kanjutheme_skip_setting: UK (user_id, vod_id); per-member intro/
//     outro skip seconds, upserted.
//
// It is a self-contained slice: persistence is expressed through the Store
// interface and the MemoryStore backs tests with synthetic data only — no
// database, network or real data. The HTTP adapters (api/v1/cmsplugin/*), the
// GORM Store adapter, the schedule command registration and the theme SSR
// wiring are separate concerns (待联调), exactly like the other cmsplugin
// slices.
package kanjutheme

import (
	"crypto/rand"
	"errors"
	"math/big"
	"strconv"
	"strings"
	"time"
)

// Machine codes carried by this package's errors, matching v11 ErrorCode so the
// HTTP adapter maps them 1:1 (404/403/422/503 per ErrorCode.php:1381-1384).
const (
	CodeValidationFailed          = "validation_failed"
	CodePlaylistNotFound          = "kanjutheme_playlist_not_found"
	CodePlaylistForbidden         = "kanjutheme_playlist_forbidden"
	CodePlaylistSystemUndeletable = "kanjutheme_playlist_system_undeletable"
	CodeVodNotFound               = "kanjutheme_vod_not_found"
	CodeShareNotFound             = "kanjutheme_share_not_found"
	CodeDependencyUnavailable     = "dependency_unavailable"
	CodeNotFound                  = "not_found"
	CodeInternalError             = "internal_error"
)

// Sentinel errors, returned directly (unwrapped) so callers can use errors.Is.
var (
	ErrValidationFailed          = errors.New("kanjutheme: validation_failed")
	ErrPlaylistNotFound          = errors.New("kanjutheme: kanjutheme_playlist_not_found")
	ErrPlaylistForbidden         = errors.New("kanjutheme: kanjutheme_playlist_forbidden")
	ErrPlaylistSystemUndeletable = errors.New("kanjutheme: kanjutheme_playlist_system_undeletable")
	ErrVodNotFound               = errors.New("kanjutheme: kanjutheme_vod_not_found")
	ErrShareNotFound             = errors.New("kanjutheme: kanjutheme_share_not_found")
	ErrDependencyUnavailable     = errors.New("kanjutheme: dependency_unavailable")
	ErrSnapshotNotFound          = errors.New("kanjutheme: not_found")
	ErrInternalError             = errors.New("kanjutheme: internal_error")

	// ErrDuplicateKey is returned by the Store when an insert/update would
	// violate a unique key (share_code, (user_id, system_key), …). The
	// production GORM adapter surfaces the MySQL duplicate-key error; the
	// MemoryStore returns this sentinel for the same contract. It is internal:
	// the service layers translate it to a retry/re-read, never a 5xx.
	ErrDuplicateKey = errors.New("kanjutheme: duplicate key")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrPlaylistNotFound):
		return CodePlaylistNotFound
	case errors.Is(err, ErrPlaylistForbidden):
		return CodePlaylistForbidden
	case errors.Is(err, ErrPlaylistSystemUndeletable):
		return CodePlaylistSystemUndeletable
	case errors.Is(err, ErrVodNotFound):
		return CodeVodNotFound
	case errors.Is(err, ErrShareNotFound):
		return CodeShareNotFound
	case errors.Is(err, ErrDependencyUnavailable):
		return CodeDependencyUnavailable
	case errors.Is(err, ErrSnapshotNotFound):
		return CodeNotFound
	case errors.Is(err, ErrInternalError):
		return CodeInternalError
	default:
		return ""
	}
}

// Content kinds for watch-calendar items (v11 content_kind column).
const (
	KindSeries  = "series"
	KindAnime   = "anime"
	KindMovie   = "movie"
	KindVariety = "variety"
)

// kinds is the canonical kind order. Do not mutate.
var kinds = []string{KindSeries, KindAnime, KindMovie, KindVariety}

// KindOrder returns the four content kinds in declaration order (a copy).
func KindOrder() []string { return append([]string(nil), kinds...) }

// IsKind reports whether k is one of the four content kinds.
func IsKind(k string) bool {
	for _, x := range kinds {
		if k == x {
			return true
		}
	}
	return false
}

// Playlist kinds (v11 playlist.kind column).
const (
	PlaylistKindMovies   = "movies"
	PlaylistKindMidnight = "midnight"
)

// SystemKeyFav is the system_key of the per-user system favorites playlist.
const SystemKeyFav = "fav"

// Share code alphabet and length (v11 PlaylistService::generateShareCode):
// 8 chars from a 32-char alphabet without I/O/0/1 to avoid ambiguity.
const (
	shareCodeLen  = 8
	shareAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
)

// Watch-calendar scheduling constants (v11 WatchCalendarService).
const (
	MinGapDays         = 4    // same vod appears at most once per 4-day window
	ColMin             = 3    // min series+anime / movie / variety per reschedulable day
	DefaultDailyTarget = 12   // daily_target when cal_max_per_day == 0
	MaxPerDayClamp     = 500  // cal_max_per_day upper clamp
	PreviewLimit       = 8    // default calendar preview limit
	PoolLimit          = 5000 // schedule pool cap
	MaxDayItems        = 500  // listDayItems per-day cap (v11 ->limit(500))
	FavoriteListLimit  = 200  // listFavorited row cap (v11 FAVORITE_LIST_LIMIT)
	// skip setting seconds upper bound (24h).
	SkipSecMax = 86400
)

// SkipSourceNone / SkipSourceUser are the skip-setting `source` values.
const (
	SkipSourceNone = "none"
	SkipSourceUser = "user"
)

// timeLayout is the v11 DATETIME rendering (Y-m-d H:i:s) used for all stored
// timestamps in this slice.
const timeLayout = "2006-01-02 15:04:05"

// dateLayout is the Y-m-d rendering for week_start_date / bucket_date.
const dateLayout = "2006-01-02"

// formatTime renders t in the v11 DATETIME layout.
func formatTime(t time.Time) string { return t.Format(timeLayout) }

// parseYMD strictly parses a "YYYY-MM-DD" string; ok=false for anything else
// (v11 resolveWeekStart rejects e.g. "2026-13-45" instead of silently rolling
// it to epoch).
func parseYMD(s string) (time.Time, bool) {
	t, err := time.Parse(dateLayout, s)
	if err != nil || t.Format(dateLayout) != s {
		return time.Time{}, false
	}
	return t, true
}

// shiftDate returns the date `days` days after ymd. ymd must already be a valid
// "YYYY-MM-DD" (callers validate first).
func shiftDate(ymd string, days int) string {
	t, _ := time.Parse(dateLayout, ymd)
	return t.AddDate(0, 0, days).Format(dateLayout)
}

// isoWeekday returns the ISO weekday of ymd: Monday=1 .. Sunday=7.
func isoWeekday(ymd string) int {
	t, _ := time.Parse(dateLayout, ymd)
	wd := int(t.Weekday())
	if wd == 0 {
		wd = 7
	}
	return wd
}

// dayNum returns the natural-day ordinal (UTC midnight / 86400) used for gap
// comparisons, avoiding DateTime construction in the hot scheduling loop.
func dayNum(ymd string) int {
	t, _ := time.Parse(dateLayout, ymd)
	return int(t.Unix() / 86400)
}

// weekdayLabel returns the v11 Chinese weekday label for ISO weekday n (1..7).
func weekdayLabel(n int) string {
	labels := []string{"", "周一", "周二", "周三", "周四", "周五", "周六", "周日"}
	if n < 1 || n > 7 {
		return ""
	}
	return labels[n]
}

// resolveWeekStart maps an API `week` value ("current"/""/a Y-m-d date) to the
// Monday of that week. An invalid date is ErrValidationFailed (422), matching
// v11 resolveWeekStart.
func resolveWeekStart(week string, today time.Time) (string, error) {
	if week == "current" || week == "" {
		ymd := today.Format(dateLayout)
		return shiftDate(ymd, 1-isoWeekday(ymd)), nil
	}
	if _, ok := parseYMD(week); !ok {
		return "", ErrValidationFailed
	}
	return shiftDate(week, 1-isoWeekday(week)), nil
}

// parseCalPins parses the raw pin strings of cal_pins: "YYYY-MM-DD#vod_id" or
// "YYYY-MM-DD#vod_id#标签". Invalid lines are skipped (v11 parseCalPins). The
// returned slice preserves order and keeps duplicates so the caller can apply
// "last wins per (date, vod_id)".
func parseCalPins(raw []string) []Pin {
	out := make([]Pin, 0, len(raw))
	for _, item := range raw {
		line := strings.TrimSpace(item)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "#", 3)
		if len(parts) < 2 {
			continue
		}
		date := strings.TrimSpace(parts[0])
		if _, ok := parseYMD(date); !ok {
			continue
		}
		vodStr := strings.TrimSpace(parts[1])
		vodID, err := strconv.ParseInt(vodStr, 10, 64)
		if err != nil || vodID <= 0 {
			continue
		}
		label := ""
		if len(parts) == 3 {
			label = strings.TrimSpace(parts[2])
		}
		out = append(out, Pin{BucketDate: date, VodID: vodID, Label: label})
	}
	return out
}

// parseCalIDList parses a raw cal_source_type_ids / cal_exclude_type_ids /
// cal_exclude_vod_ids config value into a list of int64. It accepts a
// comma/space-separated string or an already-normalized list of int64 strings;
// non-numeric tokens are skipped (v11 normalizeConfigIdList).
func parseCalIDList(v any) []int64 {
	switch raw := v.(type) {
	case []int64:
		return append([]int64(nil), raw...)
	case []string:
		return parseCalIDStrings(raw)
	case string:
		fields := strings.FieldsFunc(raw, func(r rune) bool {
			return r == ',' || r == ' ' || r == '\t' || r == '\n'
		})
		return parseCalIDStrings(fields)
	default:
		return nil
	}
}

func parseCalIDStrings(tokens []string) []int64 {
	var out []int64
	seen := make(map[int64]bool)
	for _, tok := range tokens {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		n, err := strconv.ParseInt(tok, 10, 64)
		if err != nil || n <= 0 {
			continue
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}

// clampMaxPerDay clamps cal_max_per_day to 0..500 and derives daily_target
// (0 → DefaultDailyTarget), matching v11 watchCalendarRules.
func clampMaxPerDay(raw int) (maxPerDay, dailyTarget int) {
	if raw < 0 {
		raw = 0
	}
	if raw > MaxPerDayClamp {
		raw = MaxPerDayClamp
	}
	if raw == 0 {
		return 0, DefaultDailyTarget
	}
	return raw, raw
}

// randomShareCode draws a uniform 8-char code from the 32-char share alphabet
// using crypto/rand (v11 generateShareCode). The caller checks uniqueness via
// the store's share_code UK.
func randomShareCode() (string, error) {
	b := make([]byte, shareCodeLen)
	max := big.NewInt(int64(len(shareAlphabet)))
	for i := range b {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		b[i] = shareAlphabet[n.Int64()]
	}
	return string(b), nil
}
