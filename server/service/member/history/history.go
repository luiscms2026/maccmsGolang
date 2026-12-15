// Package history implements the D08 「播放记录合并保序与去重」 slice of the
// member center play-history page (/user/plays, issue #1640): the pure,
// read-side per-title merge of v11 PlayHistoryMerge
// (app/common/service/user/PlayHistoryMerge.php).
//
// user_record has the unique key uk_user_obj [user_id,mid,type,rid,sid,nid], so
// watching one episode writes one row; laying those rows out flat would show N
// identical titles for one show. This package groups the per-episode rows by
// `mid:rid` into one row per title and keeps only the newest episode as the
// display row — without ever touching the write path (v11 upsert() and
// saveLegacyVodProgress() still write one row per episode).
//
// Three hard invariants, transcribed from v11 PlayHistoryMerge:
//
//  1. Merge before pagination: per_page cuts on groups, not rows, so one
//     show's many episodes cannot crowd out other shows.
//  2. Newest episode wins: the caller feeds rows already ordered by
//     created_at DESC, id DESC (v11 UserRecordService::listPlayMerged), so the
//     first appearance of a title is its newest episode, and group order is
//     that first-appearance (newest) order.
//  3. No write-path changes: the unique key stays per-episode; merging is a
//     read-side view only.
//
// Merge and Paginate are pure and deterministic — no database, cache, network
// or logging. The DB fetch (ordered rows + MaxRows truncation) is the
// integrator's job and out of scope (待联调).
package history

import (
	"log"
	"strconv"
	"strings"
)

// MaxRows is the per-account row cap for one merge pass
// (v11 PlayHistoryMerge::MAX_ROWS). When the ordered fetch returns more than
// this many rows the merge only covers the most recent batch and older titles
// are omitted (see WarnIfTruncated).
const MaxRows = 3000

// Row is one user_record playback row (type=4) as loaded from storage. The
// caller must provide rows already ordered by created_at DESC, id DESC, exactly
// as v11 listPlayMerged does; Merge relies on that order for "newest episode
// wins" and group ordering and does not re-sort.
type Row struct {
	// ID is user_record.id (bigint). Rows with ID <= 0 are merged for display
	// but contribute nothing to the group's deletable ids.
	ID int64
	// Mid is user_record.mid; Rid is user_record.rid. Rows with Mid <= 0 or
	// Rid <= 0 are dropped (v11 group() skips them).
	Mid int
	// Type is user_record.type (4 for play history in this slice).
	Type int
	Rid  int
	// Sid/Nid are the source-line and episode/chapter numbers. Nid > 0 counts
	// toward EpisodeWatched.
	Sid int
	Nid int
	// Position/Duration carry the play progress of the newest episode for the
	// downstream formatter (v11 format()); they are not read by Merge itself.
	Position int
	Duration int
	// CreatedAt is the stored 'Y-m-d H:i:s' timestamp, passed through verbatim.
	CreatedAt string
}

// Group is one per-title (mid:rid) group produced by Merge.
type Group struct {
	// Key is the "mid:rid" group key, matching v11 PlayHistoryMerge::group.
	Key string
	// Latest is the display row: the title's newest episode (first appearance
	// in the pre-sorted input).
	Latest Row
	// IDs are every positive user_record.id in the group, in input order
	// (newest first). They power the one-shot delete of a whole title.
	IDs []int64
	// EpisodeWatched is the count of distinct positive Nid values seen across
	// the group (v11 count($group['nids'])). It never exceeds len(IDs).
	EpisodeWatched int
}

// Item is one page entry: the title's newest episode row plus the per-title
// derived fields, mirroring v11 PlayHistoryMerge::paginate output.
type Item struct {
	// Latest is the same display row as Group.Latest.
	Latest Row
	// EpisodeWatched is copied from Group.EpisodeWatched.
	EpisodeWatched int
	// GroupIDs is copied from Group.IDs (v11 group_ids).
	GroupIDs []int64
}

// Page is the paginated group result (v11 PlayHistoryMerge::paginate). Total is
// the number of groups (= list rows), not the number of user_record rows.
type Page struct {
	Items   []Item
	Total   int
	Page    int
	PerPage int
}

// Merge groups playback rows by mid:rid, preserving first-appearance order
// (= newest title first, because the input is pre-sorted), dropping dirty rows
// (mid <= 0 or rid <= 0), and de-duplicating the positive Nid values into
// EpisodeWatched. It is the Go equivalent of v11 PlayHistoryMerge::group and is
// pure: it neither reads nor writes storage.
func Merge(rows []Row) []Group {
	groups := make([]Group, 0)
	index := make(map[string]int)
	nidSeen := make([]map[int]struct{}, 0)

	for _, row := range rows {
		if row.Mid <= 0 || row.Rid <= 0 {
			continue
		}
		key := strconv.Itoa(row.Mid) + ":" + strconv.Itoa(row.Rid)
		gi, ok := index[key]
		if !ok {
			gi = len(groups)
			index[key] = gi
			groups = append(groups, Group{Key: key, Latest: row})
			nidSeen = append(nidSeen, make(map[int]struct{}))
		}
		g := &groups[gi]
		if row.ID > 0 {
			g.IDs = append(g.IDs, row.ID)
		}
		if row.Nid > 0 {
			if _, seen := nidSeen[gi][row.Nid]; !seen {
				nidSeen[gi][row.Nid] = struct{}{}
				g.EpisodeWatched++
			}
		}
	}

	return groups
}

// Paginate slices groups by page/perPage, mirroring v11
// PlayHistoryMerge::paginate. page and perPage are clamped to at least 1; Total
// is the group count; an out-of-range page yields an empty (non-nil) Items.
func Paginate(groups []Group, page, perPage int) Page {
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 1
	}

	total := len(groups)
	out := Page{Items: []Item{}, Total: total, Page: page, PerPage: perPage}

	offset := (page - 1) * perPage
	if offset >= total {
		return out
	}
	end := offset + perPage
	if end > total {
		end = total
	}

	for _, g := range groups[offset:end] {
		out.Items = append(out.Items, Item{
			Latest:         g.Latest,
			EpisodeWatched: g.EpisodeWatched,
			GroupIDs:       g.IDs,
		})
	}
	return out
}

// GroupIDs renders a group's ids as a comma-separated string (v11
// PlayHistoryMerge::groupIds), used for the template's data-ulog-ids attribute
// so a single delete removes the whole title at once.
func GroupIDs(g Group) string {
	parts := make([]string, len(g.IDs))
	for i, id := range g.IDs {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return strings.Join(parts, ",")
}

// WarnIfTruncated reports whether a merge fetch of rowCount rows exceeded
// MaxRows (v11 PlayHistoryMerge::warnIfTruncated). When truncated it logs a
// warning through the standard logger and returns true; the caller still slices
// its fetch down to MaxRows before calling Merge, so this only surfaces the
// condition for operators.
func WarnIfTruncated(userID uint32, rowCount int) bool {
	if rowCount <= MaxRows {
		return false
	}
	log.Printf("history: play-history merge truncated for user_id=%d (max_rows=%d); older titles omitted", userID, MaxRows)
	return true
}
