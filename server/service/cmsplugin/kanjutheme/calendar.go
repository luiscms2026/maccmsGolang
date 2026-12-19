package kanjutheme

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"sort"
	"strings"
	"time"
)

// WatchCalendarService is the D07 kanjutheme watch-calendar slice (v11
// WatchCalendarService): weekly snapshot materialization with rebuild-in-place
// semantics (UK week_start_date → one snapshot row per week, never duplicates),
// and the summary / calendar read APIs. Persistence is behind Store; the
// scheduling configuration (CalendarRules) and the channel columns are passed
// in by the wiring layer, keeping this package free of the config-service
// dependency.
type WatchCalendarService struct {
	store     Store
	now       func() time.Time
	channels  func() []Channel
	rulesFn   func() CalendarRules
	kindCache map[int64]string
}

// NewWatchCalendar builds a WatchCalendarService on store. channels supplies the
// channel columns (nil → DefaultChannels); now supplies the clock (nil →
// time.Now).
func NewWatchCalendar(store Store) *WatchCalendarService {
	return &WatchCalendarService{store: store, now: time.Now}
}

// WithClock overrides the clock (test hook).
func (s *WatchCalendarService) WithClock(now func() time.Time) *WatchCalendarService {
	s.now = now
	return s
}

// WithChannels overrides the channel columns (test hook).
func (s *WatchCalendarService) WithChannels(ch func() []Channel) *WatchCalendarService {
	s.channels = ch
	return s
}

// WithRules overrides the scheduling rules (test hook).
func (s *WatchCalendarService) WithRules(rules func() CalendarRules) *WatchCalendarService {
	s.rulesFn = rules
	return s
}

func (s *WatchCalendarService) clock() time.Time {
	if s.now == nil {
		return time.Now()
	}
	return s.now()
}

func (s *WatchCalendarService) channelCols() []Channel {
	if s.channels == nil {
		return DefaultChannels()
	}
	return s.channels()
}

// BuildResult is the outcome of BuildWeek (v11 buildWeek return shape).
type BuildResult struct {
	Batches int  `json:"batches"`
	Rows    int  `json:"rows"`
	Locked  bool `json:"locked"`
	Skipped bool `json:"skipped"`
}

// BuildWeek materializes the watch calendar. An empty weekStart materializes
// every natural week covered by today..today+13 (v11 buildWeek(null)); a
// concrete weekStart materializes just that Monday's week. When the kanjutheme
// plugin is not enabled the run skips without touching any table (v11 #1486).
func (s *WatchCalendarService) BuildWeek(ctx context.Context, weekStart string) (BuildResult, error) {
	enabled, err := s.store.PluginEnabled(ctx)
	if err != nil {
		return BuildResult{}, err
	}
	if !enabled {
		return BuildResult{Locked: true, Skipped: true}, nil
	}
	claimed, err := s.store.ClaimBuildLock(ctx)
	if err != nil {
		return BuildResult{}, err
	}
	if !claimed {
		return BuildResult{Locked: false, Skipped: false}, nil
	}
	defer s.store.ReleaseBuildLock(ctx)

	now := s.clock().UTC()
	if weekStart != "" {
		ws, err := resolveWeekStart(weekStart, now)
		if err != nil {
			return BuildResult{}, err
		}
		rows, err := s.materializeWeek(ctx, ws, now)
		if err != nil {
			return BuildResult{}, err
		}
		return BuildResult{Batches: 1, Rows: rows, Locked: true, Skipped: false}, nil
	}

	today := now.Format(dateLayout)
	weekSet := make(map[string]bool)
	for i := 0; i <= 13; i++ {
		d := shiftDate(today, i)
		ws, err := resolveWeekStart(d, now)
		if err != nil {
			return BuildResult{}, err
		}
		weekSet[ws] = true
	}
	// Deterministic order (map iteration would otherwise be random across runs).
	weeks := make([]string, 0, len(weekSet))
	for ws := range weekSet {
		weeks = append(weeks, ws)
	}
	sort.Strings(weeks)
	total := 0
	for _, ws := range weeks {
		rows, err := s.materializeWeek(ctx, ws, now)
		if err != nil {
			return BuildResult{}, err
		}
		total += rows
	}
	return BuildResult{Batches: len(weeks), Rows: total, Locked: true, Skipped: false}, nil
}

// SnapshotView is the wire shape of a snapshot (v11 formatSnapshot).
type SnapshotView struct {
	ID            string `json:"id"`
	WeekStartDate string `json:"week_start_date"`
	GeneratedAt   string `json:"generated_at"`
	ItemCount     int    `json:"item_count"`
}

// SummaryDay is one day of the summary view (v11 formatSummaryDays).
type SummaryDay struct {
	Date         string         `json:"date"`
	Weekday      int            `json:"weekday"`
	WeekdayLabel string         `json:"weekday_label"`
	Total        int            `json:"total"`
	Kinds        map[string]int `json:"kinds"`
}

// Summary is the watch-calendar weekly overview (v11 summary).
type Summary struct {
	Object           string       `json:"object"`
	WeekStartDate    string       `json:"week_start_date"`
	Snapshot         SnapshotView `json:"snapshot"`
	HistoryStartDate string       `json:"history_start_date"`
	PredictionOnly   bool         `json:"prediction_only"`
	ScheduleMode     string       `json:"schedule_mode"`
	Days             []SummaryDay `json:"days"`
}

// Summary returns the 7-day overview for a week (v11 summary). An unknown/
// malformed week is 422; a week without a snapshot that is not the current week
// is 404.
func (s *WatchCalendarService) Summary(ctx context.Context, week string) (*Summary, error) {
	now := s.clock().UTC()
	weekStart, err := resolveWeekStart(week, now)
	if err != nil {
		return nil, err
	}
	snap, err := s.ensureSnapshot(ctx, weekStart, now)
	if err != nil {
		return nil, err
	}
	counts, err := s.dayKindCounts(ctx, snap.ID)
	if err != nil {
		return nil, err
	}
	historyStart, err := s.historyStartDate(ctx, now)
	if err != nil {
		return nil, err
	}
	days := make([]SummaryDay, 0, 7)
	for i := 0; i < 7; i++ {
		date := shiftDate(weekStart, i)
		group := make(map[string]int, 4)
		for _, k := range kinds {
			group[k] = counts[date+":"+k]
		}
		dayItems, err := s.listDayItems(ctx, snap.ID, date, "heat")
		if err != nil {
			return nil, err
		}
		days = append(days, SummaryDay{
			Date:         date,
			Weekday:      isoWeekday(date),
			WeekdayLabel: weekdayLabel(isoWeekday(date)),
			Total:        contentDayTotal(s.channelCols(), dayItems),
			Kinds:        group,
		})
	}
	return &Summary{
		Object:           "aimovie.watch_calendar.summary",
		WeekStartDate:    weekStart,
		Snapshot:         formatSnapshot(snap),
		HistoryStartDate: historyStart,
		PredictionOnly:   false,
		ScheduleMode:     "weekday_only",
		Days:             days,
	}, nil
}

// CalendarQuery is the parsed GET /watch-calendar query (v11 calendar()).
type CalendarQuery struct {
	Week    string
	Kind    string
	Sort    string
	Limit   int
	Cursor  string
	Date    string
	Channel string
	View    string
}

// CalendarItemView is the wire shape of one calendar item (v11 formatItem).
type CalendarItemView struct {
	ID                 string  `json:"id"`
	VodID              int64   `json:"vod_id"`
	TypeID             int64   `json:"type_id"`
	Title              string  `json:"title"`
	ContentKind        string  `json:"content_kind"`
	Year               int     `json:"year"`
	HeatScore          float64 `json:"heat_score"`
	PosterURL          string  `json:"poster_url"`
	LatestEpisodeLabel string  `json:"latest_episode_label"`
	Forecast           any     `json:"forecast"`
	Source             string  `json:"source,omitempty"`
}

// ChannelView is one channel column (v11 WatchCalendarChannels::build).
type ChannelView struct {
	Key     string             `json:"key"`
	Name    string             `json:"name"`
	More    string             `json:"more"`
	Total   int                `json:"total"`
	Preview []CalendarItemView `json:"preview"`
	Cursor  *string            `json:"cursor"`
}

// GroupView is one kind group of the day (v11 calendar groups).
type GroupView struct {
	Total   int                `json:"total"`
	Preview []CalendarItemView `json:"preview"`
	MoreURL *string            `json:"more_url"`
}

// CalendarDay is one day of the calendar view.
type CalendarDay struct {
	Date         string               `json:"date"`
	Weekday      int                  `json:"weekday"`
	WeekdayLabel string               `json:"weekday_label"`
	Total        int                  `json:"total"`
	Groups       map[string]GroupView `json:"groups"`
	Channels     []ChannelView        `json:"channels"`
}

// CalendarFilters is the echoed filter block (v11 calendar filters).
type CalendarFilters struct {
	View    string  `json:"view"`
	Week    string  `json:"week"`
	Kind    string  `json:"kind"`
	Sort    string  `json:"sort"`
	Channel *string `json:"channel"`
}

// Calendar is the watch-calendar detail view (v11 calendar()).
type Calendar struct {
	Object           string          `json:"object"`
	Snapshot         SnapshotView    `json:"snapshot"`
	HistoryStartDate string          `json:"history_start_date"`
	PredictionOnly   bool            `json:"prediction_only"`
	ScheduleMode     string          `json:"schedule_mode"`
	Filters          CalendarFilters `json:"filters"`
	Days             []CalendarDay   `json:"days"`
	NextCursor       *string         `json:"next_cursor"`
}

// Calendar returns the 7-day detail view (v11 calendar()).
func (s *WatchCalendarService) Calendar(ctx context.Context, q CalendarQuery) (*Calendar, error) {
	now := s.clock().UTC()
	weekStart, err := resolveWeekStart(q.Week, now)
	if err != nil {
		return nil, err
	}
	kind, err := normalizeCalendarKind(q.Kind)
	if err != nil {
		return nil, err
	}
	sortBy := "heat"
	if q.Sort == "year" {
		sortBy = "year"
	}
	view := q.View
	if view == "" {
		view = "weekly"
	}
	limit := q.Limit
	if limit < 1 {
		limit = PreviewLimit
	}
	if limit > 50 {
		limit = 50
	}
	cursor := trimSpace(q.Cursor)
	dayFilter := trimSpace(q.Date)
	channelKey := trimSpace(q.Channel)

	snap, err := s.ensureSnapshot(ctx, weekStart, now)
	if err != nil {
		return nil, err
	}
	historyStart, err := s.historyStartDate(ctx, now)
	if err != nil {
		return nil, err
	}

	kindKeys := []string{}
	if kind == "all" {
		kindKeys = append(kindKeys, kinds...)
	} else {
		kindKeys = append(kindKeys, kind)
	}

	resolved := s.channelCols()
	channelOffset := 0
	channelCols := resolved
	if channelKey != "" {
		channelCols = filterChannelsByKey(resolved, channelKey)
		if cursor != "" {
			if o, ok := decodeCursorOffset(cursor); ok {
				channelOffset = clampOffset(o)
			}
		}
	}

	days := make([]CalendarDay, 0, 7)
	for i := 0; i < 7; i++ {
		date := shiftDate(weekStart, i)
		if dayFilter != "" && dayFilter != date {
			continue
		}
		groups := make(map[string]GroupView, len(kindKeys))
		for _, kk := range kindKeys {
			pageCursor := ""
			if kind == "all" {
				pageCursor = ""
			} else {
				pageCursor = cursor
			}
			page, err := s.pageItems(ctx, snap.ID, date, kk, sortBy, limit, pageCursor)
			if err != nil {
				return nil, err
			}
			var moreURL *string
			if page.next != nil {
				u := "/api/plugins/kanjutheme/watch-calendar?week=" + weekStart + "&kind=" + kk + "&sort=" + sortBy + "&limit=" + itoa(int64(limit)) + "&cursor=" + *page.next + "&date=" + date
				moreURL = &u
			}
			groups[kk] = GroupView{Total: page.total, Preview: page.items, MoreURL: moreURL}
		}
		dayItems, err := s.listDayItems(ctx, snap.ID, date, sortBy)
		if err != nil {
			return nil, err
		}
		channels := buildChannels(channelCols, dayItems, limit, channelOffset, sortBy)
		dayTotal := contentDayTotal(resolved, dayItems)
		days = append(days, CalendarDay{
			Date:         date,
			Weekday:      isoWeekday(date),
			WeekdayLabel: weekdayLabel(isoWeekday(date)),
			Total:        dayTotal,
			Groups:       groups,
			Channels:     channels,
		})
	}

	var channelPtr *string
	if channelKey != "" {
		channelPtr = &channelKey
	}
	return &Calendar{
		Object:           "aimovie.watch_calendar",
		Snapshot:         formatSnapshot(snap),
		HistoryStartDate: historyStart,
		PredictionOnly:   false,
		ScheduleMode:     "weekday_only",
		Filters: CalendarFilters{
			View:    view,
			Week:    weekStart,
			Kind:    kind,
			Sort:    sortBy,
			Channel: channelPtr,
		},
		Days:       days,
		NextCursor: nil,
	}, nil
}

// ——— materialization ———

// materializeWeek rebuilds one week's snapshot in place. It reuses the existing
// snapshot row (UK week_start_date), keeps frozen days (<= today) and rewrites
// only the reschedulable days, so a rebuild never duplicates rows. It returns
// the total item count of the week.
func (s *WatchCalendarService) materializeWeek(ctx context.Context, weekStart string, now time.Time) (int, error) {
	today := now.Format(dateLayout)
	weekEnd := shiftDate(weekStart, 6)
	windowEnd := shiftDate(today, 13)

	kindMap, err := s.store.RootKinds(ctx)
	if err != nil {
		return 0, err
	}
	s.kindCache = make(map[int64]string)

	existing, err := s.store.SnapshotByWeek(ctx, weekStart)
	if err != nil {
		return 0, err
	}
	isNew := existing == nil

	var snapID int64
	var frozenRows []WatchCalendarItem
	if isNew {
		snapID, err = s.store.InsertSnapshot(ctx, weekStart, now)
		if err != nil {
			return 0, err
		}
	} else {
		snapID = existing.ID
		allItems, err := s.store.ListSnapshotItems(ctx, snapID)
		if err != nil {
			return 0, err
		}
		for _, it := range allItems {
			d := it.BucketDate
			if d <= today && d >= weekStart && d <= weekEnd {
				frozenRows = append(frozenRows, it)
			}
		}
	}

	todayHasFrozen := false
	for _, fr := range frozenRows {
		if fr.BucketDate == today {
			todayHasFrozen = true
			break
		}
	}
	rescheduleToday := isNew || !todayHasFrozen

	frozenByDate := make(map[string][]WatchCalendarItem)
	for _, fr := range frozenRows {
		if fr.BucketDate == today && rescheduleToday {
			continue
		}
		frozenByDate[fr.BucketDate] = append(frozenByDate[fr.BucketDate], fr)
	}

	// Delete the reschedulable days (today when rescheduleToday, and any day
	// after today within the week). Frozen days are kept.
	if err := s.deleteReschedulableDays(ctx, snapID, weekStart, today, rescheduleToday); err != nil {
		return 0, err
	}

	rules, err := s.rules(ctx)
	if err != nil {
		return 0, err
	}
	scheduled, err := s.scheduleReschedulableDays(ctx, weekStart, weekEnd, today, windowEnd, rescheduleToday, rules, frozenByDate, kindMap)
	if err != nil {
		return 0, err
	}

	for _, entry := range scheduled {
		label := entry.label
		if label == "" && entry.source == "pin" {
			label = episodeLabel(entry.vod.Remarks)
		}
		kind := s.vodKind(ctx, entry.vod.TypeID, kindMap)
		forecast := forecastJSON()
		if err := s.store.InsertItem(ctx, &WatchCalendarItem{
			SnapshotID:         snapID,
			VodID:              entry.vod.ID,
			BucketDate:         entry.bucketDate,
			ContentKind:        kind,
			Title:              entry.vod.Name,
			PosterURL:          entry.vod.Pic,
			Year:               entry.vod.Year,
			HeatScore:          float64(entry.vod.Hits),
			LatestEpisodeLabel: label,
			ForecastJSON:       &forecast,
			Source:             entry.source,
			CreatedAt:          now,
		}); err != nil {
			// Roll back this week's reschedulable days so a retry re-materializes
			// them fully (frozen past days are untouched). Without this, the
			// partial rows written before the failure would be mistaken for
			// frozen rows on the next build and never completed.
			_ = s.deleteReschedulableDays(ctx, snapID, weekStart, today, rescheduleToday)
			return 0, err
		}
	}

	kept := 0
	for _, rows := range frozenByDate {
		kept += len(rows)
	}
	total := kept + len(scheduled)
	if err := s.store.UpdateSnapshot(ctx, snapID, now, total); err != nil {
		return 0, err
	}
	return total, nil
}

// rules resolves the scheduling configuration. The wiring layer owns the config
// read; by default auto-fill is enabled with no pins/excludes and a daily
// target of 12, so the pure slice is independently testable.
// deleteReschedulableDays removes the items of the days a (re)build is about
// to rewrite: today when rescheduleToday is true, and every day after today
// within the week. Frozen past days are kept. It doubles as the rollback
// cleanup after a failed insert, so partial rows never survive as "frozen".
func (s *WatchCalendarService) deleteReschedulableDays(ctx context.Context, snapID int64, weekStart, today string, rescheduleToday bool) error {
	for i := 0; i < 7; i++ {
		d := shiftDate(weekStart, i)
		freeze := (d < today) || (d == today && !rescheduleToday)
		if freeze {
			continue
		}
		if err := s.store.DeleteItemsByDate(ctx, snapID, d); err != nil {
			return err
		}
	}
	return nil
}

func (s *WatchCalendarService) rules(_ context.Context) (CalendarRules, error) {
	if s.rulesFn != nil {
		return s.rulesFn(), nil
	}
	return CalendarRules{AutoEnabled: true, DailyTarget: DefaultDailyTarget}, nil
}

type scheduledEntry struct {
	bucketDate string
	source     string
	vod        Vod
	label      string
}

func (s *WatchCalendarService) scheduleReschedulableDays(
	ctx context.Context,
	weekStart, weekEnd, today, windowEnd string,
	rescheduleToday bool,
	rules CalendarRules,
	frozenByDate map[string][]WatchCalendarItem,
	kindMap KindMap,
) ([]scheduledEntry, error) {
	excludeVod := make(map[int64]bool, len(rules.ExcludeVodIDs))
	for _, id := range rules.ExcludeVodIDs {
		excludeVod[id] = true
	}

	pinsByDate := make(map[string]map[int64]Pin)
	for _, pin := range rules.Pins {
		d := pin.BucketDate
		if d < weekStart || d > weekEnd {
			continue
		}
		if excludeVod[pin.VodID] {
			continue
		}
		if pinsByDate[d] == nil {
			pinsByDate[d] = make(map[int64]Pin)
		}
		pinsByDate[d][pin.VodID] = pin // last wins
	}

	placedDays := make(map[int64][]int)
	placedCount := make(map[int64]int)
	for d, rows := range frozenByDate {
		for _, fr := range rows {
			if fr.VodID <= 0 {
				continue
			}
			placedDays[fr.VodID] = append(placedDays[fr.VodID], dayNum(d))
			placedCount[fr.VodID]++
		}
	}

	neighborRows, err := s.store.NeighborItems(ctx, weekStart, weekEnd, MinGapDays)
	if err != nil {
		return nil, err
	}
	for _, nr := range neighborRows {
		if nr.VodID > 0 {
			placedDays[nr.VodID] = append(placedDays[nr.VodID], dayNum(nr.BucketDate))
		}
	}

	var pool []Vod
	if rules.AutoEnabled {
		pool, err = s.store.SchedulePool(ctx, rules)
		if err != nil {
			return nil, err
		}
	}
	poolByID := make(map[int64]Vod, len(pool))
	for _, row := range pool {
		poolByID[row.ID] = row
	}

	// pins may be outside the pool (lower heat); load them on demand.
	needLoad := make(map[int64]bool)
	for _, dayPins := range pinsByDate {
		for vodID := range dayPins {
			if _, ok := poolByID[vodID]; !ok {
				needLoad[vodID] = true
			}
		}
	}
	for vodID := range needLoad {
		v, err := s.store.VodByID(ctx, vodID)
		if err != nil {
			return nil, err
		}
		if v != nil && v.Status == 1 && !v.Recycled {
			poolByID[vodID] = *v
		}
	}

	out := make([]scheduledEntry, 0)
	target := rules.DailyTarget

	for i := 0; i < 7; i++ {
		d := shiftDate(weekStart, i)
		freeze := (d < today) || (d == today && !rescheduleToday)
		if freeze {
			continue
		}
		if d > windowEnd || d < weekStart || d > weekEnd {
			continue
		}

		daySet := make(map[int64]bool)
		dayKind := map[string]int{KindSeries: 0, KindAnime: 0, KindMovie: 0, KindVariety: 0}
		dayCount := 0

		// 1) pins first.
		for vodID, pin := range pinsByDate[d] {
			row, ok := poolByID[vodID]
			if !ok {
				continue
			}
			out = append(out, scheduledEntry{bucketDate: d, source: "pin", vod: row, label: pin.Label})
			daySet[vodID] = true
			k := s.vodKind(ctx, row.TypeID, kindMap)
			if _, ok := dayKind[k]; ok {
				dayKind[k]++
			}
			dayCount++
			placedDays[vodID] = append(placedDays[vodID], dayNum(d))
			placedCount[vodID]++
		}

		// 2) auto=false → only pins.
		if !rules.AutoEnabled {
			continue
		}

		// 3-5) fill the kind columns to COL_MIN.
		fillKinds := [][]string{{KindSeries, KindAnime}, {KindMovie}, {KindVariety}}
		for _, group := range fillKinds {
			for kindGroupCount(dayKind, group) < ColMin && dayCount < target {
				picked := pickFromPool(ctx, pool, group, d, daySet, placedDays, placedCount, kindMap, s.vodKind)
				if picked == nil {
					break
				}
				out = append(out, scheduledEntry{bucketDate: d, source: "auto", vod: *picked})
				daySet[picked.ID] = true
				k := s.vodKind(ctx, picked.TypeID, kindMap)
				if _, ok := dayKind[k]; ok {
					dayKind[k]++
				}
				dayCount++
				placedDays[picked.ID] = append(placedDays[picked.ID], dayNum(d))
				placedCount[picked.ID]++
			}
		}

		// rotate fill to daily_target.
		rotate := [][]string{{KindSeries, KindAnime}, {KindMovie}, {KindVariety}}
		rotIdx := 0
		for dayCount < target {
			var picked *Vod
			for try := 0; try < len(rotate); try++ {
				group := rotate[(rotIdx+try)%len(rotate)]
				picked = pickFromPool(ctx, pool, group, d, daySet, placedDays, placedCount, kindMap, s.vodKind)
				if picked != nil {
					rotIdx = (rotIdx + try + 1) % len(rotate)
					break
				}
			}
			if picked == nil {
				picked = pickFromPool(ctx, pool, nil, d, daySet, placedDays, placedCount, kindMap, s.vodKind)
			}
			if picked == nil {
				break
			}
			out = append(out, scheduledEntry{bucketDate: d, source: "auto", vod: *picked})
			daySet[picked.ID] = true
			k := s.vodKind(ctx, picked.TypeID, kindMap)
			if _, ok := dayKind[k]; ok {
				dayKind[k]++
			}
			dayCount++
			placedDays[picked.ID] = append(placedDays[picked.ID], dayNum(d))
			placedCount[picked.ID]++
		}
	}

	return out, nil
}

// vodKind resolves (and caches) a vod's kind via the store type tree.
func (s *WatchCalendarService) vodKind(ctx context.Context, typeID int64, kindMap KindMap) string {
	if cached, ok := s.kindCache[typeID]; ok {
		return cached
	}
	kind := s.resolveVodKind(ctx, typeID, kindMap)
	s.kindCache[typeID] = kind
	return kind
}

func (s *WatchCalendarService) resolveVodKind(ctx context.Context, typeID int64, kindMap KindMap) string {
	if typeID <= 0 {
		return KindSeries
	}
	switch typeID {
	case kindMap.Movie:
		return KindMovie
	case kindMap.Variety:
		return KindVariety
	case kindMap.Anime:
		return KindAnime
	case kindMap.Series:
		return KindSeries
	}
	pid, err := s.store.TypeParent(ctx, typeID)
	if err != nil || pid <= 0 {
		return KindSeries
	}
	return s.vodKind(ctx, pid, kindMap)
}

// kindOfFn resolves a vod's content kind for its type id during scheduling.
type kindOfFn func(ctx context.Context, typeID int64, kindMap KindMap) string

func kindGroupCount(dayKind map[string]int, group []string) int {
	n := 0
	for _, k := range group {
		n += dayKind[k]
	}
	return n
}

// pickFromPool selects the next vod for a day: not already in the day, with a
// day gap >= MinGapDays from every previously placed day, matching the kind
// group (nil = any kind), preferring the lowest placedCount and then the pool
// order (hits DESC, id ASC). Returns nil when nothing fits.
func pickFromPool(ctx context.Context, pool []Vod, kindGroup []string, day string, daySet map[int64]bool, placedDays map[int64][]int, placedCount map[int64]int, kindMap KindMap, kindOf kindOfFn) *Vod {
	dn := dayNum(day)
	var best *Vod
	bestPc := -1
	for i := range pool {
		row := pool[i]
		vid := row.ID
		if vid <= 0 || daySet[vid] {
			continue
		}
		conflict := false
		for _, used := range placedDays[vid] {
			if absInt(dn-used) < MinGapDays {
				conflict = true
				break
			}
		}
		if conflict {
			continue
		}
		if kindGroup != nil {
			k := kindOf(ctx, row.TypeID, kindMap)
			if !inStrings(k, kindGroup) {
				continue
			}
		}
		pc := placedCount[vid]
		if bestPc == -1 || pc < bestPc {
			best = &pool[i]
			bestPc = pc
			if pc == 0 {
				break
			}
		}
	}
	return best
}

// ——— read helpers ———

func (s *WatchCalendarService) ensureSnapshot(ctx context.Context, weekStart string, now time.Time) (*WatchCalendarSnapshot, error) {
	snap, err := s.store.SnapshotByWeek(ctx, weekStart)
	if err != nil {
		return nil, err
	}
	if snap != nil {
		return snap, nil
	}
	current, err := resolveWeekStart("current", now)
	if err != nil {
		return nil, err
	}
	if weekStart == current {
		if _, err := s.materializeWeek(ctx, weekStart, now); err != nil {
			return nil, err
		}
		snap, err = s.store.SnapshotByWeek(ctx, weekStart)
		if err != nil {
			return nil, err
		}
	}
	if snap == nil {
		return nil, ErrSnapshotNotFound
	}
	return snap, nil
}

func (s *WatchCalendarService) historyStartDate(ctx context.Context, now time.Time) (string, error) {
	oldest, err := s.store.OldestWeekStart(ctx)
	if err != nil {
		return "", err
	}
	if oldest != "" {
		return oldest, nil
	}
	return resolveWeekStart("current", now)
}

func (s *WatchCalendarService) dayKindCounts(ctx context.Context, snapshotID int64) (map[string]int, error) {
	items, err := s.store.ListSnapshotItems(ctx, snapshotID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]int)
	for _, it := range items {
		out[it.BucketDate+":"+it.ContentKind]++
	}
	return out, nil
}

// pageItems returns one kind group's page for a day.
type itemPage struct {
	items []CalendarItemView
	total int
	next  *string
}

func (s *WatchCalendarService) pageItems(ctx context.Context, snapshotID int64, date, kind, sortBy string, limit int, cursor string) (*itemPage, error) {
	items, err := s.listDayItemsForKind(ctx, snapshotID, date, kind, sortBy)
	if err != nil {
		return nil, err
	}
	total := len(items)
	offset := 0
	if cursor != "" {
		if o, ok := decodeCursorOffset(cursor); ok {
			offset = clampOffset(o)
		}
	}
	if offset > len(items) {
		offset = len(items)
	}
	end := offset + limit
	if end > len(items) {
		end = len(items)
	}
	page := items[offset:end]
	var next *string
	if end < total {
		c := encodeCursorOffset(end)
		next = &c
	}
	return &itemPage{items: page, total: total, next: next}, nil
}

// listDayItems returns all items of a day, enriched with type_id, sorted.
func (s *WatchCalendarService) listDayItems(ctx context.Context, snapshotID int64, date, sortBy string) ([]CalendarItemView, error) {
	items, err := s.listDayItemsForKind(ctx, snapshotID, date, "all", sortBy)
	if err != nil {
		return nil, err
	}
	if len(items) > MaxDayItems {
		items = items[:MaxDayItems]
	}
	return items, nil
}

func (s *WatchCalendarService) listDayItemsForKind(ctx context.Context, snapshotID int64, date, kind, sortBy string) ([]CalendarItemView, error) {
	items, err := s.store.ListSnapshotItems(ctx, snapshotID)
	if err != nil {
		return nil, err
	}
	rows := make([]WatchCalendarItem, 0, len(items))
	for _, it := range items {
		if it.BucketDate != date {
			continue
		}
		if kind != "all" && it.ContentKind != kind {
			continue
		}
		rows = append(rows, it)
	}
	sort.Slice(rows, func(i, j int) bool {
		if sortBy == "year" {
			if rows[i].Year != rows[j].Year {
				return rows[i].Year > rows[j].Year
			}
		}
		if rows[i].HeatScore != rows[j].HeatScore {
			return rows[i].HeatScore > rows[j].HeatScore
		}
		return rows[i].ID > rows[j].ID
	})

	// attach type_id via the vod lookup, cached per vod id.
	typeCache := make(map[int64]int64)
	out := make([]CalendarItemView, 0, len(rows))
	for _, it := range rows {
		typeID, ok := typeCache[it.VodID]
		if !ok {
			typeID = 0
			if v, err := s.store.VodByID(ctx, it.VodID); err == nil && v != nil {
				typeID = v.TypeID
			}
			typeCache[it.VodID] = typeID
		}
		out = append(out, formatCalendarItem(it, typeID))
	}
	return out, nil
}

func formatCalendarItem(it WatchCalendarItem, typeID int64) CalendarItemView {
	var forecast any
	if it.ForecastJSON != nil && *it.ForecastJSON != "" {
		var m map[string]any
		if err := json.Unmarshal([]byte(*it.ForecastJSON), &m); err == nil {
			forecast = m
		}
	}
	v := CalendarItemView{
		ID:                 itoa(it.VodID),
		VodID:              it.VodID,
		TypeID:             typeID,
		Title:              it.Title,
		ContentKind:        it.ContentKind,
		Year:               it.Year,
		HeatScore:          it.HeatScore,
		PosterURL:          it.PosterURL,
		LatestEpisodeLabel: it.LatestEpisodeLabel,
		Forecast:           forecast,
	}
	if it.Source != "" {
		v.Source = it.Source
	}
	return v
}

func formatSnapshot(snap *WatchCalendarSnapshot) SnapshotView {
	return SnapshotView{
		ID:            "watch-calendar-snapshot:" + itoa(snap.ID),
		WeekStartDate: snap.WeekStartDate,
		GeneratedAt:   formatTime(snap.GeneratedAt),
		ItemCount:     snap.ItemCount,
	}
}

// ——— channels ———

func matchItems(col Channel, items []CalendarItemView) []CalendarItemView {
	switch col.Match {
	case "hits":
		return items
	case "kinds":
		var out []CalendarItemView
		for _, it := range items {
			if inStrings(it.ContentKind, col.Kinds) {
				out = append(out, it)
			}
		}
		return out
	default: // types
		set := setOf(col.TypeIDs)
		var out []CalendarItemView
		for _, it := range items {
			if it.TypeID > 0 && set[it.TypeID] {
				out = append(out, it)
			}
		}
		return out
	}
}

func contentDayTotal(channels []Channel, items []CalendarItemView) int {
	sum := 0
	for _, col := range channels {
		sum += len(matchItems(col, items))
	}
	return sum
}

func buildChannels(channels []Channel, items []CalendarItemView, limit, offset int, sortBy string) []ChannelView {
	if limit < 1 {
		limit = 1
	}
	if offset < 0 {
		offset = 0
	}
	out := make([]ChannelView, 0, len(channels))
	for _, col := range channels {
		matched := matchItems(col, items)
		sort.Slice(matched, func(i, j int) bool {
			if sortBy == "year" {
				if matched[i].Year != matched[j].Year {
					return matched[i].Year > matched[j].Year
				}
			}
			if matched[i].HeatScore != matched[j].HeatScore {
				return matched[i].HeatScore > matched[j].HeatScore
			}
			return matched[i].VodID > matched[j].VodID
		})
		total := len(matched)
		start := offset
		if start > total {
			start = total
		}
		end := start + limit
		if end > total {
			end = total
		}
		preview := matched[start:end]
		nextOff := end
		var cursor *string
		if nextOff < total {
			c := encodeCursorOffset(nextOff)
			cursor = &c
		}
		out = append(out, ChannelView{
			Key:     col.Key,
			Name:    col.Name,
			More:    col.More,
			Total:   total,
			Preview: preview,
			Cursor:  cursor,
		})
	}
	return out
}

func filterChannelsByKey(channels []Channel, key string) []Channel {
	var out []Channel
	for _, c := range channels {
		if c.Key == key {
			out = append(out, c)
		}
	}
	return out
}

// ——— misc helpers ———

func normalizeCalendarKind(kind string) (string, error) {
	k := strings.ToLower(trimSpace(kind))
	if k == "" {
		k = "all"
	}
	if k != "all" && !IsKind(k) {
		return "", ErrValidationFailed
	}
	return k, nil
}

func encodeCursorOffset(offset int) string {
	b, _ := json.Marshal(map[string]int{"o": offset})
	return base64.StdEncoding.EncodeToString(b)
}

func decodeCursorOffset(cursor string) (int, bool) {
	raw, err := base64.StdEncoding.DecodeString(cursor)
	if err != nil {
		return 0, false
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return 0, false
	}
	o, ok := m["o"].(float64)
	if !ok {
		return 0, false
	}
	return int(o), true
}

func clampOffset(o int) int {
	if o < 0 {
		return 0
	}
	if o > 10000 {
		return 10000
	}
	return o
}

func forecastJSON() string {
	b, _ := json.Marshal(map[string]any{
		"kind":       "scheduled",
		"label":      "排期",
		"confidence": "high",
		"predicted":  true,
	})
	return string(b)
}

func episodeLabel(remarks string) string {
	r := trimSpace(remarks)
	if r == "" || r == "正片" {
		return ""
	}
	return r
}

func inStrings(s string, list []string) bool {
	for _, x := range list {
		if s == x {
			return true
		}
	}
	return false
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func trimSpace(s string) string {
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\t' || s[0] == '\n' || s[0] == '\r') {
		s = s[1:]
	}
	for len(s) > 0 && (s[len(s)-1] == ' ' || s[len(s)-1] == '\t' || s[len(s)-1] == '\n' || s[len(s)-1] == '\r') {
		s = s[:len(s)-1]
	}
	return s
}
