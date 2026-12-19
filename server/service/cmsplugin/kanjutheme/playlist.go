package kanjutheme

import (
	"context"
	"errors"
	"strings"
	"time"
)

// PlaylistService is the D07 kanjutheme member-playlist slice (v11
// PlaylistService). It owns ownership isolation (会员数据隔离), the system
// favorites playlist, item/favorite/share-code rules and the unique-key
// semantics; persistence is behind Store.
type PlaylistService struct {
	store Store
	now   func() time.Time
}

// NewPlaylist builds a PlaylistService on store.
func NewPlaylist(store Store) *PlaylistService {
	return &PlaylistService{store: store, now: time.Now}
}

// PlaylistView is the wire shape of a playlist (v11 formatPlaylist). ShareCode
// is only populated on the owner view; SystemKey is null for self-built lists.
type PlaylistView struct {
	ID          int64   `json:"id"`
	UserID      int64   `json:"user_id"`
	Title       string  `json:"title"`
	Summary     string  `json:"summary"`
	Cover       string  `json:"cover"`
	Kind        string  `json:"kind"`
	IsSystem    bool    `json:"is_system"`
	SystemKey   *string `json:"system_key"`
	Visibility  int8    `json:"visibility"`
	ShareCode   *string `json:"share_code"`
	FavCount    int64   `json:"fav_count"`
	ItemCount   int     `json:"item_count"`
	ContainsVod bool    `json:"contains_vod,omitempty"`
	CreatedAt   string  `json:"created_at"`
	UpdatedAt   string  `json:"updated_at"`
}

// ItemView is the wire shape of a playlist item with its enriched vod (v11
// formatItem + listItems).
type ItemView struct {
	ID         int64    `json:"id"`
	PlaylistID int64    `json:"playlist_id"`
	VodID      int64    `json:"vod_id"`
	Sort       int      `json:"sort"`
	CreatedAt  string   `json:"created_at"`
	Vod        *VodView `json:"vod"`
}

// PlaylistDetail is the full playlist view (v11 detail / byCode).
type PlaylistDetail struct {
	PlaylistView
	Items   []ItemView `json:"items"`
	IsSaved bool       `json:"is_saved"`
}

// FavoriteResult is the outcome of favorite/unfavorite.
type FavoriteResult struct {
	PlaylistID int64 `json:"playlist_id"`
	Saved      bool  `json:"saved"`
}

// normalizeKind maps the API kind to movies|midnight (v11 create/listMine
// normalization).
func normalizeKind(kind string) string {
	if kind == PlaylistKindMidnight {
		return PlaylistKindMidnight
	}
	return PlaylistKindMovies
}

// ensureSystemFav returns the user's system favorites playlist, creating it on
// first use (UK (user_id, system_key="fav")). It is the only system playlist a
// user ever has.
func (s *PlaylistService) ensureSystemFav(ctx context.Context, userID int64) (*Playlist, error) {
	existing, err := s.store.SystemPlaylist(ctx, userID)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return existing, nil
	}
	now := s.now().UTC()
	sysKey := SystemKeyFav
	p := &Playlist{
		UserID:     userID,
		Title:      "我的收藏",
		Kind:       PlaylistKindMovies,
		IsSystem:   true,
		SystemKey:  &sysKey,
		Visibility: 0,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	if err := s.store.CreatePlaylist(ctx, p); err != nil {
		if errors.Is(err, ErrDuplicateKey) {
			// Concurrent ensure raced: another goroutine created the system
			// playlist first. Re-read and return the existing row (UK
			// (user_id, system_key) holds).
			existing, rerr := s.store.SystemPlaylist(ctx, userID)
			if rerr != nil {
				return nil, rerr
			}
			if existing != nil {
				return existing, nil
			}
		}
		return nil, err
	}
	return p, nil
}

// ListMine returns the user's playlists of the kind (ensuring the system fav),
// marking contains_vod when vodID > 0 is already in a playlist (v11 listMine).
func (s *PlaylistService) ListMine(ctx context.Context, userID int64, kind string, vodID int64) ([]PlaylistView, error) {
	kind = normalizeKind(kind)
	if _, err := s.ensureSystemFav(ctx, userID); err != nil {
		return nil, err
	}
	rows, err := s.store.ListMinePlaylists(ctx, userID, kind)
	if err != nil {
		return nil, err
	}

	joined := make(map[int64]bool)
	if vodID > 0 {
		for _, p := range rows {
			it, err := s.store.FindPlaylistItem(ctx, p.ID, vodID)
			if err != nil {
				return nil, err
			}
			if it != nil {
				joined[p.ID] = true
			}
		}
	}

	out := make([]PlaylistView, 0, len(rows))
	for _, p := range rows {
		v, err := s.formatPlaylist(ctx, p, true)
		if err != nil {
			return nil, err
		}
		v.ContainsVod = joined[p.ID]
		out = append(out, v)
	}
	return out, nil
}

// Explore returns public playlists ordered by sort ("new"|"hot"), paginated.
func (s *PlaylistService) Explore(ctx context.Context, sort string, page, perPage int) ([]PlaylistView, int64, error) {
	if sort != "new" {
		sort = "hot"
	}
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	if perPage > 50 {
		perPage = 50
	}
	rows, total, err := s.store.ListPublicPlaylists(ctx, sort, page, perPage)
	if err != nil {
		return nil, 0, err
	}
	out := make([]PlaylistView, 0, len(rows))
	for _, p := range rows {
		v, err := s.formatPlaylist(ctx, p, false)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, v)
	}
	return out, total, nil
}

// Detail returns a playlist by id, enforcing readability (public, or owned by
// the viewer). A private playlist of another user is 403; a missing id is 404.
func (s *PlaylistService) Detail(ctx context.Context, id int64, viewerUserID *int64) (*PlaylistDetail, error) {
	row, err := s.findPlaylistOrFail(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := s.assertReadable(row, viewerUserID); err != nil {
		return nil, err
	}
	return s.buildDetail(ctx, row, viewerUserID, true)
}

// ByCode opens a playlist by share code (case-insensitive). Unknown code → 404;
// unreadable → 403. The owner view reveals the share_code. Unlike detail, v11
// byCode does NOT return is_saved.
func (s *PlaylistService) ByCode(ctx context.Context, code string, viewerUserID *int64) (*PlaylistDetail, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	if code == "" {
		return nil, ErrShareNotFound
	}
	row, err := s.store.PlaylistByShareCode(ctx, code)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ErrShareNotFound
	}
	if err := s.assertReadable(row, viewerUserID); err != nil {
		return nil, err
	}
	return s.buildDetail(ctx, row, viewerUserID, false)
}

func (s *PlaylistService) buildDetail(ctx context.Context, row *Playlist, viewerUserID *int64, withSaved bool) (*PlaylistDetail, error) {
	isOwner := viewerUserID != nil && *viewerUserID == row.UserID
	v, err := s.formatPlaylist(ctx, *row, isOwner)
	if err != nil {
		return nil, err
	}
	items, err := s.listItems(ctx, row.ID)
	if err != nil {
		return nil, err
	}
	isSaved := false
	if withSaved && viewerUserID != nil {
		isSaved, err = s.IsFavorited(ctx, *viewerUserID, row.ID)
		if err != nil {
			return nil, err
		}
	}
	return &PlaylistDetail{PlaylistView: v, Items: items, IsSaved: isSaved}, nil
}

// ListFavorited returns the user's favorited public, non-system playlists of
// the kind (v11 listFavorited). When the favorite table is absent it degrades
// to an empty list rather than erroring (v11 favoriteTableReady).
func (s *PlaylistService) ListFavorited(ctx context.Context, userID int64, kind string) ([]PlaylistView, error) {
	kind = normalizeKind(kind)
	rows, err := s.store.ListFavorited(ctx, userID, kind)
	if err != nil {
		return nil, err
	}
	out := make([]PlaylistView, 0, len(rows))
	for _, p := range rows {
		v, err := s.formatPlaylist(ctx, p, false)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// IsFavorited reports whether the user favorited the playlist.
func (s *PlaylistService) IsFavorited(ctx context.Context, userID, playlistID int64) (bool, error) {
	if userID < 1 || playlistID < 1 {
		return false, nil
	}
	return s.store.IsFavorited(ctx, userID, playlistID)
}

// Favorite saves another user's public, non-system playlist and increments its
// fav_count atomically. Saving one's own playlist is 422; an unreadable or
// system playlist is 403; a missing playlist is 404. A duplicate favorite is
// idempotent (saved=true, no double count).
func (s *PlaylistService) Favorite(ctx context.Context, userID, playlistID int64) (FavoriteResult, error) {
	row, err := s.findPlaylistOrFail(ctx, playlistID)
	if err != nil {
		return FavoriteResult{}, err
	}
	if row.IsSystem {
		return FavoriteResult{}, ErrPlaylistForbidden
	}
	if err := s.assertReadable(row, &userID); err != nil {
		return FavoriteResult{}, err
	}
	if row.UserID == userID {
		return FavoriteResult{}, ErrValidationFailed
	}
	if err := s.store.FavoritePlaylist(ctx, userID, playlistID, s.now().UTC()); err != nil {
		return FavoriteResult{}, err
	}
	return FavoriteResult{PlaylistID: playlistID, Saved: true}, nil
}

// Unfavorite removes a favorite and decrements fav_count only when a row was
// actually removed (idempotent).
func (s *PlaylistService) Unfavorite(ctx context.Context, userID, playlistID int64) (FavoriteResult, error) {
	if err := s.store.UnfavoritePlaylist(ctx, userID, playlistID, s.now().UTC()); err != nil {
		return FavoriteResult{}, err
	}
	return FavoriteResult{PlaylistID: playlistID, Saved: false}, nil
}

// Create builds a playlist for the user (title required, trimmed to 80 chars;
// summary to 200; visibility 0/1; kind movies|midnight).
func (s *PlaylistService) Create(ctx context.Context, userID int64, title, summary string, visibility int8, kind string) (PlaylistView, error) {
	title = trimTo(title, 80)
	if title == "" {
		return PlaylistView{}, ErrValidationFailed
	}
	summary = trimTo(summary, 200)
	vis := int8(0)
	if visibility == 1 {
		vis = 1
	}
	now := s.now().UTC()
	p := &Playlist{
		UserID:     userID,
		Title:      title,
		Summary:    summary,
		Kind:       normalizeKind(kind),
		IsSystem:   false,
		Visibility: vis,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	if err := s.store.CreatePlaylist(ctx, p); err != nil {
		return PlaylistView{}, err
	}
	return s.formatPlaylist(ctx, *p, true)
}

// Update applies a sparse patch to an owned playlist. A blank title is 422; a
// non-owner is 403; a missing id is 404; the system playlist's visibility is
// forced back to private.
func (s *PlaylistService) Update(ctx context.Context, userID, id int64, patch PlaylistPatch) (PlaylistView, error) {
	row, err := s.findOwnedOrFail(ctx, id, userID)
	if err != nil {
		return PlaylistView{}, err
	}
	data := PlaylistPatch{}
	if patch.Title != nil {
		t := trimTo(*patch.Title, 80)
		if t == "" {
			return PlaylistView{}, ErrValidationFailed
		}
		data.Title = &t
	}
	if patch.Summary != nil {
		v := trimTo(*patch.Summary, 200)
		data.Summary = &v
	}
	if patch.Cover != nil {
		c := strings.TrimSpace(*patch.Cover)
		if len([]rune(c)) > 500 || !validCoverURL(c) {
			return PlaylistView{}, ErrValidationFailed
		}
		data.Cover = &c
	}
	if patch.Visibility != nil {
		v := *patch.Visibility
		if v == 1 {
			v = 1
		} else {
			v = 0
		}
		if row.IsSystem {
			v = 0
		}
		data.Visibility = &v
	}
	fresh, err := s.store.UpdatePlaylist(ctx, id, data)
	if err != nil {
		return PlaylistView{}, err
	}
	if fresh == nil {
		return PlaylistView{}, ErrPlaylistNotFound
	}
	return s.formatPlaylist(ctx, *fresh, true)
}

// Delete removes an owned, non-system playlist (cascading items + favorites).
// The system playlist is undeletable (422); a non-owner is 403; a missing id is
// 404.
func (s *PlaylistService) Delete(ctx context.Context, userID, id int64) error {
	row, err := s.findOwnedOrFail(ctx, id, userID)
	if err != nil {
		return err
	}
	if row.IsSystem {
		return ErrPlaylistSystemUndeletable
	}
	return s.store.DeletePlaylist(ctx, id)
}

// AddItem adds a visible vod to an owned playlist (idempotent on the
// (playlist_id, vod_id) UK). A non-owner is 403; a missing playlist 404; a
// missing/off-shelf vod 422.
func (s *PlaylistService) AddItem(ctx context.Context, userID, playlistID, vodID int64) (*ItemView, error) {
	if _, err := s.findOwnedOrFail(ctx, playlistID, userID); err != nil {
		return nil, err
	}
	visible, err := s.store.VodVisible(ctx, vodID)
	if err != nil {
		return nil, err
	}
	if !visible {
		return nil, ErrVodNotFound
	}
	existing, err := s.store.FindPlaylistItem(ctx, playlistID, vodID)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return s.itemView(ctx, existing)
	}
	now := s.now().UTC()
	item := &PlaylistItem{PlaylistID: playlistID, VodID: vodID, CreatedAt: now}
	if err := s.store.InsertPlaylistItem(ctx, item); err != nil {
		return nil, err
	}
	return s.itemView(ctx, item)
}

// RemoveItem removes an item from an owned playlist (idempotent).
func (s *PlaylistService) RemoveItem(ctx context.Context, userID, playlistID, vodID int64) error {
	if _, err := s.findOwnedOrFail(ctx, playlistID, userID); err != nil {
		return err
	}
	return s.store.DeletePlaylistItem(ctx, playlistID, vodID)
}

// Share returns (or lazily generates) an owned playlist's share code. The owner
// view carries the code; the UK share_code guarantees uniqueness (16 attempts,
// then internal_error).
func (s *PlaylistService) Share(ctx context.Context, userID, id int64) (PlaylistView, error) {
	row, err := s.findOwnedOrFail(ctx, id, userID)
	if err != nil {
		return PlaylistView{}, err
	}
	if row.ShareCode != nil && *row.ShareCode != "" {
		return s.formatPlaylist(ctx, *row, true)
	}
	if _, err := s.generateShareCode(ctx, id); err != nil {
		return PlaylistView{}, err
	}
	row, err = s.findOwnedOrFail(ctx, id, userID)
	if err != nil {
		return PlaylistView{}, err
	}
	return s.formatPlaylist(ctx, *row, true)
}

// generateShareCode produces a unique 8-char share code and writes it via the
// store's share_code UK (v11 generateShareCode, 16 attempts). The UK write is
// the authoritative uniqueness check: a concurrent duplicate write returns
// ErrDuplicateKey and is retried with a fresh code.
func (s *PlaylistService) generateShareCode(ctx context.Context, id int64) (string, error) {
	for attempt := 0; attempt < 16; attempt++ {
		code, err := randomShareCode()
		if err != nil {
			return "", err
		}
		if err := s.store.SetShareCode(ctx, id, code); err != nil {
			if errors.Is(err, ErrDuplicateKey) {
				continue
			}
			return "", err
		}
		return code, nil
	}
	return "", ErrInternalError
}

// ——— formatting & guards ———

// formatPlaylist renders a playlist row into its wire shape. share_code is only
// revealed to the owner (v11 formatPlaylist ownerView).
func (s *PlaylistService) formatPlaylist(ctx context.Context, p Playlist, ownerView bool) (PlaylistView, error) {
	itemCount, err := s.store.PlaylistItemCount(ctx, p.ID)
	if err != nil {
		return PlaylistView{}, err
	}
	var share *string
	if ownerView && p.ShareCode != nil && *p.ShareCode != "" {
		v := *p.ShareCode
		share = &v
	}
	var sysKey *string
	if p.SystemKey != nil && *p.SystemKey != "" {
		v := *p.SystemKey
		sysKey = &v
	}
	return PlaylistView{
		ID:         p.ID,
		UserID:     p.UserID,
		Title:      p.Title,
		Summary:    p.Summary,
		Cover:      p.Cover,
		Kind:       p.Kind,
		IsSystem:   p.IsSystem,
		SystemKey:  sysKey,
		Visibility: p.Visibility,
		ShareCode:  share,
		FavCount:   p.FavCount,
		ItemCount:  itemCount,
		CreatedAt:  formatTime(p.CreatedAt),
		UpdatedAt:  formatTime(p.UpdatedAt),
	}, nil
}

// listItems returns a playlist's items enriched with their visible vods (v11
// listItems). A vod that is no longer visible (off-shelf/recycled) is returned
// with vod=null.
func (s *PlaylistService) listItems(ctx context.Context, playlistID int64) ([]ItemView, error) {
	rows, err := s.store.PlaylistItems(ctx, playlistID)
	if err != nil {
		return nil, err
	}
	out := make([]ItemView, 0, len(rows))
	for _, it := range rows {
		v := ItemView{
			ID:         it.ID,
			PlaylistID: it.PlaylistID,
			VodID:      it.VodID,
			Sort:       it.Sort,
			CreatedAt:  formatTime(it.CreatedAt),
		}
		vod, err := s.store.VodByID(ctx, it.VodID)
		if err != nil {
			return nil, err
		}
		if vod != nil && vod.Status == 1 && !vod.Recycled {
			vv := toVodView(*vod)
			v.Vod = &vv
		}
		out = append(out, v)
	}
	return out, nil
}

// itemView renders one item with its enriched vod (addItem return).
func (s *PlaylistService) itemView(ctx context.Context, item *PlaylistItem) (*ItemView, error) {
	v := &ItemView{
		ID:         item.ID,
		PlaylistID: item.PlaylistID,
		VodID:      item.VodID,
		Sort:       item.Sort,
		CreatedAt:  formatTime(item.CreatedAt),
	}
	vod, err := s.store.VodByID(ctx, item.VodID)
	if err != nil {
		return nil, err
	}
	if vod != nil && vod.Status == 1 && !vod.Recycled {
		vv := toVodView(*vod)
		v.Vod = &vv
	}
	return v, nil
}

func (s *PlaylistService) findPlaylistOrFail(ctx context.Context, id int64) (*Playlist, error) {
	row, err := s.store.PlaylistByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ErrPlaylistNotFound
	}
	return row, nil
}

func (s *PlaylistService) findOwnedOrFail(ctx context.Context, id, userID int64) (*Playlist, error) {
	row, err := s.findPlaylistOrFail(ctx, id)
	if err != nil {
		return nil, err
	}
	if row.UserID != userID {
		return nil, ErrPlaylistForbidden
	}
	return row, nil
}

func (s *PlaylistService) assertReadable(row *Playlist, viewerUserID *int64) error {
	if row.Visibility == 1 {
		return nil
	}
	if viewerUserID != nil && row.UserID == *viewerUserID {
		return nil
	}
	return ErrPlaylistForbidden
}

// trimTo trims and truncates s to max runes (v11 mb_substr semantics on runes).
func trimTo(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) > maxRunes {
		r = r[:maxRunes]
	}
	return string(r)
}

// validCoverURL implements v11 ConfigService::URL_OR_EMPTY
// (`/^($|https?:\/\/\S+$|\/(?!\/|\\\\)\S+$|[A-Za-z0-9][A-Za-z0-9._\/-]*)$/D`):
// empty, an absolute http(s) URL with a non-empty host and no whitespace, a
// site-root-relative path (leading "/" that is not "//" or "/\"), or a plain
// relative path starting with an alphanumeric and containing only
// [A-Za-z0-9._/-]. It rejects javascript:/data:/protocol-relative "//" URLs,
// "https://" with an empty host and URLs containing whitespace.
func validCoverURL(s string) bool {
	if s == "" {
		return true
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "https://") {
		rest := s[8:]
		return rest != "" && !containsWhitespace(rest)
	}
	if strings.HasPrefix(lower, "http://") {
		rest := s[7:]
		return rest != "" && !containsWhitespace(rest)
	}
	if strings.HasPrefix(s, "/") {
		if len(s) >= 2 && (s[1] == '/' || s[1] == '\\') {
			return false
		}
		return !containsWhitespace(s)
	}
	if !isAlnum(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !(isAlnum(c) || c == '.' || c == '_' || c == '/' || c == '-') {
			return false
		}
	}
	return true
}

// containsWhitespace reports whether s contains an ASCII whitespace byte
// (the PCRE \S negation used by URL_OR_EMPTY).
func containsWhitespace(s string) bool {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ' ', '\t', '\n', '\r', '\v', '\f':
			return true
		}
	}
	return false
}

// isAlnum reports whether c is an ASCII letter or digit.
func isAlnum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}
