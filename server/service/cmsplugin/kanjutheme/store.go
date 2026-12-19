package kanjutheme

import (
	"context"
	"time"
)

// Store is the persistence boundary for the kanjutheme slice. A GORM adapter
// implements it in production against the six plugin_kanjutheme_* tables (and
// the read-only vod/type views the watch calendar consumes); MemoryStore backs
// tests and local dev. All unique constraints named in the task are the Store's
// responsibility (share_code, (user_id, system_key), (playlist_id, vod_id),
// (user_id, playlist_id), week_start_date, (snapshot_id, bucket_date, vod_id),
// (user_id, vod_id)); the Service layers above are pure orchestrators.
type Store interface {
	// ——— playlist ———

	// PlaylistByID returns the playlist row or nil when absent.
	PlaylistByID(ctx context.Context, id int64) (*Playlist, error)
	// PlaylistByShareCode returns the playlist with the given share code
	// (case-insensitive lookup, v11 byCode uppercases), or nil.
	PlaylistByShareCode(ctx context.Context, code string) (*Playlist, error)
	// SystemPlaylist returns the user's system playlist (system_key="fav"), or
	// nil when it does not exist yet.
	SystemPlaylist(ctx context.Context, userID int64) (*Playlist, error)
	// CreatePlaylist inserts a playlist and sets p.ID.
	CreatePlaylist(ctx context.Context, p *Playlist) error
	// UpdatePlaylist applies the sparse patch and returns the fresh row.
	UpdatePlaylist(ctx context.Context, id int64, patch PlaylistPatch) (*Playlist, error)
	// DeletePlaylist deletes the playlist and (in the same transaction) its
	// items and favorites — v11 delete() removes item rows first, then the
	// favorites, then the playlist.
	DeletePlaylist(ctx context.Context, id int64) error
	// SetShareCode writes the generated share code onto the playlist row.
	SetShareCode(ctx context.Context, id int64, code string) error
	// ListMinePlaylists returns the user's playlists of the given kind ordered
	// is_system DESC, id DESC (v11 listMine).
	ListMinePlaylists(ctx context.Context, userID int64, kind string) ([]Playlist, error)
	// ListPublicPlaylists returns public (visibility=1) playlists ordered by
	// sort ("new": created_at DESC id DESC; else fav_count DESC id DESC) with
	// pagination, plus the total count (v11 explore).
	ListPublicPlaylists(ctx context.Context, sort string, page, perPage int) ([]Playlist, int64, error)

	// PlaylistItems returns the playlist's items ordered sort ASC, id ASC.
	PlaylistItems(ctx context.Context, playlistID int64) ([]PlaylistItem, error)
	// FindPlaylistItem returns the item (playlist_id, vod_id) or nil.
	FindPlaylistItem(ctx context.Context, playlistID, vodID int64) (*PlaylistItem, error)
	// InsertPlaylistItem inserts an item (UK (playlist_id, vod_id)) and sets
	// item.ID. A duplicate is a no-op success (idempotent add, v11 addItem
	// returns the existing row).
	InsertPlaylistItem(ctx context.Context, item *PlaylistItem) error
	// DeletePlaylistItem removes the item (playlist_id, vod_id).
	DeletePlaylistItem(ctx context.Context, playlistID, vodID int64) error
	// PlaylistItemCount returns the number of items in the playlist.
	PlaylistItemCount(ctx context.Context, playlistID int64) (int, error)

	// IsFavorited reports whether the user favorited the playlist.
	IsFavorited(ctx context.Context, userID, playlistID int64) (bool, error)
	// FavoritePlaylist inserts the favorite row (UK (user_id, playlist_id))
	// and increments fav_count in one transaction; a concurrent duplicate
	// insert is swallowed without double-counting.
	FavoritePlaylist(ctx context.Context, userID, playlistID int64, now time.Time) error
	// UnfavoritePlaylist removes the favorite row and decrements fav_count only
	// if a row was actually removed (IF fav_count>0 guard).
	UnfavoritePlaylist(ctx context.Context, userID, playlistID int64, now time.Time) error
	// ListFavorited returns the user's favorited public, non-system playlists
	// of the kind, ordered by favorite time DESC (v11 listFavorited).
	ListFavorited(ctx context.Context, userID int64, kind string) ([]Playlist, error)

	// VodVisible reports whether a vod exists, is status=1 and not recycled.
	VodVisible(ctx context.Context, vodID int64) (bool, error)
	// VodByID returns a vod by id (used for pin lookup and item enrichment).
	VodByID(ctx context.Context, vodID int64) (*Vod, error)

	// ——— watch calendar ———

	// PluginEnabled reports whether the kanjutheme plugin is enabled
	// (plugin.status = 2). buildWeek skips when false.
	PluginEnabled(ctx context.Context) (bool, error)
	// ClaimBuildLock claims the build lock (Valkey SET NX EX). ok=false means
	// another build holds it and this run must skip without error.
	ClaimBuildLock(ctx context.Context) (bool, error)
	// ReleaseBuildLock releases the build lock.
	ReleaseBuildLock(ctx context.Context)

	// SnapshotByWeek returns the snapshot with the given week_start_date, or
	// nil when absent.
	SnapshotByWeek(ctx context.Context, weekStart string) (*WatchCalendarSnapshot, error)
	// InsertSnapshot inserts a new snapshot (UK week_start_date) and returns
	// its id.
	InsertSnapshot(ctx context.Context, weekStart string, generatedAt time.Time) (int64, error)
	// UpdateSnapshot updates the snapshot's generated_at and item_count.
	UpdateSnapshot(ctx context.Context, id int64, generatedAt time.Time, itemCount int) error
	// ListSnapshotItems returns every item of a snapshot.
	ListSnapshotItems(ctx context.Context, snapshotID int64) ([]WatchCalendarItem, error)
	// DeleteItemsByDate removes every item of a snapshot for one bucket_date.
	DeleteItemsByDate(ctx context.Context, snapshotID int64, bucketDate string) error
	// InsertItem inserts one item (UK (snapshot_id, bucket_date, vod_id)).
	InsertItem(ctx context.Context, item *WatchCalendarItem) error
	// OldestWeekStart returns the earliest snapshot week_start_date (v11
	// historyStartDate), or "" when there are no snapshots.
	OldestWeekStart(ctx context.Context) (string, error)

	// SchedulePool returns the auto-scheduling vod pool (status=1, not
	// recycled, not in the exclude lists, hits DESC id ASC, capped at
	// PoolLimit), empty when auto is disabled.
	SchedulePool(ctx context.Context, rules CalendarRules) ([]Vod, error)
	// NeighborItems returns the items of adjacent weeks whose bucket_date lies
	// within [weekStart-(gap-1), weekStart-1] or [weekEnd+1, weekEnd+(gap-1)],
	// used to enforce the cross-week MIN_GAP_DAYS constraint.
	NeighborItems(ctx context.Context, weekStart, weekEnd string, gapDays int) ([]WatchCalendarItem, error)
	// RootKinds returns the root type ids for series/anime/movie/variety (v11
	// loadRootTypeIds).
	RootKinds(ctx context.Context) (KindMap, error)
	// TypeParent returns the parent type id of typeID (pid), 0 for a root type
	// or a missing type.
	TypeParent(ctx context.Context, typeID int64) (int64, error)

	// ——— skip settings ———

	// SkipSetting returns the user's skip setting for a vod, or nil.
	SkipSetting(ctx context.Context, userID, vodID int64) (*SkipSetting, error)
	// UpsertSkipSetting inserts or updates the (user_id, vod_id) skip setting.
	UpsertSkipSetting(ctx context.Context, s *SkipSetting) error
}
