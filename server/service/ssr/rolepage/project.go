package rolepage

import "time"

// overlay reproduces v11 pick: a non-empty translation replaces the
// main-table value.
func overlay(translated, original string) string {
	if translated == "" {
		return original
	}
	return translated
}

// cardFromRoleRow projects a role row + translation into a RoleCard. detail
// fills the detail-only fields (jump_url/content/up/down/score_num).
func cardFromRoleRow(row roleRow, tr roleI18nRow, url string, detail bool) RoleCard {
	card := RoleCard{
		ID:              int64(row.ID),
		VodID:           int64(row.VodID),
		ActorID:         int64(row.ActorID),
		ActorName:       row.ActorName,
		Name:            overlay(tr.Name, row.Name),
		NameFallback:    tr.Name == "" && tr.RoleID != 0,
		En:              row.En,
		Letter:          row.Letter,
		Color:           row.Color,
		Remarks:         overlay(tr.Remarks, row.Remarks),
		RemarksFallback: tr.Remarks == "" && tr.RoleID != 0,
		Pic:             row.Pic,
		Sort:            int(row.Sort),
		Score:           row.Score,
		Hits:            int64(row.Hits),
		HitsDay:         int64(row.HitsDay),
		HitsWeek:        int64(row.HitsWeek),
		HitsMonth:       int64(row.HitsMonth),
		UpdatedAt:       fmtTime(row.UpdatedAt),
		URL:             url,
	}
	if detail {
		card.JumpURL = row.JumpURL
		card.Content = overlay(tr.Content, row.Content)
		card.ContentFallback = tr.Content == "" && tr.RoleID != 0
		card.Up = int64(row.Up)
		card.Down = int64(row.Down)
		card.ScoreNum = int64(row.ScoreNum)
	}
	return card
}

func fmtTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format("2006-01-02 15:04:05")
}
