package playfailadmin

// VodPlayFail is the `vod_play_fail` GORM model. It binds the full merged
// column shape (v11 database/migrations/20260910000004_create_vod_tables.php +
// the 20260918001101 ALTER that added `status` + `idx_status`) to the same
// types the schema/vod DDL declares: id/vod_id/fail_count/switch_count are
// INT UNSIGNED, sid TINYINT UNSIGNED, nid SMALLINT UNSIGNED, status TINYINT
// UNSIGNED, and the unique key is (vod_id, sid, nid) as uk_vod_sid_nid.
//
// first_fail_at / last_fail_at are modeled as *string holding the v11 naive
// datetime literal (TimeLayout), NOT time.Time. v11 stores these columns as
// date('Y-m-d H:i:s') strings and the admin list/cleanup compare them as
// strings (`last_fail_at < before`, `last_fail_at >= from`), and the sibling
// notify/unreadstore adapter already reads/writes this exact column as a TEXT
// literal for the same reason. Keeping strings preserves the lexicographic
// comparison semantics 1:1 across MySQL and the SQLite test dialector and
// avoids a dialector-specific time encoding. The GORM adapter normalizes these
// columns on read (see gorm_store.go normalizeTimeText) so the production
// parseTime=true MySQL dialector's RFC3339 text is re-rendered to TimeLayout.
type VodPlayFail struct {
	ID    uint32 `gorm:"column:id;primaryKey" json:"id"`
	VodID uint32 `gorm:"column:vod_id;not null;default:0;uniqueIndex:uk_vod_sid_nid" json:"vod_id"`
	SID   uint8  `gorm:"column:sid;not null;default:0;uniqueIndex:uk_vod_sid_nid" json:"sid"`
	NID   uint16 `gorm:"column:nid;not null;default:0;uniqueIndex:uk_vod_sid_nid" json:"nid"`

	Flag    string `gorm:"column:flag;size:30;not null;default:''" json:"flag"`
	VodName string `gorm:"column:vod_name;size:255;not null;default:''" json:"vod_name"`

	FailCount   uint32 `gorm:"column:fail_count;not null;default:0" json:"fail_count"`
	SwitchCount uint32 `gorm:"column:switch_count;not null;default:0" json:"switch_count"`

	FirstFailAt *string `gorm:"column:first_fail_at" json:"first_fail_at"`
	LastFailAt  *string `gorm:"column:last_fail_at" json:"last_fail_at"`
	LastFailIP  string  `gorm:"column:last_fail_ip;size:45;not null;default:''" json:"last_fail_ip"`

	Status uint8 `gorm:"column:status;not null;default:0" json:"status"`
}

// TableName pins the table name.
func (VodPlayFail) TableName() string { return "vod_play_fail" }

// Item is one row as returned to the admin caller, mirroring v11
// PlayFailAdminService::format (issue #799 shape). first_fail_at/last_fail_at
// stay nullable strings; the count columns are exposed read-only. The v11
// `vod_link` enrichment is added by the controller via VodAdminLinks and is
// intentionally absent here (out of scope, not fabricated).
type Item struct {
	ID          uint32  `json:"id"`
	VodID       uint32  `json:"vod_id"`
	VodName     string  `json:"vod_name"`
	SID         uint8   `json:"sid"`
	NID         uint16  `json:"nid"`
	Flag        string  `json:"flag"`
	FailCount   uint32  `json:"fail_count"`
	SwitchCount uint32  `json:"switch_count"`
	FirstFailAt *string `json:"first_fail_at"`
	LastFailAt  *string `json:"last_fail_at"`
	LastFailIP  string  `json:"last_fail_ip"`
	Status      uint8   `json:"status"`
}

// Order is the list sort key (v11 `order` query param): count (default,
// fail_count desc then last_fail_at desc then id desc) or time (last_fail_at
// desc then id desc).
type Order string

// The two accepted order values.
const (
	OrderCount Order = "count"
	OrderTime  Order = "time"
)

// Filter is the normalized list/batch filter (v11 PlayFailFilter::fromArray
// output). Every pointer is nil = "no condition", exactly matching v11's
// `if ($this->x !== null) where(...)`. WD is the trimmed keyword (never
// escaped here — the store applies the LIKE escaping); Flag is already
// normalized (numeric codes carry the trailing `_`); LastFailFrom/LastFailTo
// are normalized to the TimeLayout literal.
type Filter struct {
	VodID        *uint32
	SID          *uint32
	Status       *uint8
	WD           *string
	FailCountMin *uint32
	Flag         *string
	LastFailFrom *string
	LastFailTo   *string
}

// Page is the List result: the page items plus the pagination summary.
type Page struct {
	Items   []Item
	Total   int64
	Page    int
	PerPage int
}

// CleanupResult is the v11 cleanup() return shape: the number of rows deleted
// and the per-item failed entries (status_changed / error), never a whole-batch
// failure.
type CleanupResult struct {
	Deleted int           `json:"deleted"`
	Failed  []CleanupFail `json:"failed"`
}

// CleanupFail is one skipped candidate row from cleanup (v11 failed[] entry).
type CleanupFail struct {
	ID     uint32 `json:"id"`
	Reason string `json:"reason"`
}
