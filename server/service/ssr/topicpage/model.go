package topicpage

import "time"

// MID is the topic module id (v11 TopicPublicService::MID = 3).
const MID int8 = 3

// MIDVod / MIDArt are the related-content dst_mid values.
const (
	MIDVod int8 = 1
	MIDArt int8 = 2
)

// topicRow is the `topic` main-table projection. RecycledAt is the v11
// soft-delete marker.
type topicRow struct {
	ID         uint32     `gorm:"column:id"`
	Name       string     `gorm:"column:name"`
	En         string     `gorm:"column:en"`
	Sub        string     `gorm:"column:sub"`
	Status     uint8      `gorm:"column:status"`
	Sort       uint16     `gorm:"column:sort"`
	Letter     string     `gorm:"column:letter"`
	Color      string     `gorm:"column:color"`
	Tpl        string     `gorm:"column:tpl"`
	MidScope   string     `gorm:"column:mid_scope"`
	Pic        string     `gorm:"column:pic"`
	PicThumb   string     `gorm:"column:pic_thumb"`
	PicSlide   string     `gorm:"column:pic_slide"`
	SeoKey     string     `gorm:"column:seo_key"`
	SeoDes     string     `gorm:"column:seo_des"`
	SeoTitle   string     `gorm:"column:seo_title"`
	Blurb      string     `gorm:"column:blurb"`
	Remarks    string     `gorm:"column:remarks"`
	Level      uint8      `gorm:"column:level"`
	Up         uint32     `gorm:"column:up"`
	Down       uint32     `gorm:"column:down"`
	Score      float64    `gorm:"column:score"`
	ScoreNum   uint32     `gorm:"column:score_num"`
	Hits       uint32     `gorm:"column:hits"`
	HitsDay    uint32     `gorm:"column:hits_day"`
	HitsWeek   uint32     `gorm:"column:hits_week"`
	HitsMonth  uint32     `gorm:"column:hits_month"`
	Content    string     `gorm:"column:content"`
	UpdatedAt  *time.Time `gorm:"column:updated_at"`
	RecycledAt *time.Time `gorm:"column:recycled_at"`
}

// topicI18nRow is the `topic_i18n` translation projection.
type topicI18nRow struct {
	TopicID  uint32 `gorm:"column:topic_id"`
	Lang     string `gorm:"column:lang"`
	Name     string `gorm:"column:name"`
	Sub      string `gorm:"column:sub"`
	Blurb    string `gorm:"column:blurb"`
	SeoKey   string `gorm:"column:seo_key"`
	SeoDes   string `gorm:"column:seo_des"`
	SeoTitle string `gorm:"column:seo_title"`
	Content  string `gorm:"column:content"`
	Type     string `gorm:"column:type"`
	Remarks  string `gorm:"column:remarks"`
	Tag      string `gorm:"column:tag"`
}

// relationRow is one `content_relation` row (src_mid=3 -> dst).
type relationRow struct {
	DstMid int8   `gorm:"column:dst_mid"`
	DstID  uint32 `gorm:"column:dst_id"`
}

// relatedRow is the minimal visible vod/art row for a related-content item.
type relatedRow struct {
	ID        uint32     `gorm:"column:id"`
	Name      string     `gorm:"column:name"`
	En        string     `gorm:"column:en"`
	Pic       string     `gorm:"column:pic"`
	Hits      uint32     `gorm:"column:hits"`
	UpdatedAt *time.Time `gorm:"column:updated_at"`
}
