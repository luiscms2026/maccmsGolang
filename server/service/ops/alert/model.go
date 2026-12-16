package alert

// AlertRule mirrors the v11 `alert_rule` table (issue #747, final shape after
// 20261010074701_alert_rule_event_v10). The config columns are written by
// AlertRuleService; the runtime-state columns (PendingSince, PendingLastHit,
// RecoverSince, LastValue, LastEvaluatedAt) are written exclusively by
// AlertEvaluateService — CRUD never touches them (v11 AlertRuleService class
// doc).
type AlertRule struct {
	ID             uint64  `gorm:"column:id;primaryKey"`
	Name           string  `gorm:"column:name"`
	Enabled        int     `gorm:"column:enabled"`
	Source         string  `gorm:"column:source"`
	Metric         string  `gorm:"column:metric"`
	Tag            string  `gorm:"column:tag"`
	Aggregate      string  `gorm:"column:aggregate"`
	WindowMinutes  int     `gorm:"column:window_minutes"`
	Comparator     string  `gorm:"column:comparator"`
	Threshold      float64 `gorm:"column:threshold"`
	ForMinutes     int     `gorm:"column:for_minutes"`
	Severity       int     `gorm:"column:severity"`
	SilenceMinutes int     `gorm:"column:silence_minutes"`
	RecoverMinutes int     `gorm:"column:recover_minutes"`
	Channels       string  `gorm:"column:channels"`
	ChannelTarget  string  `gorm:"column:channel_target"`
	DetectMode     string  `gorm:"column:detect_mode"`
	DetectParam    string  `gorm:"column:detect_param"`

	// Runtime state — evaluator-owned, not user-writable.
	PendingSince    int64    `gorm:"column:pending_since"`
	PendingLastHit  int64    `gorm:"column:pending_last_hit"`
	RecoverSince    int64    `gorm:"column:recover_since"`
	LastValue       *float64 `gorm:"column:last_value"`
	LastEvaluatedAt *string  `gorm:"column:last_evaluated_at"`

	CreatedAt string `gorm:"column:created_at"`
	UpdatedAt string `gorm:"column:updated_at"`
}

// TableName returns the v11 table name.
func (AlertRule) TableName() string { return "alert_rule" }

// AlertEvent mirrors the v11 `alert_event` table. One row per event, updated
// in place from trigger to recovery: EndTs == 0 means active, > 0 means
// recovered (v10 event_status 1/2/3 → triggered/recovered/acknowledged).
type AlertEvent struct {
	ID           uint64  `gorm:"column:id;primaryKey"`
	AlertRuleID  uint64  `gorm:"column:alert_rule_id"`
	RuleName     string  `gorm:"column:rule_name"`
	Metric       string  `gorm:"column:metric"`
	Severity     int     `gorm:"column:severity"`
	Status       string  `gorm:"column:status"`
	Value        float64 `gorm:"column:value"`
	Baseline     float64 `gorm:"column:baseline"`
	Threshold    float64 `gorm:"column:threshold"`
	Summary      string  `gorm:"column:summary"`
	StartTs      int64   `gorm:"column:start_ts"`
	LastTs       int64   `gorm:"column:last_ts"`
	EndTs        int64   `gorm:"column:end_ts"`
	NotifyTs     int64   `gorm:"column:notify_ts"`
	NotifyCnt    int64   `gorm:"column:notify_cnt"`
	NotifyResult string  `gorm:"column:notify_result"`
	CreatedAt    string  `gorm:"column:created_at"`
}

// TableName returns the v11 table name.
func (AlertEvent) TableName() string { return "alert_event" }
