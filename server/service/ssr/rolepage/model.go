package rolepage

import "time"

// roleRow is the `role` main-table projection. RecycledAt is the v11 soft-delete
// marker (`recycled_at`, NULL=visible).
type roleRow struct {
	ID         uint32     `gorm:"column:id"`
	VodID      uint32     `gorm:"column:vod_id"`
	ActorID    uint32     `gorm:"column:actor_id"`
	ActorName  string     `gorm:"column:actor_name"`
	Name       string     `gorm:"column:name"`
	En         string     `gorm:"column:en"`
	Status     uint8      `gorm:"column:status"`
	Letter     string     `gorm:"column:letter"`
	Color      string     `gorm:"column:color"`
	Remarks    string     `gorm:"column:remarks"`
	Pic        string     `gorm:"column:pic"`
	Sort       uint16     `gorm:"column:sort"`
	Level      uint8      `gorm:"column:level"`
	Hits       uint32     `gorm:"column:hits"`
	HitsDay    uint32     `gorm:"column:hits_day"`
	HitsWeek   uint32     `gorm:"column:hits_week"`
	HitsMonth  uint32     `gorm:"column:hits_month"`
	Score      float64    `gorm:"column:score"`
	ScoreNum   uint32     `gorm:"column:score_num"`
	Up         uint32     `gorm:"column:up"`
	Down       uint32     `gorm:"column:down"`
	JumpURL    string     `gorm:"column:jump_url"`
	Content    string     `gorm:"column:content"`
	CreatedAt  *time.Time `gorm:"column:created_at"`
	UpdatedAt  *time.Time `gorm:"column:updated_at"`
	RecycledAt *time.Time `gorm:"column:recycled_at"`
}

// roleI18nRow is the `role_i18n` translation projection.
type roleI18nRow struct {
	RoleID  uint32 `gorm:"column:role_id"`
	Lang    string `gorm:"column:lang"`
	Name    string `gorm:"column:name"`
	Remarks string `gorm:"column:remarks"`
	Content string `gorm:"column:content"`
}

// vodRow is the minimal `vod` projection for the role's owning film card.
type vodRow struct {
	ID         uint32     `gorm:"column:id"`
	TypeID     uint16     `gorm:"column:type_id"`
	Name       string     `gorm:"column:name"`
	En         string     `gorm:"column:en"`
	Status     int        `gorm:"column:status"`
	Pic        string     `gorm:"column:pic"`
	PicThumb   string     `gorm:"column:pic_thumb"`
	RecycledAt *time.Time `gorm:"column:recycled_at"`
}

// vodI18nRow is the `vod_i18n` translation projection.
type vodI18nRow struct {
	VodID uint32 `gorm:"column:vod_id"`
	Lang  string `gorm:"column:lang"`
	Name  string `gorm:"column:name"`
}

// typeRow is the minimal `type` reference for the vod card's type_name.
type typeRow struct {
	ID   uint16 `gorm:"column:id"`
	Name string `gorm:"column:name"`
}
