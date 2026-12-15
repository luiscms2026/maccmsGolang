package comment

import "sort"

// AssembleThread builds the 楼中楼 public list structure: it attaches the
// batch-fetched replies to their top-level parents, preserving the top-level
// order the caller already has (v11: created_at DESC, id DESC) and sorting
// each parent's replies by created_at ASC then id ASC (v11 reply order).
// Replies whose parent is not among tops are dropped; this cannot happen when
// the adapter queries replies by `pid IN (top ids)`, but keeps the function
// total.
//
// It is pure and does not filter by status: the caller (Service.List) supplies
// only approved top-level rows and the adapter is expected to return only
// approved replies, so visibility stays a persistence concern while hierarchy
// stays a service concern. Reply items never carry a Replies field.
func AssembleThread(tops []Comment, replies []Comment) []CommentItem {
	byParent := make(map[int64][]Comment, len(tops))
	for _, r := range replies {
		byParent[r.PID] = append(byParent[r.PID], r)
	}
	for pid := range byParent {
		sort.SliceStable(byParent[pid], func(i, j int) bool {
			a, b := byParent[pid][i], byParent[pid][j]
			if !a.CreatedAt.Equal(b.CreatedAt) {
				return a.CreatedAt.Before(b.CreatedAt)
			}
			return a.ID < b.ID
		})
	}

	items := make([]CommentItem, 0, len(tops))
	for _, top := range tops {
		item := toItem(top)
		item.Replies = make([]CommentItem, 0, len(byParent[top.ID]))
		for _, r := range byParent[top.ID] {
			item.Replies = append(item.Replies, toItem(r))
		}
		items = append(items, item)
	}
	return items
}

// toItem converts a Comment row to its public DTO without the Replies field.
func toItem(c Comment) CommentItem {
	return CommentItem{
		ID:         c.ID,
		Mid:        c.Mid,
		Rid:        c.Rid,
		PID:        c.PID,
		UserID:     c.UserID,
		Name:       c.Name,
		Content:    c.Content,
		Up:         c.Up,
		Down:       c.Down,
		ReplyCount: c.ReplyCount,
		CreatedAt:  c.CreatedAt,
	}
}
