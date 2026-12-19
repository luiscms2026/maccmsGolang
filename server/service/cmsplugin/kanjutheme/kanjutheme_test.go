package kanjutheme

import (
	"context"
	"errors"
	"testing"
	"time"
)

// fixedClock returns a fixed "today" for deterministic scheduling.
func fixedClock(y, m, d int) func() time.Time {
	t := time.Date(y, time.Month(m), d, 12, 0, 0, 0, time.UTC)
	return func() time.Time { return t }
}

// seedCalendarPool seeds a store with the kind map, root types and a pool of
// visible vods spread across the three kind columns plus extras, so scheduling
// can fill a day without exhausting the pool.
func seedCalendarPool(st *MemoryStore) {
	st.SetKindMap(KindMap{Series: 1, Anime: 2, Movie: 3, Variety: 4})
	st.SetTypePID(1, 0)
	st.SetTypePID(2, 0)
	st.SetTypePID(3, 0)
	st.SetTypePID(4, 0)
	id := int64(1)
	for i := 0; i < 20; i++ {
		st.AddVod(Vod{ID: id, TypeID: 1, Name: "剧" + itoa(id), Pic: "p" + itoa(id), Year: 2026, Hits: 1000 - id, Status: 1})
		id++
	}
	for i := 0; i < 20; i++ {
		st.AddVod(Vod{ID: id, TypeID: 3, Name: "影" + itoa(id), Pic: "p" + itoa(id), Year: 2026, Hits: 900 - id, Status: 1})
		id++
	}
	for i := 0; i < 20; i++ {
		st.AddVod(Vod{ID: id, TypeID: 4, Name: "综" + itoa(id), Pic: "p" + itoa(id), Year: 2026, Hits: 800 - id, Status: 1})
		id++
	}
}

// TestD07 is the D07 domain entry. G10 is the watch-calendar weekly-snapshot
// acceptance; the V sub-tests exercise the service methods backing the
// kanjutheme playlist / watch-calendar / skip routes (HTTP wiring stays with
// the integrator — 待联调).
func TestD07(t *testing.T) {
	t.Run("G10", func(t *testing.T) {
		t.Run("snapshot_rebuild_no_duplicates", testSnapshotRebuildNoDuplicates)
		t.Run("summary_and_calendar_seven_days", testSummaryAndCalendarSevenDays)
		t.Run("plugin_disabled_skips_build", testPluginDisabledSkipsBuild)
		t.Run("pins_only_when_auto_disabled", testPinsOnlyWhenAutoDisabled)
		t.Run("same_vod_gap_at_least_four_days", testSameVodGapAtLeastFourDays)
	})
	t.Run("V49752", testPlaylistCreate)
	t.Run("V49715", testPlaylistListMine)
	t.Run("V49922", testPlaylistDetailIsolation)
	t.Run("V49983", testPlaylistUpdate)
	t.Run("V50053", testPlaylistDelete)
	t.Run("V50123", testPlaylistAddItem)
	t.Run("V50266", testPlaylistShare)
	t.Run("V49860", testPlaylistByCode)
	t.Run("V50329", testPlaylistFavorite)
	t.Run("V51067", testSkipReport)
	t.Run("V51033", testSkipGet)
	t.Run("fault_build_lock_contention", testBuildLockContention)
	t.Run("fault_materialize_insert_failure", testMaterializeInsertFailure)
	t.Run("fault_materialize_partial_failure_recovers", testMaterializeFailureRecovery)
	t.Run("uk_share_code_unique", testShareCodeUnique)
	t.Run("uk_system_playlist_unique", testSystemPlaylistUnique)
	t.Run("uk_calendar_item_unique", testCalendarItemUnique)
	t.Run("cross_user_authorization", testCrossUserAuthorization)
}

// ——— G10: watch calendar ———

func testSnapshotRebuildNoDuplicates(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore()
	st.SetEnabled(true)
	seedCalendarPool(st)

	svc := NewWatchCalendar(st).WithClock(fixedClock(2026, 12, 16)) // Wednesday
	svc = svc.WithRules(func() CalendarRules {
		return CalendarRules{AutoEnabled: true, DailyTarget: 12}
	})

	weekStart := "2026-12-14" // Monday
	if _, err := svc.BuildWeek(ctx, weekStart); err != nil {
		t.Fatalf("first BuildWeek err = %v", err)
	}
	if got := st.SnapshotCount(); got != 1 {
		t.Fatalf("snapshot count after first build = %d, want 1", got)
	}

	// Rebuild the same week: same snapshot row, no duplicates.
	if _, err := svc.BuildWeek(ctx, weekStart); err != nil {
		t.Fatalf("second BuildWeek err = %v", err)
	}
	if got := st.SnapshotCount(); got != 1 {
		t.Fatalf("snapshot count after rebuild = %d, want 1 (UK week_start_date)", got)
	}

	// No duplicate (snapshot_id, bucket_date, vod_id) rows.
	snapIDs := st.SnapshotIDs()
	if len(snapIDs) != 1 {
		t.Fatalf("snapshot ids = %v, want exactly one", snapIDs)
	}
	seen := map[string]bool{}
	items, _ := st.ListSnapshotItems(ctx, snapIDs[0])
	for _, it := range items {
		key := itoa(it.SnapshotID) + ":" + it.BucketDate + ":" + itoa(it.VodID)
		if seen[key] {
			t.Fatalf("duplicate item key %s", key)
		}
		seen[key] = true
	}
	if len(items) == 0 {
		t.Fatalf("no items materialized, want > 0")
	}
}

func testSummaryAndCalendarSevenDays(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore()
	st.SetEnabled(true)
	seedCalendarPool(st)

	svc := NewWatchCalendar(st).WithClock(fixedClock(2026, 12, 16))
	svc = svc.WithRules(func() CalendarRules {
		return CalendarRules{AutoEnabled: true, DailyTarget: 12}
	})

	if _, err := svc.BuildWeek(ctx, "2026-12-14"); err != nil {
		t.Fatalf("BuildWeek err = %v", err)
	}

	sum, err := svc.Summary(ctx, "2026-12-14")
	if err != nil {
		t.Fatalf("Summary err = %v", err)
	}
	if sum.Object != "aimovie.watch_calendar.summary" {
		t.Fatalf("Summary object = %q, want aimovie.watch_calendar.summary", sum.Object)
	}
	if sum.WeekStartDate != "2026-12-14" {
		t.Fatalf("Summary week_start_date = %q, want 2026-12-14", sum.WeekStartDate)
	}
	if len(sum.Days) != 7 {
		t.Fatalf("Summary days = %d, want 7", len(sum.Days))
	}
	if sum.Days[0].WeekdayLabel != "周一" {
		t.Fatalf("Summary day 0 weekday_label = %q, want 周一", sum.Days[0].WeekdayLabel)
	}

	cal, err := svc.Calendar(ctx, CalendarQuery{Week: "2026-12-14", Kind: "all", Sort: "heat", Limit: 8})
	if err != nil {
		t.Fatalf("Calendar err = %v", err)
	}
	if cal.Object != "aimovie.watch_calendar" {
		t.Fatalf("Calendar object = %q, want aimovie.watch_calendar", cal.Object)
	}
	if len(cal.Days) != 7 {
		t.Fatalf("Calendar days = %d, want 7", len(cal.Days))
	}
	// The first day (Monday, frozen) should have channels with the default keys.
	if len(cal.Days[0].Channels) != 4 {
		t.Fatalf("Calendar day 0 channels = %d, want 4", len(cal.Days[0].Channels))
	}
}

func testPluginDisabledSkipsBuild(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore()
	// plugin disabled (default) — no snapshot may be written.
	svc := NewWatchCalendar(st).WithClock(fixedClock(2026, 12, 16))

	res, err := svc.BuildWeek(ctx, "")
	if err != nil {
		t.Fatalf("BuildWeek err = %v", err)
	}
	if !res.Skipped || !res.Locked {
		t.Fatalf("BuildWeek when disabled = %+v, want skipped+locked", res)
	}
	if got := st.SnapshotCount(); got != 0 {
		t.Fatalf("snapshot count when disabled = %d, want 0", got)
	}
}

func testPinsOnlyWhenAutoDisabled(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore()
	st.SetEnabled(true)
	seedCalendarPool(st)
	st.AddVod(Vod{ID: 999, TypeID: 1, Name: "钉片", Pic: "pin", Year: 2026, Hits: 1, Status: 1})

	svc := NewWatchCalendar(st).WithClock(fixedClock(2026, 12, 16))
	svc = svc.WithRules(func() CalendarRules {
		return CalendarRules{
			AutoEnabled:   false,
			DailyTarget:   12,
			Pins:          []Pin{{BucketDate: "2026-12-16", VodID: 999, Label: "钉标签"}},
			ExcludeVodIDs: nil,
		}
	})

	if _, err := svc.BuildWeek(ctx, "2026-12-14"); err != nil {
		t.Fatalf("BuildWeek err = %v", err)
	}
	snapIDs := st.SnapshotIDs()
	if len(snapIDs) != 1 {
		t.Fatalf("snapshot ids = %v, want one", snapIDs)
	}
	items, _ := st.ListSnapshotItems(ctx, snapIDs[0])
	// auto disabled → only the pin row, and only on its bucket_date.
	if len(items) != 1 {
		t.Fatalf("items with auto disabled = %d, want 1 (pin only)", len(items))
	}
	if items[0].VodID != 999 || items[0].Source != "pin" || items[0].BucketDate != "2026-12-16" {
		t.Fatalf("pin item = %+v, want vod 999 pin on 2026-12-16", items[0])
	}
	if items[0].LatestEpisodeLabel != "钉标签" {
		t.Fatalf("pin label = %q, want 钉标签", items[0].LatestEpisodeLabel)
	}
}

func testSameVodGapAtLeastFourDays(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore()
	st.SetEnabled(true)
	seedCalendarPool(st)

	svc := NewWatchCalendar(st).WithClock(fixedClock(2026, 12, 16))
	svc = svc.WithRules(func() CalendarRules {
		return CalendarRules{AutoEnabled: true, DailyTarget: 12}
	})

	if _, err := svc.BuildWeek(ctx, "2026-12-14"); err != nil {
		t.Fatalf("BuildWeek err = %v", err)
	}
	snapIDs := st.SnapshotIDs()
	items, _ := st.ListSnapshotItems(ctx, snapIDs[0])
	byVod := map[int64][]string{}
	for _, it := range items {
		byVod[it.VodID] = append(byVod[it.VodID], it.BucketDate)
	}
	for vodID, dates := range byVod {
		if len(dates) < 2 {
			continue
		}
		sorted := append([]string(nil), dates...)
		for i := 0; i < len(sorted); i++ {
			for j := i + 1; j < len(sorted); j++ {
				gap := absInt(dayNum(sorted[i]) - dayNum(sorted[j]))
				if gap < MinGapDays {
					t.Fatalf("vod %d placed on %s and %s (gap %d < %d)", vodID, sorted[i], sorted[j], gap, MinGapDays)
				}
			}
		}
	}
}

// ——— playlist V ———

func testPlaylistCreate(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore()
	svc := NewPlaylist(st)

	v, err := svc.Create(ctx, 1, "我的片单", "简介", 1, PlaylistKindMovies)
	if err != nil {
		t.Fatalf("Create err = %v", err)
	}
	if v.ID <= 0 || v.Title != "我的片单" || v.Visibility != 1 || v.UserID != 1 {
		t.Fatalf("Create = %+v", v)
	}
	// blank title → 422.
	if _, err := svc.Create(ctx, 1, "   ", "", 0, PlaylistKindMovies); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Create blank title err = %v, want ErrValidationFailed", err)
	}
}

func testPlaylistListMine(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore()
	svc := NewPlaylist(st)

	// listMine lazily creates the system fav playlist.
	items, err := svc.ListMine(ctx, 1, PlaylistKindMovies, 0)
	if err != nil {
		t.Fatalf("ListMine err = %v", err)
	}
	if len(items) != 1 || !items[0].IsSystem {
		t.Fatalf("ListMine after ensure = %+v, want one system fav", items)
	}
	if items[0].SystemKey == nil || *items[0].SystemKey != SystemKeyFav {
		t.Fatalf("system key = %v, want fav", items[0].SystemKey)
	}
	// A second call must not create a second system playlist (UK (user_id, system_key)).
	if _, err := svc.ListMine(ctx, 1, PlaylistKindMovies, 0); err != nil {
		t.Fatalf("second ListMine err = %v", err)
	}
	if got := st.PlaylistCount(); got != 1 {
		t.Fatalf("playlist count after two ensure calls = %d, want 1", got)
	}
}

func testPlaylistDetailIsolation(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore()
	svc := NewPlaylist(st)

	created, err := svc.Create(ctx, 1, "甲的私有片单", "", 0, PlaylistKindMovies)
	if err != nil {
		t.Fatalf("Create err = %v", err)
	}
	// owner reads fine.
	owner := int64(1)
	if _, err := svc.Detail(ctx, created.ID, &owner); err != nil {
		t.Fatalf("owner Detail err = %v", err)
	}
	// other user → 403.
	other := int64(2)
	if _, err := svc.Detail(ctx, created.ID, &other); !errors.Is(err, ErrPlaylistForbidden) {
		t.Fatalf("other Detail err = %v, want ErrPlaylistForbidden", err)
	}
	// guest (nil viewer) → 403.
	if _, err := svc.Detail(ctx, created.ID, nil); !errors.Is(err, ErrPlaylistForbidden) {
		t.Fatalf("guest Detail err = %v, want ErrPlaylistForbidden", err)
	}
	// other user's listMine does not contain it.
	items, _ := svc.ListMine(ctx, 2, PlaylistKindMovies, 0)
	for _, it := range items {
		if it.ID == created.ID {
			t.Fatalf("user 2 sees user 1's private playlist")
		}
	}
}

func testPlaylistUpdate(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore()
	svc := NewPlaylist(st)

	created, _ := svc.Create(ctx, 1, "旧标题", "", 0, PlaylistKindMovies)
	title := "新标题"
	vis := int8(1)
	upd, err := svc.Update(ctx, 1, created.ID, PlaylistPatch{Title: &title, Visibility: &vis})
	if err != nil {
		t.Fatalf("Update err = %v", err)
	}
	if upd.Title != "新标题" || upd.Visibility != 1 {
		t.Fatalf("Update = %+v", upd)
	}
	// non-owner → 403.
	if _, err := svc.Update(ctx, 2, created.ID, PlaylistPatch{Title: &title}); !errors.Is(err, ErrPlaylistForbidden) {
		t.Fatalf("non-owner Update err = %v, want ErrPlaylistForbidden", err)
	}
}

func testPlaylistDelete(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore()
	svc := NewPlaylist(st)

	created, _ := svc.Create(ctx, 1, "片单", "", 0, PlaylistKindMovies)
	// add an item so we prove the cascade.
	st.AddVod(Vod{ID: 10, TypeID: 1, Name: "片", Status: 1})
	if _, err := svc.AddItem(ctx, 1, created.ID, 10); err != nil {
		t.Fatalf("AddItem err = %v", err)
	}
	if err := svc.Delete(ctx, 1, created.ID); err != nil {
		t.Fatalf("Delete err = %v", err)
	}
	if st.PlaylistByIDUnsafe(created.ID) != nil {
		t.Fatalf("playlist still exists after delete")
	}
	if st.ItemCount() != 0 {
		t.Fatalf("items = %d after cascade delete, want 0", st.ItemCount())
	}
	// system playlist undeletable → 422.
	sysItems, _ := svc.ListMine(ctx, 1, PlaylistKindMovies, 0)
	sysID := sysItems[0].ID
	if err := svc.Delete(ctx, 1, sysID); !errors.Is(err, ErrPlaylistSystemUndeletable) {
		t.Fatalf("Delete system err = %v, want ErrPlaylistSystemUndeletable", err)
	}
}

func testPlaylistAddItem(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore()
	svc := NewPlaylist(st)

	created, _ := svc.Create(ctx, 1, "片单", "", 0, PlaylistKindMovies)
	st.AddVod(Vod{ID: 10, TypeID: 1, Name: "可见片", Status: 1})
	st.AddVod(Vod{ID: 11, TypeID: 1, Name: "下架片", Status: 0})

	item, err := svc.AddItem(ctx, 1, created.ID, 10)
	if err != nil {
		t.Fatalf("AddItem err = %v", err)
	}
	if item.Vod == nil || item.Vod.Name != "可见片" {
		t.Fatalf("AddItem item = %+v", item)
	}
	// off-shelf vod → 422.
	if _, err := svc.AddItem(ctx, 1, created.ID, 11); !errors.Is(err, ErrVodNotFound) {
		t.Fatalf("AddItem off-shelf err = %v, want ErrVodNotFound", err)
	}
	// duplicate add is idempotent (UK (playlist_id, vod_id)).
	if _, err := svc.AddItem(ctx, 1, created.ID, 10); err != nil {
		t.Fatalf("duplicate AddItem err = %v", err)
	}
	if st.ItemCount() != 1 {
		t.Fatalf("item count after duplicate add = %d, want 1", st.ItemCount())
	}
}

func testPlaylistShare(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore()
	svc := NewPlaylist(st)

	created, _ := svc.Create(ctx, 1, "片单", "", 1, PlaylistKindMovies)
	shared, err := svc.Share(ctx, 1, created.ID)
	if err != nil {
		t.Fatalf("Share err = %v", err)
	}
	if shared.ShareCode == nil || len(*shared.ShareCode) != 8 {
		t.Fatalf("share code = %v, want 8 chars", shared.ShareCode)
	}
	// second share returns the same code (lazy, not regenerated).
	again, err := svc.Share(ctx, 1, created.ID)
	if err != nil {
		t.Fatalf("second Share err = %v", err)
	}
	if *again.ShareCode != *shared.ShareCode {
		t.Fatalf("share code changed: %q != %q", *again.ShareCode, *shared.ShareCode)
	}
}

func testPlaylistByCode(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore()
	svc := NewPlaylist(st)

	created, _ := svc.Create(ctx, 1, "公开片单", "", 1, PlaylistKindMovies)
	shared, _ := svc.Share(ctx, 1, created.ID)

	// public + share code → readable by anyone.
	detail, err := svc.ByCode(ctx, *shared.ShareCode, nil)
	if err != nil {
		t.Fatalf("ByCode err = %v", err)
	}
	if detail.ID != created.ID {
		t.Fatalf("ByCode id = %d, want %d", detail.ID, created.ID)
	}
	// unknown code → 404.
	if _, err := svc.ByCode(ctx, "ZZZZZZZZ", nil); !errors.Is(err, ErrShareNotFound) {
		t.Fatalf("ByCode unknown err = %v, want ErrShareNotFound", err)
	}
}

func testPlaylistFavorite(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore()
	svc := NewPlaylist(st)

	created, _ := svc.Create(ctx, 1, "公开片单", "", 1, PlaylistKindMovies)

	res, err := svc.Favorite(ctx, 2, created.ID)
	if err != nil {
		t.Fatalf("Favorite err = %v", err)
	}
	if !res.Saved {
		t.Fatalf("Favorite = %+v, want saved", res)
	}
	if got := st.PlaylistByIDUnsafe(created.ID).FavCount; got != 1 {
		t.Fatalf("fav_count = %d, want 1", got)
	}
	// duplicate favorite is idempotent, no double count.
	if _, err := svc.Favorite(ctx, 2, created.ID); err != nil {
		t.Fatalf("duplicate Favorite err = %v", err)
	}
	if got := st.PlaylistByIDUnsafe(created.ID).FavCount; got != 1 {
		t.Fatalf("fav_count after duplicate = %d, want 1", got)
	}
	// own playlist → 422.
	if _, err := svc.Favorite(ctx, 1, created.ID); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Favorite own err = %v, want ErrValidationFailed", err)
	}
	// unfavorite decrements.
	if _, err := svc.Unfavorite(ctx, 2, created.ID); err != nil {
		t.Fatalf("Unfavorite err = %v", err)
	}
	if got := st.PlaylistByIDUnsafe(created.ID).FavCount; got != 0 {
		t.Fatalf("fav_count after unfavorite = %d, want 0", got)
	}
}

// ——— skip V ———

func testSkipReport(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore()
	svc := NewSkipSettings(st)

	st.AddVod(Vod{ID: 10, TypeID: 1, Name: "片", Status: 1})

	v, err := svc.Report(ctx, 1, 10, 15, 120)
	if err != nil {
		t.Fatalf("Report err = %v", err)
	}
	if v.IntroEndSec != 15 || v.OutroStartSec != 120 || v.Source != SkipSourceUser {
		t.Fatalf("Report = %+v", v)
	}
	// out-of-range seconds → 422.
	if _, err := svc.Report(ctx, 1, 10, SkipSecMax+1, 0); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Report out-of-range err = %v, want ErrValidationFailed", err)
	}
	// missing vod → 422.
	if _, err := svc.Report(ctx, 1, 999, 0, 0); !errors.Is(err, ErrVodNotFound) {
		t.Fatalf("Report missing vod err = %v, want ErrVodNotFound", err)
	}
	// upsert: a second report updates rather than inserting a second row.
	if _, err := svc.Report(ctx, 1, 10, 30, 90); err != nil {
		t.Fatalf("second Report err = %v", err)
	}
	v, _ = svc.Get(ctx, 1, 10)
	if v.IntroEndSec != 30 || v.OutroStartSec != 90 {
		t.Fatalf("after upsert = %+v, want 30/90", v)
	}
}

func testSkipGet(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore()
	svc := NewSkipSettings(st)

	st.AddVod(Vod{ID: 10, TypeID: 1, Name: "片", Status: 1})

	// no setting yet → zeroed default with source=none.
	v, err := svc.Get(ctx, 1, 10)
	if err != nil {
		t.Fatalf("Get err = %v", err)
	}
	if v.Source != SkipSourceNone || v.IntroEndSec != 0 {
		t.Fatalf("Get default = %+v", v)
	}
	// invalid user → 422.
	if _, err := svc.Get(ctx, 0, 10); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Get invalid user err = %v, want ErrValidationFailed", err)
	}
}

// ——— misc unit tests ———

// testBuildLockContention is a fault injection: when another builder already
// holds the lock, BuildWeek returns Locked=false and writes nothing.
func testBuildLockContention(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore()
	st.SetEnabled(true)
	seedCalendarPool(st)

	// Another builder holds the lock.
	if ok, err := st.ClaimBuildLock(ctx); err != nil || !ok {
		t.Fatalf("ClaimBuildLock = %v, %v; want true, nil", ok, err)
	}

	svc := NewWatchCalendar(st).WithClock(fixedClock(2026, 12, 16))
	res, err := svc.BuildWeek(ctx, "2026-12-14")
	if err != nil {
		t.Fatalf("BuildWeek err = %v", err)
	}
	if res.Locked || res.Skipped {
		t.Fatalf("BuildWeek under lock = %+v, want locked=false skipped=false", res)
	}
	if got := st.SnapshotCount(); got != 0 {
		t.Fatalf("snapshot count under lock = %d, want 0", got)
	}
}

// testMaterializeInsertFailure is a fault injection: an item insert failure is
// surfaced verbatim rather than swallowed (no silent partial success).
func testMaterializeInsertFailure(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore()
	st.SetEnabled(true)
	seedCalendarPool(st)
	boom := errors.New("boom: insert item failed")
	st.SetInsertItemErr(boom)

	svc := NewWatchCalendar(st).WithClock(fixedClock(2026, 12, 16))
	if _, err := svc.BuildWeek(ctx, "2026-12-14"); !errors.Is(err, boom) {
		t.Fatalf("BuildWeek err = %v, want %v", err, boom)
	}
}

// testMaterializeFailureRecovery verifies the P1 materialization-recovery fix:
// after a partial insert failure (first insert succeeds, second fails), a retry
// re-materializes today fully instead of freezing the partial rows.
func testMaterializeFailureRecovery(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore()
	st.SetEnabled(true)
	seedCalendarPool(st)
	st.SetInsertItemFailOn(2) // 1st insert succeeds, 2nd fails → partial today

	svc := NewWatchCalendar(st).WithClock(fixedClock(2026, 12, 16))
	svc = svc.WithRules(func() CalendarRules {
		return CalendarRules{AutoEnabled: true, DailyTarget: 12}
	})

	if _, err := svc.BuildWeek(ctx, "2026-12-14"); err == nil {
		t.Fatalf("first BuildWeek err = nil, want injected failure")
	}

	// Clear the fault and retry: today (2026-12-16) must be fully rebuilt to 12
	// items, not frozen with the 1 partial row from the failed attempt.
	st.SetInsertItemFailOn(0)
	if _, err := svc.BuildWeek(ctx, "2026-12-14"); err != nil {
		t.Fatalf("retry BuildWeek err = %v", err)
	}

	snapIDs := st.SnapshotIDs()
	if len(snapIDs) != 1 {
		t.Fatalf("snapshot ids = %v, want one", snapIDs)
	}
	items, _ := st.ListSnapshotItems(ctx, snapIDs[0])
	todayCount := 0
	for _, it := range items {
		if it.BucketDate == "2026-12-16" {
			todayCount++
		}
	}
	if todayCount != 12 {
		t.Fatalf("today item count after retry = %d, want 12 (partial rows must not be frozen)", todayCount)
	}
	// No duplicate (snapshot, date, vod) rows survive the rollback.
	seen := map[string]bool{}
	for _, it := range items {
		key := itoa(it.SnapshotID) + ":" + it.BucketDate + ":" + itoa(it.VodID)
		if seen[key] {
			t.Fatalf("duplicate item key %s after recovery", key)
		}
		seen[key] = true
	}
}

// testShareCodeUnique verifies the share_code UK is enforced by the Store.
func testShareCodeUnique(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore()
	svc := NewPlaylist(st)

	a, _ := svc.Create(ctx, 1, "片单A", "", 1, PlaylistKindMovies)
	b, _ := svc.Create(ctx, 2, "片单B", "", 1, PlaylistKindMovies)

	sa, err := svc.Share(ctx, 1, a.ID)
	if err != nil {
		t.Fatalf("Share A err = %v", err)
	}
	// Write A's code onto B directly (bypassing the service retry) — the UK
	// must reject it.
	if err := st.SetShareCode(ctx, b.ID, *sa.ShareCode); !errors.Is(err, ErrDuplicateKey) {
		t.Fatalf("SetShareCode duplicate err = %v, want ErrDuplicateKey", err)
	}
}

// testSystemPlaylistUnique verifies the (user_id, system_key) UK is enforced.
func testSystemPlaylistUnique(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore()
	svc := NewPlaylist(st)

	if _, err := svc.ListMine(ctx, 1, PlaylistKindMovies, 0); err != nil {
		t.Fatalf("ListMine err = %v", err)
	}
	// A direct second system-playlist insert must hit the UK, not duplicate.
	sysKey := SystemKeyFav
	err := st.CreatePlaylist(ctx, &Playlist{UserID: 1, Title: "dup", Kind: PlaylistKindMovies, IsSystem: true, SystemKey: &sysKey, Visibility: 0})
	if !errors.Is(err, ErrDuplicateKey) {
		t.Fatalf("CreatePlaylist duplicate system err = %v, want ErrDuplicateKey", err)
	}
	if got := st.PlaylistCount(); got != 1 {
		t.Fatalf("playlist count = %d, want 1", got)
	}
}

// testCalendarItemUnique verifies the (snapshot_id, bucket_date, vod_id) UK is
// enforced as an idempotent no-op.
func testCalendarItemUnique(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore()
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	snapID, _ := st.InsertSnapshot(ctx, "2026-12-14", now)
	first := &WatchCalendarItem{SnapshotID: snapID, VodID: 1, BucketDate: "2026-12-16"}
	if err := st.InsertItem(ctx, first); err != nil {
		t.Fatalf("first InsertItem err = %v", err)
	}
	dup := &WatchCalendarItem{SnapshotID: snapID, VodID: 1, BucketDate: "2026-12-16"}
	if err := st.InsertItem(ctx, dup); err != nil {
		t.Fatalf("duplicate InsertItem err = %v", err)
	}
	if dup.ID != first.ID {
		t.Fatalf("duplicate InsertItem id = %d, want %d (reused)", dup.ID, first.ID)
	}
	if got := st.CalItemCount(); got != 1 {
		t.Fatalf("cal item count = %d, want 1", got)
	}
}

// testCrossUserAuthorization verifies member-data isolation on every mutating
// playlist operation: a non-owner is rejected with 403.
func testCrossUserAuthorization(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore()
	svc := NewPlaylist(st)

	created, _ := svc.Create(ctx, 1, "甲的片单", "", 1, PlaylistKindMovies)
	st.AddVod(Vod{ID: 10, TypeID: 1, Name: "片", Status: 1})

	title := "hacked"
	if _, err := svc.Update(ctx, 2, created.ID, PlaylistPatch{Title: &title}); !errors.Is(err, ErrPlaylistForbidden) {
		t.Fatalf("non-owner Update err = %v, want ErrPlaylistForbidden", err)
	}
	if err := svc.Delete(ctx, 2, created.ID); !errors.Is(err, ErrPlaylistForbidden) {
		t.Fatalf("non-owner Delete err = %v, want ErrPlaylistForbidden", err)
	}
	if _, err := svc.Share(ctx, 2, created.ID); !errors.Is(err, ErrPlaylistForbidden) {
		t.Fatalf("non-owner Share err = %v, want ErrPlaylistForbidden", err)
	}
	if _, err := svc.AddItem(ctx, 2, created.ID, 10); !errors.Is(err, ErrPlaylistForbidden) {
		t.Fatalf("non-owner AddItem err = %v, want ErrPlaylistForbidden", err)
	}
	if err := svc.RemoveItem(ctx, 2, created.ID, 10); !errors.Is(err, ErrPlaylistForbidden) {
		t.Fatalf("non-owner RemoveItem err = %v, want ErrPlaylistForbidden", err)
	}
}

// TestCoverValidation pins validCoverURL to v11 URL_OR_EMPTY.
func TestCoverValidation(t *testing.T) {
	valid := []string{"", "https://example.com/a.jpg", "http://example.com/a.jpg", "/cover.jpg", "cover.jpg", "a/b/c.jpg", "a-b_c.1/2.jpg"}
	for _, s := range valid {
		if !validCoverURL(s) {
			t.Errorf("validCoverURL(%q) = false, want true", s)
		}
	}
	invalid := []string{"https://", "https:// a b.jpg", "javascript:alert(1)", "data:text/html,x", "//evil.com/a.jpg", "/\\x.jpg", "..:x", "a b.jpg"}
	for _, s := range invalid {
		if validCoverURL(s) {
			t.Errorf("validCoverURL(%q) = true, want false", s)
		}
	}
}

func TestCode(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{nil, ""},
		{ErrValidationFailed, CodeValidationFailed},
		{ErrPlaylistNotFound, CodePlaylistNotFound},
		{ErrPlaylistForbidden, CodePlaylistForbidden},
		{ErrPlaylistSystemUndeletable, CodePlaylistSystemUndeletable},
		{ErrVodNotFound, CodeVodNotFound},
		{ErrShareNotFound, CodeShareNotFound},
		{ErrSnapshotNotFound, CodeNotFound},
		{errors.New("unrelated"), ""},
	}
	for _, c := range cases {
		if got := Code(c.err); got != c.want {
			t.Fatalf("Code(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}

func TestResolveWeekStart(t *testing.T) {
	today := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	got, err := resolveWeekStart("current", today)
	if err != nil || got != "2026-12-14" {
		t.Fatalf("resolveWeekStart(current) = %q, %v; want 2026-12-14", got, err)
	}
	got, err = resolveWeekStart("2026-12-16", today)
	if err != nil || got != "2026-12-14" {
		t.Fatalf("resolveWeekStart(2026-12-16) = %q, %v; want 2026-12-14", got, err)
	}
	if _, err := resolveWeekStart("2026-13-45", today); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("resolveWeekStart(invalid) err = %v, want ErrValidationFailed", err)
	}
}

func TestParseCalPins(t *testing.T) {
	pins := parseCalPins([]string{
		"2026-12-16#999#钉标签",
		"not-a-pin",
		"2026-12-16#notnum",
		"",
		"2026-12-16#100#后写",
	})
	if len(pins) != 2 {
		t.Fatalf("parseCalPins = %d pins, want 2", len(pins))
	}
	if pins[0].VodID != 999 || pins[0].Label != "钉标签" {
		t.Fatalf("pin[0] = %+v", pins[0])
	}
	if pins[1].VodID != 100 || pins[1].Label != "后写" {
		t.Fatalf("pin[1] = %+v", pins[1])
	}
}

func TestClampMaxPerDay(t *testing.T) {
	cases := []struct {
		raw, max, target int
	}{
		{-3, 0, 12},
		{9999, 500, 500},
		{7, 7, 7},
		{0, 0, 12},
	}
	for _, c := range cases {
		max, target := clampMaxPerDay(c.raw)
		if max != c.max || target != c.target {
			t.Fatalf("clampMaxPerDay(%d) = (%d,%d), want (%d,%d)", c.raw, max, target, c.max, c.target)
		}
	}
}
