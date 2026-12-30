package moderation

import (
	"context"
	"errors"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/buffer"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/message"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/notifystore"
	"github.com/flipped-aurora/gin-vue-admin/server/service/social/gbook"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"strconv"
	"strings"
	"unicode/utf8"
)

var ErrInvalid = errors.New("invalid moderation input")

type Service struct {
	db      *gorm.DB
	table   string
	counter *buffer.CounterBuffer
	cache   redis.Cmdable
}

func Comments(db *gorm.DB, counter *buffer.CounterBuffer, cache redis.Cmdable) *Service {
	return &Service{db: db, table: "comment", counter: counter, cache: cache}
}
func Danmaku(db *gorm.DB) *Service { return &Service{db: db, table: "danmaku"} }

type Page struct {
	Items      []map[string]any `json:"items"`
	Pagination map[string]int64 `json:"pagination"`
}

func (service *Service) List(ctx context.Context, filters map[string]int64, keyword string, page, limit int64) (Page, error) {
	query := service.db.WithContext(ctx).Table(service.table + " AS entry")
	fields := "entry.id,entry.user_id,entry.status,entry.report,entry.created_at,entry.ip"
	names := "entry.name"
	text := "entry.content"
	if service.table == "comment" {
		fields += ",entry.mid,entry.rid,entry.pid,entry.name,entry.content,entry.up,entry.down,entry.reply_count,member.name AS user_name"
		query = query.Joins("LEFT JOIN `user` member ON member.id=entry.user_id")
	} else {
		fields += ",entry.vod_id,entry.sid,entry.nid,entry.type,entry.user_name,entry.text,entry.play_time,entry.color"
		names = "entry.user_name"
		text = "entry.text"
	}
	for key, value := range filters {
		switch key {
		case "report":
			if value == 1 {
				query = query.Where("entry.report>0")
				continue
			}
			if value != 0 {
				return Page{}, ErrInvalid
			}
		case "status":
			if value != 0 && value != 1 {
				return Page{}, ErrInvalid
			}
		case "user_id", "id":
		case "mid", "rid":
			if service.table != "comment" || value <= 0 {
				return Page{}, ErrInvalid
			}
			if key == "mid" {
				switch value {
				case 1, 2, 3, 8, 9, 11, 12:
				default:
					return Page{}, ErrInvalid
				}
			}
		case "vod_id", "sid", "nid", "type":
			if service.table != "danmaku" {
				return Page{}, ErrInvalid
			}
		default:
			return Page{}, ErrInvalid
		}
		query = query.Where("entry."+key+" = ?", value)
	}
	if keyword != "" {
		if utf8.RuneCountInString(keyword) > 100 {
			return Page{}, ErrInvalid
		}
		pattern := "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(keyword) + "%"
		query = query.Where("("+text+" LIKE ? ESCAPE '!' OR "+names+" LIKE ? ESCAPE '!')", pattern, pattern)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return Page{}, err
	}
	rows := []map[string]any{}
	err := query.Select(fields).Order("entry.created_at DESC,entry.id DESC").Offset(int((page - 1) * limit)).Limit(int(limit)).Find(&rows).Error
	return Page{rows, map[string]int64{"total": total, "page": page, "per_page": limit, "total_pages": (total + limit - 1) / limit}}, err
}
func (service *Service) Detail(ctx context.Context, id int64) (map[string]any, error) {
	page, err := service.List(ctx, map[string]int64{"id": id}, "", 1, 1)
	if err != nil {
		return nil, err
	}
	if len(page.Items) == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	return page.Items[0], nil
}
func (service *Service) Edit(ctx context.Context, id int64, body map[string]any) (map[string]any, error) {
	if len(body) == 0 || service.table != "comment" {
		return nil, ErrInvalid
	}
	for key, value := range body {
		switch key {
		case "content":
			content, ok := value.(string)
			if !ok || strings.TrimSpace(content) == "" {
				return nil, ErrInvalid
			}
			content = gbook.FilterXss(content)
			if utf8.RuneCountInString(content) > 1000 {
				return nil, ErrInvalid
			}
			body[key] = content
		case "up", "down":
			count, ok := value.(int64)
			if !ok || count < 0 || count > 16777215 {
				return nil, ErrInvalid
			}
		default:
			return nil, ErrInvalid
		}
	}
	if err := service.db.WithContext(ctx).Table("comment").Where("id=?", id).Updates(body).Error; err != nil {
		return nil, err
	}
	return service.Detail(ctx, id)
}
func (service *Service) Change(ctx context.Context, ids []int64, operation string, all bool) (int64, error) {
	if all && operation != "delete" || all == (len(ids) > 0) || len(ids) > 1000 {
		return 0, ErrInvalid
	}
	var count int64
	parents := map[int64]uint32{}
	recipients := map[int64]bool{}
	err := service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		query := tx.Table(service.table).Where("id IN ?", ids)
		if operation == "delete" {
			if all {
				query = tx.Table(service.table).Where("id > 0")
			}
			result := query.Delete(map[string]any{})
			count = result.RowsAffected
			return result.Error
		}
		if operation != "audit" && operation != "block" {
			return ErrInvalid
		}
		status := 0
		if operation == "audit" {
			status = 1
		}
		if service.table == "comment" && status == 1 {
			var replies []struct {
				ID, Pid, UserID int64
				Content         string
			}
			if err := tx.Table("comment").Clauses(clause.Locking{Strength: "UPDATE"}).Select("id,pid,user_id,content").Where("id IN ? AND status=0", ids).Order("id").Find(&replies).Error; err != nil {
				return err
			}
			if len(replies) == 0 {
				return nil
			}
			messages := message.New(notifystore.NewGormStore(tx), nil)
			var owners []struct{ ID, UserID int64 }
			var parentIDs []int64
			for _, reply := range replies {
				if reply.Pid > 0 {
					parentIDs = append(parentIDs, reply.Pid)
				}
			}
			if len(parentIDs) > 0 {
				if err := tx.Table("comment").Select("id,user_id").Where("id IN ?", parentIDs).Scan(&owners).Error; err != nil {
					return err
				}
			}
			ownerByID := map[int64]int64{}
			for _, owner := range owners {
				ownerByID[owner.ID] = owner.UserID
			}
			for _, reply := range replies {
				if reply.Pid > 0 {
					parents[reply.Pid]++
					if owner := ownerByID[reply.Pid]; owner > 0 && owner != reply.UserID {
						if _, err := messages.Send(ctx, 0, owner, "comment.reply", "有人回复了你的评论", reply.Content, "", false); err != nil {
							return err
						}
						recipients[owner] = true
					}
				}
				if reply.UserID > 0 {
					if _, err := messages.Send(ctx, 0, reply.UserID, "comment.approved", "你的评论已通过审核", reply.Content, "", false); err != nil {
						return err
					}
					recipients[reply.UserID] = true
				}
			}
			if len(parents) > 0 && service.counter == nil {
				return errors.New("reply counter unavailable")
			}
		}
		result := query.Where("status=?", 1-status).Update("status", status)
		count = result.RowsAffected
		return result.Error
	})
	if err != nil {
		return 0, err
	}
	for uid := range recipients {
		if service.cache != nil {
			service.cache.Del(ctx, "notify:unread:"+strconv.FormatInt(uid, 10))
		}
	}
	for parent, delta := range parents {
		if err := service.counter.Incr(ctx, "comment_reply_count", strconv.FormatInt(parent, 10), "reply_count", delta); err != nil {
			return count, err
		}
	}

	return count, nil
}
