package content

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"
)

func sheetFields(resource string) []string {
	common := "group_id sub en status letter color author pic pic_thumb pic_slide blurb remarks jump_url tpl level is_locked points pwd pwd_url content"
	switch resource {
	case "art":
		common += " source_name points_detail title note"
	case "manga":
		common += " source_name points_detail serial total age_rating orientation is_vip copyright_info"
	case "vod":
		common += " audit_remark pic_original pubdate total serial tv weekday area lang year version state tpl_play tpl_down is_end copyright points_play points_down duration try_see douban_id douban_score reurl pwd_play pwd_play_url pwd_down pwd_down_url"
	default:
		return nil
	}
	return strings.Fields(common)
}
func sheetColumn(resource, field string) string {
	if field == "group_id" {
		return field
	}
	switch field {
	case "source_name":
		field = "from"
	case "is_locked":
		field = "lock"
	case "is_end":
		field = "isend"
	case "jump_url":
		field = "jumpurl"
	case "try_see":
		field = "trysee"
	}
	return resource + "_" + field
}
func SheetRows(query *gorm.DB, resource string, limit int) ([]SheetRow, error) {
	fields := sheetFields(resource)
	if len(fields) == 0 {
		return nil, ErrSheet
	}
	var records []map[string]any
	if err := query.Select(append([]string{"id", "name", "type_id"}, fields...)).Order("id DESC").Limit(limit).Find(&records).Error; err != nil {
		return nil, err
	}
	rows := make([]SheetRow, 0, len(records))
	for _, record := range records {
		values := make(map[string]string, len(fields))
		for key, value := range record {
			switch typed := value.(type) {
			case nil:
				values[key] = ""
			case []byte:
				values[key] = string(typed)
			default:
				values[key] = fmt.Sprint(value)
			}
		}
		id, err := strconv.ParseInt(values["id"], 10, 32)
		if err != nil {
			return nil, err
		}
		category, err := strconv.ParseInt(values["type_id"], 10, 32)
		if err != nil {
			return nil, err
		}
		rows = append(rows, SheetRow{ID: int32(id), Name: values["name"], TypeID: int32(category), Fields: values})
	}
	return rows, nil
}
func ApplySheetFilter(query *gorm.DB, resource, key, value string) (*gorm.DB, error) {
	switch key {
	case "name", "wd":
		if !utf8.ValidString(value) || utf8.RuneCountInString(value) > 100 {
			return nil, ErrSheet
		}
		pattern := "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(value) + "%"
		return query.Where("(name LIKE ? ESCAPE '!' OR sub LIKE ? ESCAPE '!')", pattern, pattern), nil
	case "area", "lang", "state", "version":
		if resource != "vod" {
			return nil, ErrSheet
		}
		return query.Where(key+"=?", value), nil
	case "level":
		if value == "all" {
			return query.Where("level>0"), nil
		}
	}
	limits := map[string]uint64{"level": 9, "type_id": 65535, "status": 1, "is_locked": 1, "has_points": 1, "pic": 1, "repeat": 1, "recycle": 1}
	if resource == "vod" {
		limits["status"] = 4
		limits["copyright"] = 1
		limits["is_end"] = 1
		limits["has_plot"] = 1
		limits["year"] = 65535
		limits["has_play"] = 1
	}
	if resource == "manga" {
		limits["is_vip"] = 1
		limits["age_rating"] = 255
		limits["orientation"] = 255
	}
	number, err := strconv.ParseUint(value, 10, 32)
	limit, ok := limits[key]
	if err != nil || !ok || number > limit {
		return nil, ErrSheet
	}
	switch key {
	case "type_id":
		if number == 0 {
			return nil, ErrSheet
		}
		return query.Where("(type_id=? OR type_id_1=?)", number, number), nil
	case "has_points":
		return query.Where("(points>0)=?", number), nil
	case "pic":
		return query.Where("(pic<>'')=?", number), nil
	case "has_play":
		return query.Where("EXISTS (SELECT 1 FROM vod_play_source WHERE vod_id=vod.id)=?", number), nil
	case "repeat":
		if number == 0 {
			return query, nil
		}
		return query.Where("name IN (SELECT name FROM " + resource + " WHERE recycled_at IS NULL GROUP BY name HAVING COUNT(*)>1)"), nil
	case "recycle":
		if number == 1 {
			return query.Where("recycled_at IS NOT NULL"), nil
		}
		return query.Where("recycled_at IS NULL"), nil
	default:
		return query.Where(key+"=?", number), nil
	}
}
func (row SheetRow) Text(key string) *string {
	value, ok := row.Fields[key]
	if !ok {
		return nil
	}
	return &value
}
func (row SheetRow) Number(key string) *int32 {
	value := row.Text(key)
	if value == nil {
		return nil
	}
	number, err := strconv.ParseUint(*value, 10, 31)
	if err != nil && *value != "" {
		number = 0
		invalid := int32(-1)
		return &invalid
	}
	result := int32(number)
	return &result
}
func (row SheetRow) Small(key string) *int8 {
	value := row.Number(key)
	if value == nil {
		return nil
	}
	if *value > 127 {
		invalid := int8(-1)
		return &invalid
	}
	result := int8(*value)
	return &result
}
