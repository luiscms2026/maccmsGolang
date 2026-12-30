package admin

import (
	"context"
	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledgeradmin"
	"gorm.io/gorm"
	"strings"
	"time"
)

type InviteStats struct{ DB *gorm.DB }
type InviteRow struct {
	ID           uint32        `json:"id"`
	Name         string        `json:"name"`
	NickName     string        `json:"nick_name"`
	Status       int           `json:"status"`
	InviteCode   string        `json:"invite_code,omitempty"`
	InviteCount  int64         `json:"invite_count,omitempty"`
	CreatedAt    *time.Time    `json:"created_at"`
	Level        int           `json:"level,omitempty"`
	GroupIDs     []uint16      `gorm:"-" json:"group_ids"`
	GroupNames   []string      `gorm:"-" json:"group_names"`
	InvitedUsers []InviteChild `gorm:"-" json:"invited_users"`
}
type InviteChild struct {
	ID         uint32     `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  *time.Time `json:"created_at"`
	InviteCode string     `json:"invite_code"`
	Pid        uint32     `json:"pid"`
}

func (stats InviteStats) Page(ctx context.Context, id uint32, level, page, limit int, keyword string) ([]InviteRow, int64, map[string]int64, error) {
	database := stats.DB.WithContext(ctx)
	query := database.Table("user")
	summary := map[string]int64{}
	columns := "id,name,nick_name,status,created_at"
	order := "id DESC"
	if id == 0 {
		query = query.Where("invite_count>0")
		columns += ",invite_code,invite_count"
		order = "invite_count DESC,id DESC"
		var totals struct{ Invites, Users int64 }
		if err := database.Table("user").Where("invite_count>0").Select("COALESCE(SUM(invite_count),0) AS invites, COUNT(*) AS users").Scan(&totals).Error; err != nil {
			return nil, 0, nil, err
		}
		summary["total_invite_count"] = totals.Invites
		summary["total_invite_users"] = totals.Users
	} else {
		var found int64
		if err := database.Table("user").Where("id=?", id).Count(&found).Error; err != nil {
			return nil, 0, nil, err
		}
		if found == 0 {
			return nil, 0, nil, gorm.ErrRecordNotFound
		}
		if level < 0 || level > 3 {
			return nil, 0, nil, gorm.ErrInvalidData
		}
		if level == 0 {
			query = query.Where("(pid=? OR pid_2=? OR pid_3=?)", id, id, id)
		}
		for index, column := range []string{"pid", "pid_2", "pid_3"} {
			if level == index+1 {
				query = query.Where(column+"=?", id)
			}
			var count, points int64
			if err := database.Table("user").Where(column+"=?", id).Count(&count).Error; err != nil {
				return nil, 0, nil, err
			}
			if err := ledgeradmin.CommissionLevel(database.Table("points_log").Where("user_id=?", id), index+1).Select("COALESCE(SUM(points),0)").Scan(&points).Error; err != nil {
				return nil, 0, nil, err
			}
			summary[column+"_count"] = count
			summary[column+"_points"] = points
		}
	}
	if keyword != "" {
		query = query.Where("name LIKE ? ESCAPE '!'", "%"+strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(keyword)+"%")
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, nil, err
	}
	if id > 0 {
		query = query.Select(columns+",CASE WHEN pid=? THEN 1 WHEN pid_2=? THEN 2 ELSE 3 END AS level", id, id)
	} else {
		query = query.Select(columns)
	}
	items := []InviteRow{}
	if err := query.Order(order).Offset((page - 1) * limit).Limit(limit).Find(&items).Error; err != nil {
		return nil, 0, nil, err
	}
	if len(items) == 0 {
		return items, total, summary, nil
	}
	ids := make([]uint32, 0, len(items))
	byID := map[uint32]*InviteRow{}
	for index := range items {
		row := &items[index]
		row.GroupIDs = []uint16{}
		row.GroupNames = []string{}
		row.InvitedUsers = []InviteChild{}
		ids = append(ids, row.ID)
		byID[row.ID] = row
	}
	var groups []struct {
		UserID  uint32
		GroupID uint16
		Name    string
	}
	if err := database.Table("user_group_map AS mapping").Joins("JOIN user_group AS grp ON grp.id=mapping.group_id").Select("mapping.user_id,mapping.group_id,grp.name").Where("mapping.user_id IN ?", ids).Order("mapping.sort,mapping.group_id").Scan(&groups).Error; err != nil {
		return nil, 0, nil, err
	}
	for _, group := range groups {
		row := byID[group.UserID]
		row.GroupIDs = append(row.GroupIDs, group.GroupID)
		row.GroupNames = append(row.GroupNames, group.Name)
	}
	if id == 0 {
		var children []InviteChild
		if err := database.Raw("SELECT id,name,created_at,invite_code,pid FROM (SELECT id,name,created_at,invite_code,pid,ROW_NUMBER() OVER(PARTITION BY pid ORDER BY id) AS ranking FROM `user` WHERE pid IN ?) AS ranked WHERE ranking<=5 ORDER BY pid,id", ids).Scan(&children).Error; err != nil {
			return nil, 0, nil, err
		}
		for _, child := range children {
			row := byID[child.Pid]
			row.InvitedUsers = append(row.InvitedUsers, child)
		}
	}
	return items, total, summary, nil
}
func (stats InviteStats) GenerateMissing(ctx context.Context, assigner InviteCodeAssigner) (int, error) {
	var last uint32
	count := 0
	for {
		var ids []uint32
		if err := stats.DB.WithContext(ctx).Table("user").Where("invite_code='' AND id>?", last).Order("id").Limit(200).Pluck("id", &ids).Error; err != nil {
			return count, err
		}
		if len(ids) == 0 {
			return count, nil
		}
		for _, id := range ids {
			if err := assigner.AssignCode(ctx, id); err != nil {
				return count, err
			}
			last = id
			count++
		}
	}
}
