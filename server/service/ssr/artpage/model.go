package artpage

import "time"

// MID is the article module id shared by the type / content_tag / content_class
// tables (v11 ArtService::MID / ArtPublicService::MID = 2).
const MID int8 = 2

// artRow is the `art` main-table projection. RecycledAt is the v11 soft-delete
// marker (`recycled_at`, NULL=visible).
type artRow struct {
	ID           uint32     `gorm:"column:id"`
	TypeID       uint16     `gorm:"column:type_id"`
	TypeID1      uint16     `gorm:"column:type_id_1"`
	Name         string     `gorm:"column:name"`
	Sub          string     `gorm:"column:sub"`
	En           string     `gorm:"column:en"`
	Status       uint8      `gorm:"column:status"`
	Letter       string     `gorm:"column:letter"`
	Color        string     `gorm:"column:color"`
	SourceName   string     `gorm:"column:source_name"`
	Author       string     `gorm:"column:author"`
	Pic          string     `gorm:"column:pic"`
	PicThumb     string     `gorm:"column:pic_thumb"`
	PicSlide     string     `gorm:"column:pic_slide"`
	Blurb        string     `gorm:"column:blurb"`
	Remarks      string     `gorm:"column:remarks"`
	JumpURL      string     `gorm:"column:jump_url"`
	Level        uint8      `gorm:"column:level"`
	Points       uint16     `gorm:"column:points"`
	PointsDetail uint16     `gorm:"column:points_detail"`
	Up           uint32     `gorm:"column:up"`
	Down         uint32     `gorm:"column:down"`
	Hits         uint32     `gorm:"column:hits"`
	HitsDay      uint32     `gorm:"column:hits_day"`
	HitsWeek     uint32     `gorm:"column:hits_week"`
	HitsMonth    uint32     `gorm:"column:hits_month"`
	Score        float64    `gorm:"column:score"`
	ScoreNum     uint32     `gorm:"column:score_num"`
	Pwd          string     `gorm:"column:pwd"`
	PwdURL       string     `gorm:"column:pwd_url"`
	Title        string     `gorm:"column:title"`
	Note         string     `gorm:"column:note"`
	Content      string     `gorm:"column:content"`
	CreatedAt    *time.Time `gorm:"column:created_at"`
	UpdatedAt    *time.Time `gorm:"column:updated_at"`
	RecycledAt   *time.Time `gorm:"column:recycled_at"`
}

// artI18nRow is the `art_i18n` translation projection. Title/Note/Content are
// the whole-translation (unpaged) columns; Tag/Class are the comma-joined
// translation names.
type artI18nRow struct {
	ArtID   uint32 `gorm:"column:art_id"`
	Lang    string `gorm:"column:lang"`
	Name    string `gorm:"column:name"`
	Sub     string `gorm:"column:sub"`
	Blurb   string `gorm:"column:blurb"`
	Remarks string `gorm:"column:remarks"`
	Title   string `gorm:"column:title"`
	Note    string `gorm:"column:note"`
	Content string `gorm:"column:content"`
	Tag     string `gorm:"column:tag"`
	Class   string `gorm:"column:class"`
}

// typeRow is the minimal `type` reference used by resolveTypeRef and the
// channel category chips.
type typeRow struct {
	ID     uint16 `gorm:"column:id"`
	Pid    uint16 `gorm:"column:pid"`
	Mid    int8   `gorm:"column:mid"`
	En     string `gorm:"column:en"`
	Name   string `gorm:"column:name"`
	Status uint8  `gorm:"column:status"`
	Sort   uint16 `gorm:"column:sort"`
}

// typeI18nRow is the `type_i18n` translation projection.
type typeI18nRow struct {
	TypeID uint16 `gorm:"column:type_id"`
	Lang   string `gorm:"column:lang"`
	Name   string `gorm:"column:name"`
}

// nameRow carries a resolved tag/class dictionary name.
type nameRow struct {
	Name string `gorm:"column:name"`
}
