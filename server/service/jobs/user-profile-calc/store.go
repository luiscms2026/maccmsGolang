package userprofilecalc

import (
	"context"
	"sort"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/profile"
)

// windowStats is one member's window aggregation, the storage-side twin of
// v11 fetchWindowStats' per-user result: the type=4 records (with each
// content's type_id already resolved for mid 1/2), the distinct watched vods'
// ordered tag names, and the watch count.
//
// The zero value is meaningful: nil records/vodTags and watchCnt 0 describe a
// member with no window plays, which buildProfile maps to nil preferences and
// zero counters.
type windowStats struct {
	records  []profile.Record
	vodTags  map[int][]string
	watchCnt int
}

// windowRecord is a user_record.type=4 window row as far as this slice needs
// it (v11 fetchWindowStats SELECT user_id, mid, rid, position, duration
// ORDER BY id ASC).
type windowRecord struct {
	UserID   uint32 `gorm:"column:user_id"`
	Mid      int    `gorm:"column:mid"`
	Rid      uint32 `gorm:"column:rid"`
	Position int    `gorm:"column:position"`
	Duration int    `gorm:"column:duration"`
}

// userIDPage returns one keyset page of `user.id` ascending (v11
// where('id', '>', lastId)->order('id')->limit(CHUNK_SIZE)). The empty page
// terminates the pass.
func (s *Service) userIDPage(ctx context.Context, lastID uint32, limit int) ([]uint32, error) {
	var raw []int64
	if err := s.db.WithContext(ctx).
		Raw(`SELECT id FROM user WHERE id > ? ORDER BY id ASC LIMIT ?`, lastID, limit).
		Scan(&raw).Error; err != nil {
		return nil, err
	}
	ids := make([]uint32, len(raw))
	for i, v := range raw {
		ids[i] = uint32(v)
	}
	return ids, nil
}

// lastActiveByUser returns each user's last activity: the maximum
// user_record.created_at across ALL of the user's records (no window or type
// restriction — v11 fetchLastActiveAt). Users without any record are absent.
func (s *Service) lastActiveByUser(ctx context.Context, ids []uint32) (map[uint32]string, error) {
	var rows []struct {
		UserID     uint32  `gorm:"column:user_id"`
		LastActive *string `gorm:"column:last_active"`
	}
	if err := s.db.WithContext(ctx).
		Raw(`SELECT user_id, MAX(created_at) AS last_active FROM user_record WHERE user_id IN ? GROUP BY user_id`, ids).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[uint32]string, len(rows))
	for _, r := range rows {
		if r.LastActive != nil {
			out[r.UserID] = *r.LastActive
		}
	}
	return out, nil
}

// windowStatsByUser reads the window type=4 records for the page, resolves
// each record's content type_id (mid 1/2 only), fetches the distinct watched
// vods' ordered tags once for the whole page, and groups the result per user —
// the batch-read/group-in-memory shape of v11 fetchWindowStats (no per-member
// query).
func (s *Service) windowStatsByUser(ctx context.Context, ids []uint32, windowStart string) (map[uint32]windowStats, error) {
	var rows []windowRecord
	if err := s.db.WithContext(ctx).
		Raw(`SELECT user_id, mid, rid, position, duration
		     FROM user_record
		     WHERE user_id IN ? AND type = ? AND created_at >= ?
		     ORDER BY id ASC`, ids, typePlay, windowStart).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return map[uint32]windowStats{}, nil
	}

	typeIDs, err := s.contentTypeIDs(ctx, rows)
	if err != nil {
		return nil, err
	}
	tagsByVod, err := s.vodTags(ctx, distinctVodRids(typeIDs))
	if err != nil {
		return nil, err
	}

	result := make(map[uint32]windowStats, len(rows))
	for _, r := range rows {
		st := result[r.UserID]

		typeID := 0
		if byRid, ok := typeIDs[r.Mid]; ok {
			typeID = byRid[r.Rid]
		}
		st.records = append(st.records, profile.Record{TypeID: typeID, Position: r.Position, Duration: r.Duration})
		st.watchCnt++

		// v11: a mid=1 record whose vod row exists contributes that vod's
		// tags (deduplicated by rid), regardless of whether type_id resolved.
		if r.Mid == midVod {
			if _, exists := typeIDs[midVod][r.Rid]; exists {
				if st.vodTags == nil {
					st.vodTags = make(map[int][]string)
				}
				st.vodTags[int(r.Rid)] = tagsByVod[int(r.Rid)]
			}
		}
		result[r.UserID] = st
	}
	return result, nil
}

// contentTypeIDs resolves, for every distinct mid-1 (vod) and mid-2 (art) rid
// across the page, the content's type_id — one batch query per table (v11
// fetchWindowStats' ridsByMid → whereIn). The returned map is indexed
// [mid][rid]; only rids with a matching content row appear, so presence is the
// v11 `isset($typeIdByMidRid[$mid][$rid])` check.
func (s *Service) contentTypeIDs(ctx context.Context, records []windowRecord) (map[int]map[uint32]int, error) {
	ridsByMid := make(map[int]map[uint32]struct{})
	for _, r := range records {
		if r.Mid != midVod && r.Mid != midArt {
			continue
		}
		if ridsByMid[r.Mid] == nil {
			ridsByMid[r.Mid] = make(map[uint32]struct{})
		}
		ridsByMid[r.Mid][r.Rid] = struct{}{}
	}

	out := make(map[int]map[uint32]int, len(ridsByMid))
	for mid, ridSet := range ridsByMid {
		ids := make([]uint32, 0, len(ridSet))
		for rid := range ridSet {
			ids = append(ids, rid)
		}
		// Table name comes from the fixed MID_CONTENT_TABLE map (mid → vod/art),
		// never from request data.
		table := "vod"
		if mid == midArt {
			table = "art"
		}
		var rows []struct {
			ID     uint32 `gorm:"column:id"`
			TypeID int    `gorm:"column:type_id"`
		}
		if err := s.db.WithContext(ctx).
			Raw("SELECT id, type_id FROM "+table+" WHERE id IN ?", ids).
			Scan(&rows).Error; err != nil {
			return nil, err
		}
		m := make(map[uint32]int, len(rows))
		for _, row := range rows {
			m[row.ID] = row.TypeID
		}
		out[mid] = m
	}
	return out, nil
}

// distinctVodRids returns the distinct mid-1 rids that resolved to a real vod
// row, sorted ascending (v11 array_keys($typeIdByMidRid[MID_VOD]) fed to
// fetchVodTags). The order only matters for deterministic SQL logging.
func distinctVodRids(typeIDs map[int]map[uint32]int) []uint32 {
	m := typeIDs[midVod]
	if len(m) == 0 {
		return nil
	}
	out := make([]uint32, 0, len(m))
	for rid := range m {
		out = append(out, rid)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// vodTags returns, for each vod id, its ordered tag names (trimmed, empty
// names dropped) — v11 fetchVodTags' content_tag ⋈ tag join ordered by
// (rid, sort, tag_id). Vods without tags are absent; callers map them to an
// empty slice.
func (s *Service) vodTags(ctx context.Context, vodIDs []uint32) (map[int][]string, error) {
	if len(vodIDs) == 0 {
		return map[int][]string{}, nil
	}
	var rows []struct {
		Rid  uint32 `gorm:"column:rid"`
		Name string `gorm:"column:name"`
	}
	if err := s.db.WithContext(ctx).
		Raw(`SELECT ct.rid AS rid, t.name AS name
		     FROM content_tag ct
		     JOIN tag t ON t.id = ct.tag_id
		     WHERE ct.mid = ? AND ct.rid IN ?
		     ORDER BY ct.rid ASC, ct.sort ASC, ct.tag_id ASC`, midVod, vodIDs).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[int][]string)
	for _, r := range rows {
		name := strings.TrimSpace(r.Name)
		if name != "" {
			out[int(r.Rid)] = append(out[int(r.Rid)], name)
		}
	}
	return out, nil
}

// payByUser sums each user's paid (status=1) payment_order.price within the
// window and returns the fixed two-decimal string per user (v11 fetchPayAmounts
// '0.00' default for users with none). The sum is exact integer cents (via
// trade/quote) — no float participates, per the A04/B exact-decimal rule. v11
// uses SQL SUM + (float) round; the per-row exact sum here is equivalent and
// portable across MySQL/SQLite.
func (s *Service) payByUser(ctx context.Context, ids []uint32, windowStart string) (map[uint32]string, error) {
	var rows []struct {
		UserID uint32 `gorm:"column:user_id"`
		Price  string `gorm:"column:price"`
	}
	if err := s.db.WithContext(ctx).
		Raw(`SELECT user_id, price FROM payment_order
		     WHERE user_id IN ? AND status = ? AND created_at >= ?`, ids, 1, windowStart).
		Scan(&rows).Error; err != nil {
		return nil, err
	}

	prices := make(map[uint32][]string)
	for _, r := range rows {
		prices[r.UserID] = append(prices[r.UserID], r.Price)
	}
	out := make(map[uint32]string, len(prices))
	for uid, ps := range prices {
		total, err := sumPrices(ps)
		if err != nil {
			return nil, err
		}
		out[uid] = total
	}
	return out, nil
}

// upsertProfile writes one member's user_profile row, mirroring v11
// upsertProfile: UPDATE when the row exists (created_at untouched), INSERT
// with created_at otherwise. A second run is idempotent (one row per user_id).
func (s *Service) upsertProfile(ctx context.Context, userID uint32, p profileValues) error {
	var n int64
	if err := s.db.WithContext(ctx).
		Raw(`SELECT COUNT(*) FROM user_profile WHERE user_id = ?`, userID).
		Row().Scan(&n); err != nil {
		return err
	}

	if n > 0 {
		return s.db.WithContext(ctx).Exec(
			`UPDATE user_profile SET
				prefer_types = ?, prefer_tags = ?,
				avg_completion_rate = ?, watch_cnt_window = ?,
				pay_amount_window = ?, activity_level = ?,
				last_active_at = ?, calc_date = ?, updated_at = ?
			 WHERE user_id = ?`,
			p.preferTypes, p.preferTags, p.avgCompletion, p.watchCnt,
			p.payAmount, p.activity, p.lastActive, p.calcDate, p.now, userID,
		).Error
	}
	return s.db.WithContext(ctx).Exec(
		`INSERT INTO user_profile
			(user_id, prefer_types, prefer_tags, avg_completion_rate,
			 watch_cnt_window, pay_amount_window, activity_level,
			 last_active_at, calc_date, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		userID, p.preferTypes, p.preferTags, p.avgCompletion, p.watchCnt,
		p.payAmount, p.activity, p.lastActive, p.calcDate, p.now, p.now,
	).Error
}
