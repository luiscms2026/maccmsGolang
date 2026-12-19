package update

import "time"

// timeLayout is the v11 datetime string format (PHP date('Y-m-d H:i:s')) used
// for every DATETIME column this slice owns. Production MySQL dialector is
// opened with parseTime=true, so the driver returns DATETIME as time.Time and
// database/sql re-formats it as RFC3339Nano when scanned into a string; the
// SQLite regression schema returns the bare v11 literal. parseDBTime accepts
// both, mirroring the schedule package's run-time handling.
const timeLayout = "2006-01-02 15:04:05"

// formatDBTime renders t in the v11 DATETIME string form (UTC).
func formatDBTime(t time.Time) string {
	return t.UTC().Format(timeLayout)
}

// parseDBTime parses a stored DATETIME value into time.Time, accepting the v11
// literal and RFC3339 forms; an unparseable value yields the zero time.
func parseDBTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{timeLayout, time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

// updateSiteStateRow is the `update_site_state` projection (v11 PK channel).
type updateSiteStateRow struct {
	Channel             string  `gorm:"column:channel;primaryKey"`
	HighestSequence     int64   `gorm:"column:highest_sequence"`
	LatestVersion       *string `gorm:"column:latest_version"`
	LatestSeverity      *string `gorm:"column:latest_severity"`
	LatestPublishedAt   *string `gorm:"column:latest_published_at"`
	LatestExpiresAt     *string `gorm:"column:latest_expires_at"`
	ManifestSHA256      *string `gorm:"column:manifest_sha256"`
	TrustDocSHA256      *string `gorm:"column:trust_doc_sha256"`
	TrustIssuedAt       *string `gorm:"column:trust_issued_at"`
	State               string  `gorm:"column:state"`
	StagedVersion       *string `gorm:"column:staged_version"`
	StagedSHA256        *string `gorm:"column:staged_sha256"`
	StagedAt            *string `gorm:"column:staged_at"`
	InstallTaskID       *string `gorm:"column:install_task_id"`
	LastCheckedAt       *string `gorm:"column:last_checked_at"`
	LastError           *string `gorm:"column:last_error"`
	AutoInstallSecurity int8    `gorm:"column:auto_install_security"`
	UpdatedAt           *string `gorm:"column:updated_at"`
}

// TableName pins the table to v11's update_site_state.
func (updateSiteStateRow) TableName() string { return "update_site_state" }

// updateTaskRow is the `update_task` projection.
type updateTaskRow struct {
	ID               uint64  `gorm:"column:id;primaryKey"`
	TaskID           string  `gorm:"column:task_id;uniqueIndex"`
	Action           string  `gorm:"column:action"`
	Channel          string  `gorm:"column:channel"`
	Version          string  `gorm:"column:version"`
	Sequence         int64   `gorm:"column:sequence"`
	ArtifactSHA256   string  `gorm:"column:artifact_sha256"`
	ManifestSHA256   string  `gorm:"column:manifest_sha256"`
	ManifestEnvelope string  `gorm:"column:manifest_envelope;type:text"`
	RequestedBy      int64   `gorm:"column:requested_by"`
	Deadline         string  `gorm:"column:deadline"`
	Nonce            string  `gorm:"column:nonce;uniqueIndex"`
	Status           string  `gorm:"column:status"`
	Attempts         int     `gorm:"column:attempts"`
	ClaimedBy        *string `gorm:"column:claimed_by"`
	ClaimedAt        *string `gorm:"column:claimed_at"`
	HeartbeatAt      *string `gorm:"column:heartbeat_at"`
	ErrorCode        *string `gorm:"column:error_code"`
	CreatedAt        string  `gorm:"column:created_at"`
	UpdatedAt        string  `gorm:"column:updated_at"`
	FinishedAt       *string `gorm:"column:finished_at"`
}

// TableName pins the table to v11's update_task.
func (updateTaskRow) TableName() string { return "update_task" }

// updateAuditRow is the `update_audit` projection.
type updateAuditRow struct {
	ID             uint64  `gorm:"column:id;primaryKey"`
	Event          string  `gorm:"column:event"`
	Actor          string  `gorm:"column:actor"`
	TaskID         *string `gorm:"column:task_id;index"`
	Version        *string `gorm:"column:version"`
	ManifestSHA256 *string `gorm:"column:manifest_sha256"`
	Result         string  `gorm:"column:result"`
	ErrorCode      *string `gorm:"column:error_code"`
	CreatedAt      string  `gorm:"column:created_at"`
}

// TableName pins the table to v11's update_audit.
func (updateAuditRow) TableName() string { return "update_audit" }
