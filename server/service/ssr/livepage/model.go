package livepage

import "time"

// liveRow is the `live` main-table projection. Live has no recycled_at (no
// recycle bin); visibility is status=1 only.
type liveRow struct {
	ID        uint32     `gorm:"column:id"`
	CateID    uint32     `gorm:"column:cate_id"`
	Name      string     `gorm:"column:name"`
	Sub       string     `gorm:"column:sub"`
	En        string     `gorm:"column:en"`
	Pic       string     `gorm:"column:pic"`
	Status    uint8      `gorm:"column:status"`
	Sort      uint16     `gorm:"column:sort"`
	Level     uint8      `gorm:"column:level"`
	Hits      uint32     `gorm:"column:hits"`
	HitsDay   uint32     `gorm:"column:hits_day"`
	HitsWeek  uint32     `gorm:"column:hits_week"`
	HitsMonth uint32     `gorm:"column:hits_month"`
	Blurb     string     `gorm:"column:blurb"`
	Content   string     `gorm:"column:content"`
	UpdatedAt *time.Time `gorm:"column:updated_at"`
}

// liveURLRow is one `live_url` line.
type liveURLRow struct {
	Sort     uint16 `gorm:"column:sort"`
	Quality  string `gorm:"column:quality"`
	Protocol string `gorm:"column:protocol"`
	URL      string `gorm:"column:url"`
}

// liveCategoryRow is one `live_category` row.
type liveCategoryRow struct {
	ID   uint32 `gorm:"column:id"`
	Name string `gorm:"column:name"`
	En   string `gorm:"column:en"`
	Pic  string `gorm:"column:pic"`
}
