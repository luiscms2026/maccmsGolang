package mangapage

import "time"

const MID int8 = 12

type mangaRow struct {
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
	Content      string     `gorm:"column:content"`
	Serial       string     `gorm:"column:serial"`
	Total        uint32     `gorm:"column:total"`
	ChapterFrom  string     `gorm:"column:chapter_from"`
	AgeRating    uint8      `gorm:"column:age_rating"`
	IsVip        uint8      `gorm:"column:is_vip"`
	Copyright    string     `gorm:"column:copyright_info"`
	CreatedAt    *time.Time `gorm:"column:created_at"`
	UpdatedAt    *time.Time `gorm:"column:updated_at"`
	RecycledAt   *time.Time `gorm:"column:recycled_at"`
}

type mangaI18nRow struct {
	MangaID uint32 `gorm:"column:manga_id"`
	Lang    string `gorm:"column:lang"`
	Name    string `gorm:"column:name"`
	Sub     string `gorm:"column:sub"`
	Blurb   string `gorm:"column:blurb"`
	Remarks string `gorm:"column:remarks"`
	Content string `gorm:"column:content"`
	Tag     string `gorm:"column:tag"`
	Class   string `gorm:"column:class"`
}

type mangaChapterRow struct {
	Sid   uint16  `gorm:"column:sid"`
	Nid   uint16  `gorm:"column:nid"`
	Name  string  `gorm:"column:name"`
	URL   string  `gorm:"column:url"`
	Pages *string `gorm:"column:pages"`
}

type typeRow struct {
	ID   uint16 `gorm:"column:id"`
	En   string `gorm:"column:en"`
	Name string `gorm:"column:name"`
}

type typeI18nRow struct {
	TypeID uint16 `gorm:"column:type_id"`
	Lang   string `gorm:"column:lang"`
	Name   string `gorm:"column:name"`
}
