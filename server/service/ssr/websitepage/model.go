package websitepage

import "time"

// MID is the website module id (v11 WebsiteService::MID = 11).
const MID int8 = 11

// websiteRow is the `website` main-table projection. RecycledAt is the v11
// soft-delete marker.
type websiteRow struct {
	ID            uint32     `gorm:"column:id"`
	TypeID        uint16     `gorm:"column:type_id"`
	TypeID1       uint16     `gorm:"column:type_id_1"`
	Name          string     `gorm:"column:name"`
	Sub           string     `gorm:"column:sub"`
	En            string     `gorm:"column:en"`
	Status        uint8      `gorm:"column:status"`
	Letter        string     `gorm:"column:letter"`
	Color         string     `gorm:"column:color"`
	JumpURL       string     `gorm:"column:jump_url"`
	Pic           string     `gorm:"column:pic"`
	PicScreenshot *string    `gorm:"column:pic_screenshot"`
	Logo          string     `gorm:"column:logo"`
	Area          string     `gorm:"column:area"`
	Lang          string     `gorm:"column:lang"`
	Level         uint8      `gorm:"column:level"`
	Hits          uint32     `gorm:"column:hits"`
	HitsDay       uint32     `gorm:"column:hits_day"`
	HitsWeek      uint32     `gorm:"column:hits_week"`
	HitsMonth     uint32     `gorm:"column:hits_month"`
	Score         float64    `gorm:"column:score"`
	ScoreNum      uint32     `gorm:"column:score_num"`
	Up            uint32     `gorm:"column:up"`
	Down          uint32     `gorm:"column:down"`
	Remarks       string     `gorm:"column:remarks"`
	Blurb         string     `gorm:"column:blurb"`
	Content       string     `gorm:"column:content"`
	CreatedAt     *time.Time `gorm:"column:created_at"`
	UpdatedAt     *time.Time `gorm:"column:updated_at"`
	RecycledAt    *time.Time `gorm:"column:recycled_at"`
}

// websiteI18nRow is the `website_i18n` translation projection.
type websiteI18nRow struct {
	WebsiteID uint32 `gorm:"column:website_id"`
	Lang      string `gorm:"column:lang"`
	Name      string `gorm:"column:name"`
	Sub       string `gorm:"column:sub"`
	Blurb     string `gorm:"column:blurb"`
	Content   string `gorm:"column:content"`
	Area      string `gorm:"column:area"`
	Language  string `gorm:"column:language"`
	Tag       string `gorm:"column:tag"`
	Class     string `gorm:"column:class"`
	Remarks   string `gorm:"column:remarks"`
}
