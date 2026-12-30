package entity

import (
	"context"
	"math"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/service/imageurl"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (service *VodService) ImportScalars(ctx context.Context, id uint32, category uint16, name string, fields map[string]string) error {
	values := map[string]any{}
	input := VodInput{Name: &name, TypeID: &category}
	for key, value := range fields {
		switch key {
		case "status":
			status, err := strconv.Atoi(value)
			if err != nil || status < 0 || status > 4 {
				return &codeError{Code: CodeValidationFailed}
			}
			input.Status = &status
		case "audit_remark":
			input.AuditRemark = &value
		case "content":
			values[key] = imageurl.Purify(value)
		case "group_id", "total", "year", "is_end", "is_locked", "level", "copyright", "points", "points_play", "points_down", "try_see", "douban_id":
			if value == "" {
				value = "0"
			}
			number, err := strconv.ParseUint(value, 10, 32)
			limit := uint64(65535)
			switch key {
			case "is_end", "copyright", "is_locked":
				limit = 1
			case "level":
				limit = 9
			case "total":
				limit = 16777215
			case "douban_id":
				limit = math.MaxUint32
			}
			if err != nil || number > limit {
				return &codeError{Code: CodeValidationFailed}
			}
			values[key] = number
		case "douban_score":
			if value == "" {
				value = "0"
			}
			score, err := strconv.ParseFloat(value, 64)
			if err != nil || math.IsNaN(score) || score < 0 || score > 10 {
				return &codeError{Code: CodeValidationFailed}
			}
			values[key] = score
		case "jump_url", "pic", "pic_thumb", "pic_slide", "pic_original", "pwd_url", "pwd_play_url", "pwd_down_url", "reurl":
			parsed, err := url.Parse(value)
			if err != nil || strings.Contains(value, "\\") || strings.HasPrefix(value, "//") || parsed.Scheme != "" && parsed.Scheme != "https" && parsed.Scheme != "http" {
				return &codeError{Code: CodeValidationFailed}
			}
			values[key] = value
		case "sub", "en", "letter", "color", "author", "blurb", "remarks", "tpl", "pubdate", "serial", "tv", "weekday", "area", "lang", "version", "state", "tpl_play", "tpl_down", "duration", "pwd", "pwd_play", "pwd_down":
			if strings.IndexFunc(value, func(char rune) bool { return unicode.IsControl(char) || unicode.Is(unicode.Cf, char) }) >= 0 {
				return &codeError{Code: CodeValidationFailed}
			}
			values[key] = value
		default:
			return &codeError{Code: CodeValidationFailed}
		}
	}
	if category == 0 || strings.TrimSpace(name) == "" || utf8.RuneCountInString(name) > 255 || strings.IndexFunc(name, func(char rune) bool { return unicode.IsControl(char) || unicode.Is(unicode.Cf, char) }) >= 0 {
		return &codeError{Code: CodeValidationFailed}
	}
	err := service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if id == 0 {
			created, err := service.persist(ctx, tx, 0, input)
			if err != nil {
				return err
			}
			id = created.ID
		} else {
			parent, err := service.lockCategory(ctx, tx, input.TypeID)
			if err != nil {
				return err
			}
			var existing Vod
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=? AND recycled_at IS NULL", id).Take(&existing).Error; err != nil {
				return err
			}
			now := service.now()
			status, remark, published, err := service.resolveAudit(input, &existing, false, name, now)
			if err != nil {
				return err
			}
			values["name"] = name
			values["type_id"] = category
			values["type_id_1"] = parent.Pid
			values["status"] = status
			values["audit_remark"] = remark
			values["published_at"] = published
			values["updated_at"] = now
		}
		if len(values) == 0 {
			return nil
		}
		return tx.Model(&Vod{}).Where("id=?", id).Updates(values).Error
	})
	if err == nil && service.post.SyncIndex != nil {
		service.post.SyncIndex(ctx, "vod", id)
	}
	return err
}
