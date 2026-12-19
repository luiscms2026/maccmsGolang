package kanjutheme

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

// MemoryStore is an in-memory Store for tests and local development. It
// simulates the six plugin_kanjutheme_* tables and the read-only vod/type
// views, and enforces every unique constraint the task names. It is not shared
// across processes and must not be used to persist real data.
type MemoryStore struct {
	mu sync.Mutex

	nextPlaylistID int64
	nextItemID     int64
	nextSnapshotID int64
	nextCalItemID  int64
	nextSkipID     int64

	playlists map[int64]*Playlist
	items     map[int64]*PlaylistItem // keyed by item id
	favorites map[string]time.Time    // "userID:playlistID" -> created_at

	snapshots map[int64]*WatchCalendarSnapshot
	calItems  map[int64]*WatchCalendarItem

	skips map[string]*SkipSetting // "userID:vodID"

	vods    map[int64]*Vod
	typePID map[int64]int64 // type id -> parent type id
	kindMap KindMap

	enabled    bool
	lockHeld   bool
	lockErr    error // test hook: when non-nil, ClaimBuildLock returns (false, lockErr)
	failInsert error // test hook: InsertItem returns it

	failInsertOn int // test hook: fail the n-th InsertItem call (1-indexed); 0 = off
	insertCalls  int
}

// NewMemoryStore returns an empty MemoryStore (plugin disabled, no rows).
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		playlists: make(map[int64]*Playlist),
		items:     make(map[int64]*PlaylistItem),
		favorites: make(map[string]time.Time),
		snapshots: make(map[int64]*WatchCalendarSnapshot),
		calItems:  make(map[int64]*WatchCalendarItem),
		skips:     make(map[string]*SkipSetting),
		vods:      make(map[int64]*Vod),
		typePID:   make(map[int64]int64),
	}
}

// ——— seeding helpers (tests) ———

// SetEnabled sets the kanjutheme plugin enabled state (plugin.status == 2).
func (m *MemoryStore) SetEnabled(v bool) { m.mu.Lock(); defer m.mu.Unlock(); m.enabled = v }

// AddVod seeds a vod row.
func (m *MemoryStore) AddVod(v Vod) { m.mu.Lock(); defer m.mu.Unlock(); m.vods[v.ID] = &v }

// SetTypePID seeds a type row's parent id.
func (m *MemoryStore) SetTypePID(typeID, parentID int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.typePID[typeID] = parentID
}

// SetKindMap sets the root type ids for kind resolution.
func (m *MemoryStore) SetKindMap(k KindMap) { m.mu.Lock(); defer m.mu.Unlock(); m.kindMap = k }

// SeedPlaylist seeds a playlist row (with its id).
func (m *MemoryStore) SeedPlaylist(p Playlist) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.playlists[p.ID] = clonePlaylist(&p)
	if p.ID >= m.nextPlaylistID {
		m.nextPlaylistID = p.ID + 1
	}
}

// SeedItem seeds a playlist item row (with its id).
func (m *MemoryStore) SeedItem(it PlaylistItem) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := it
	m.items[it.ID] = &cp
	if it.ID >= m.nextItemID {
		m.nextItemID = it.ID + 1
	}
}

// SeedSnapshot seeds a snapshot row (with its id).
func (m *MemoryStore) SeedSnapshot(s WatchCalendarSnapshot) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := s
	m.snapshots[s.ID] = &cp
	if s.ID >= m.nextSnapshotID {
		m.nextSnapshotID = s.ID + 1
	}
}

// SeedCalItem seeds a watch-calendar item row (with its id).
func (m *MemoryStore) SeedCalItem(it WatchCalendarItem) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := it
	m.calItems[it.ID] = &cp
	if it.ID >= m.nextCalItemID {
		m.nextCalItemID = it.ID + 1
	}
}

// SetInsertItemErr installs a test hook returned by InsertItem (fault
// injection for a failed materialization).
func (m *MemoryStore) SetInsertItemErr(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failInsert = err
}

// SetInsertItemFailOn installs a test hook that makes the n-th InsertItem call
// (1-indexed) fail, so a test can inject a partial materialization (the first
// n-1 inserts succeed, the n-th fails).
func (m *MemoryStore) SetInsertItemFailOn(n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failInsertOn = n
	m.insertCalls = 0
}

// SetLockErr installs a test hook returned by ClaimBuildLock (fault injection:
// the lock is held by another builder).
func (m *MemoryStore) SetLockErr(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lockErr = err
}

// ——— introspection helpers (tests) ———

// PlaylistCount returns the number of playlist rows.
func (m *MemoryStore) PlaylistCount() int { m.mu.Lock(); defer m.mu.Unlock(); return len(m.playlists) }

// ItemCount returns the number of playlist item rows.
func (m *MemoryStore) ItemCount() int { m.mu.Lock(); defer m.mu.Unlock(); return len(m.items) }

// SnapshotCount returns the number of snapshot rows.
func (m *MemoryStore) SnapshotCount() int { m.mu.Lock(); defer m.mu.Unlock(); return len(m.snapshots) }

// CalItemCount returns the number of watch-calendar item rows.
func (m *MemoryStore) CalItemCount() int { m.mu.Lock(); defer m.mu.Unlock(); return len(m.calItems) }

// PlaylistByIDUnsafe returns the stored playlist (test helper).
func (m *MemoryStore) PlaylistByIDUnsafe(id int64) *Playlist {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p, ok := m.playlists[id]; ok {
		return clonePlaylist(p)
	}
	return nil
}

// SnapshotIDs returns the ids of every snapshot (test helper).
func (m *MemoryStore) SnapshotIDs() []int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids := make([]int64, 0, len(m.snapshots))
	for id := range m.snapshots {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// ——— playlist ———

func (m *MemoryStore) PlaylistByID(_ context.Context, id int64) (*Playlist, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p, ok := m.playlists[id]; ok {
		return clonePlaylist(p), nil
	}
	return nil, nil
}

func (m *MemoryStore) PlaylistByShareCode(_ context.Context, code string) (*Playlist, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	code = strings.ToUpper(strings.TrimSpace(code))
	for _, p := range m.playlists {
		if p.ShareCode != nil && strings.ToUpper(*p.ShareCode) == code {
			return clonePlaylist(p), nil
		}
	}
	return nil, nil
}

func (m *MemoryStore) SystemPlaylist(_ context.Context, userID int64) (*Playlist, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.playlists {
		if p.UserID == userID && p.SystemKey != nil && *p.SystemKey == SystemKeyFav {
			return clonePlaylist(p), nil
		}
	}
	return nil, nil
}

func (m *MemoryStore) CreatePlaylist(_ context.Context, p *Playlist) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	// UK (user_id, system_key): only system playlists (system_key != nil) are
	// constrained — a user may own many self-built (system_key=nil) playlists.
	if p.SystemKey != nil {
		for _, existing := range m.playlists {
			if existing.UserID == p.UserID && existing.SystemKey != nil && *existing.SystemKey == *p.SystemKey {
				return ErrDuplicateKey
			}
		}
	}
	m.nextPlaylistID++
	p.ID = m.nextPlaylistID
	cp := clonePlaylist(p)
	m.playlists[p.ID] = cp
	return nil
}

func (m *MemoryStore) UpdatePlaylist(_ context.Context, id int64, patch PlaylistPatch) (*Playlist, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.playlists[id]
	if !ok {
		return nil, nil
	}
	if patch.Title != nil {
		p.Title = *patch.Title
	}
	if patch.Summary != nil {
		p.Summary = *patch.Summary
	}
	if patch.Cover != nil {
		p.Cover = *patch.Cover
	}
	if patch.Visibility != nil {
		p.Visibility = *patch.Visibility
	}
	p.UpdatedAt = time.Now().UTC()
	return clonePlaylist(p), nil
}

func (m *MemoryStore) DeletePlaylist(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.playlists[id]; !ok {
		return nil
	}
	// cascade: items first, then favorites, then the playlist.
	for itemID, it := range m.items {
		if it.PlaylistID == id {
			delete(m.items, itemID)
		}
	}
	for key := range m.favorites {
		if favoritePlaylistID(key) == id {
			delete(m.favorites, key)
		}
	}
	delete(m.playlists, id)
	return nil
}

func (m *MemoryStore) SetShareCode(_ context.Context, id int64, code string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	// UK share_code: reject when another playlist already uses the code
	// (case-insensitive, matching v11 byCode uppercases).
	up := strings.ToUpper(strings.TrimSpace(code))
	for otherID, other := range m.playlists {
		if otherID == id {
			continue
		}
		if other.ShareCode != nil && strings.ToUpper(strings.TrimSpace(*other.ShareCode)) == up {
			return ErrDuplicateKey
		}
	}
	if p, ok := m.playlists[id]; ok {
		p.ShareCode = &code
		p.UpdatedAt = time.Now().UTC()
	}
	return nil
}

func (m *MemoryStore) ListMinePlaylists(_ context.Context, userID int64, kind string) ([]Playlist, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Playlist
	for _, p := range m.playlists {
		if p.UserID != userID || p.Kind != kind {
			continue
		}
		out = append(out, *clonePlaylist(p))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsSystem != out[j].IsSystem {
			return out[i].IsSystem // is_system DESC
		}
		return out[i].ID > out[j].ID // id DESC
	})
	return out, nil
}

func (m *MemoryStore) ListPublicPlaylists(_ context.Context, sortBy string, page, perPage int) ([]Playlist, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var all []Playlist
	for _, p := range m.playlists {
		if p.Visibility != 1 {
			continue
		}
		all = append(all, *clonePlaylist(p))
	}
	sort.Slice(all, func(i, j int) bool {
		if sortBy == "new" {
			if !all[i].CreatedAt.Equal(all[j].CreatedAt) {
				return all[i].CreatedAt.After(all[j].CreatedAt)
			}
			return all[i].ID > all[j].ID
		}
		if all[i].FavCount != all[j].FavCount {
			return all[i].FavCount > all[j].FavCount
		}
		return all[i].ID > all[j].ID
	})
	total := int64(len(all))
	start := (page - 1) * perPage
	if start < 0 {
		start = 0
	}
	if start > len(all) {
		start = len(all)
	}
	end := start + perPage
	if end > len(all) {
		end = len(all)
	}
	return all[start:end], total, nil
}

func (m *MemoryStore) PlaylistItems(_ context.Context, playlistID int64) ([]PlaylistItem, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []PlaylistItem
	for _, it := range m.items {
		if it.PlaylistID == playlistID {
			out = append(out, *it)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Sort != out[j].Sort {
			return out[i].Sort < out[j].Sort
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (m *MemoryStore) FindPlaylistItem(_ context.Context, playlistID, vodID int64) (*PlaylistItem, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, it := range m.items {
		if it.PlaylistID == playlistID && it.VodID == vodID {
			cp := *it
			return &cp, nil
		}
	}
	return nil, nil
}

func (m *MemoryStore) InsertPlaylistItem(_ context.Context, item *PlaylistItem) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	// idempotent: a duplicate (playlist_id, vod_id) is a no-op.
	for _, it := range m.items {
		if it.PlaylistID == item.PlaylistID && it.VodID == item.VodID {
			item.ID = it.ID
			return nil
		}
	}
	m.nextItemID++
	item.ID = m.nextItemID
	cp := *item
	m.items[item.ID] = &cp
	if p, ok := m.playlists[item.PlaylistID]; ok {
		p.UpdatedAt = time.Now().UTC()
	}
	return nil
}

func (m *MemoryStore) DeletePlaylistItem(_ context.Context, playlistID, vodID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, it := range m.items {
		if it.PlaylistID == playlistID && it.VodID == vodID {
			delete(m.items, id)
		}
	}
	if p, ok := m.playlists[playlistID]; ok {
		p.UpdatedAt = time.Now().UTC()
	}
	return nil
}

func (m *MemoryStore) PlaylistItemCount(_ context.Context, playlistID int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, it := range m.items {
		if it.PlaylistID == playlistID {
			n++
		}
	}
	return n, nil
}

func (m *MemoryStore) IsFavorited(_ context.Context, userID, playlistID int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.favorites[favKey(userID, playlistID)]
	return ok, nil
}

func (m *MemoryStore) FavoritePlaylist(_ context.Context, userID, playlistID int64, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := favKey(userID, playlistID)
	if _, ok := m.favorites[key]; ok {
		return nil // concurrent duplicate: swallow, no double count.
	}
	m.favorites[key] = now
	if p, ok := m.playlists[playlistID]; ok {
		p.FavCount++
		p.UpdatedAt = now
	}
	return nil
}

func (m *MemoryStore) UnfavoritePlaylist(_ context.Context, userID, playlistID int64, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := favKey(userID, playlistID)
	if _, ok := m.favorites[key]; !ok {
		return nil
	}
	delete(m.favorites, key)
	if p, ok := m.playlists[playlistID]; ok && p.FavCount > 0 {
		p.FavCount--
		p.UpdatedAt = now
	}
	return nil
}

func (m *MemoryStore) ListFavorited(_ context.Context, userID int64, kind string) ([]Playlist, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	type fav struct {
		playlistID int64
		createdAt  time.Time
	}
	var favs []fav
	for key, createdAt := range m.favorites {
		uid := favoriteUserID(key)
		if uid != userID {
			continue
		}
		favs = append(favs, fav{playlistID: favoritePlaylistID(key), createdAt: createdAt})
	}
	sort.Slice(favs, func(i, j int) bool {
		if !favs[i].createdAt.Equal(favs[j].createdAt) {
			return favs[i].createdAt.After(favs[j].createdAt)
		}
		return favs[i].playlistID > favs[j].playlistID
	})
	var out []Playlist
	for _, f := range favs {
		p, ok := m.playlists[f.playlistID]
		if !ok || p.Kind != kind || p.IsSystem || p.Visibility != 1 {
			continue
		}
		out = append(out, *clonePlaylist(p))
		if len(out) >= FavoriteListLimit {
			break
		}
	}
	return out, nil
}

func (m *MemoryStore) VodVisible(_ context.Context, vodID int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.vods[vodID]
	if !ok {
		return false, nil
	}
	return v.Status == 1 && !v.Recycled, nil
}

func (m *MemoryStore) VodByID(_ context.Context, vodID int64) (*Vod, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if v, ok := m.vods[vodID]; ok {
		cp := *v
		return &cp, nil
	}
	return nil, nil
}

// ——— watch calendar ———

func (m *MemoryStore) PluginEnabled(context.Context) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.enabled, nil
}

func (m *MemoryStore) ClaimBuildLock(context.Context) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lockErr != nil {
		return false, m.lockErr
	}
	if m.lockHeld {
		return false, nil
	}
	m.lockHeld = true
	return true, nil
}

func (m *MemoryStore) ReleaseBuildLock(context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lockHeld = false
}

func (m *MemoryStore) SnapshotByWeek(_ context.Context, weekStart string) (*WatchCalendarSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.snapshots {
		if s.WeekStartDate == weekStart {
			cp := *s
			return &cp, nil
		}
	}
	return nil, nil
}

func (m *MemoryStore) InsertSnapshot(_ context.Context, weekStart string, generatedAt time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	// UK week_start_date: if somehow already present, reuse it (defensive).
	for _, s := range m.snapshots {
		if s.WeekStartDate == weekStart {
			return s.ID, nil
		}
	}
	m.nextSnapshotID++
	s := &WatchCalendarSnapshot{ID: m.nextSnapshotID, WeekStartDate: weekStart, GeneratedAt: generatedAt, ItemCount: 0}
	m.snapshots[s.ID] = s
	return s.ID, nil
}

func (m *MemoryStore) UpdateSnapshot(_ context.Context, id int64, generatedAt time.Time, itemCount int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.snapshots[id]; ok {
		s.GeneratedAt = generatedAt
		s.ItemCount = itemCount
	}
	return nil
}

func (m *MemoryStore) ListSnapshotItems(_ context.Context, snapshotID int64) ([]WatchCalendarItem, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []WatchCalendarItem
	for _, it := range m.calItems {
		if it.SnapshotID == snapshotID {
			out = append(out, *it)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (m *MemoryStore) DeleteItemsByDate(_ context.Context, snapshotID int64, bucketDate string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, it := range m.calItems {
		if it.SnapshotID == snapshotID && it.BucketDate == bucketDate {
			delete(m.calItems, id)
		}
	}
	return nil
}

func (m *MemoryStore) InsertItem(_ context.Context, item *WatchCalendarItem) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failInsert != nil {
		return m.failInsert
	}
	if m.failInsertOn > 0 {
		m.insertCalls++
		if m.insertCalls == m.failInsertOn {
			return errors.New("kanjutheme: injected insert failure")
		}
	}
	// UK (snapshot_id, bucket_date, vod_id): idempotent no-op on duplicate, so
	// a rebuild can never leave two rows for the same (snapshot, date, vod).
	for _, it := range m.calItems {
		if it.SnapshotID == item.SnapshotID && it.BucketDate == item.BucketDate && it.VodID == item.VodID {
			item.ID = it.ID
			return nil
		}
	}
	m.nextCalItemID++
	item.ID = m.nextCalItemID
	cp := *item
	m.calItems[item.ID] = &cp
	return nil
}

func (m *MemoryStore) OldestWeekStart(context.Context) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.snapshots) == 0 {
		return "", nil
	}
	best := ""
	for _, s := range m.snapshots {
		if best == "" || s.WeekStartDate < best {
			best = s.WeekStartDate
		}
	}
	return best, nil
}

func (m *MemoryStore) SchedulePool(_ context.Context, rules CalendarRules) ([]Vod, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	excludeType := setOf(rules.ExcludeTypeIDs)
	excludeVod := setOf(rules.ExcludeVodIDs)
	sourceType := setOf(rules.SourceTypeIDs)
	hasSource := len(sourceType) > 0

	var pool []Vod
	for _, v := range m.vods {
		if v.Status != 1 || v.Recycled {
			continue
		}
		if hasSource && !sourceType[v.TypeID] {
			continue
		}
		if excludeType[v.TypeID] || excludeVod[v.ID] {
			continue
		}
		pool = append(pool, *v)
	}
	sort.Slice(pool, func(i, j int) bool {
		if pool[i].Hits != pool[j].Hits {
			return pool[i].Hits > pool[j].Hits
		}
		return pool[i].ID < pool[j].ID
	})
	if len(pool) > PoolLimit {
		pool = pool[:PoolLimit]
	}
	return pool, nil
}

func (m *MemoryStore) NeighborItems(_ context.Context, weekStart, weekEnd string, gapDays int) ([]WatchCalendarItem, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	lo := shiftDate(weekStart, 1-gapDays)
	hi := shiftDate(weekStart, -1)
	lo2 := shiftDate(weekEnd, 1)
	hi2 := shiftDate(weekEnd, gapDays-1)
	var out []WatchCalendarItem
	for _, it := range m.calItems {
		if (it.BucketDate >= lo && it.BucketDate <= hi) || (it.BucketDate >= lo2 && it.BucketDate <= hi2) {
			out = append(out, *it)
		}
	}
	return out, nil
}

func (m *MemoryStore) RootKinds(context.Context) (KindMap, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.kindMap, nil
}

func (m *MemoryStore) TypeParent(_ context.Context, typeID int64) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.typePID[typeID], nil
}

// ——— skip settings ———

func (m *MemoryStore) SkipSetting(_ context.Context, userID, vodID int64) (*SkipSetting, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.skips[skipKey(userID, vodID)]; ok {
		cp := *s
		return &cp, nil
	}
	return nil, nil
}

func (m *MemoryStore) UpsertSkipSetting(_ context.Context, s *SkipSetting) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := skipKey(s.UserID, s.VodID)
	if existing, ok := m.skips[key]; ok {
		s.ID = existing.ID
		cp := *s
		m.skips[key] = &cp
		return nil
	}
	m.nextSkipID++
	s.ID = m.nextSkipID
	cp := *s
	m.skips[key] = &cp
	return nil
}

// ——— helpers ———

func clonePlaylist(p *Playlist) *Playlist {
	if p == nil {
		return nil
	}
	cp := *p
	if p.SystemKey != nil {
		v := *p.SystemKey
		cp.SystemKey = &v
	}
	if p.ShareCode != nil {
		v := *p.ShareCode
		cp.ShareCode = &v
	}
	return &cp
}

func favKey(userID, playlistID int64) string {
	return itoa(userID) + ":" + itoa(playlistID)
}

func favoriteUserID(key string) int64 {
	return atoiBeforeColon(key)
}

func favoritePlaylistID(key string) int64 {
	i := strings.IndexByte(key, ':')
	if i < 0 {
		return 0
	}
	return atoi(key[i+1:])
}

func skipKey(userID, vodID int64) string {
	return itoa(userID) + ":" + itoa(vodID)
}

func setOf(ids []int64) map[int64]bool {
	out := make(map[int64]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func atoiBeforeColon(s string) int64 {
	i := strings.IndexByte(s, ':')
	if i < 0 {
		return 0
	}
	return atoi(s[:i])
}

func atoi(s string) int64 {
	var n int64
	neg := false
	for j := 0; j < len(s); j++ {
		c := s[j]
		if c == '-' && j == 0 {
			neg = true
			continue
		}
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int64(c-'0')
	}
	if neg {
		return -n
	}
	return n
}
