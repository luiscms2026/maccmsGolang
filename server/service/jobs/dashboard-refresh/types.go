package dashboardrefresh

// The result shapes below are the JSON snapshots written to Valkey by the
// refresh command and read (zero-computation) by the HTTP endpoints. Field
// names and null-vs-zero semantics mirror v11 DashboardSummaryService::refresh
// and DashboardTrendsService::refresh exactly, so the read side can tell
// "no data yet / unavailable" (null, available=false) from "a real zero"
// (value 0, available=true).

// CountMetric is a scalar count with an availability flag (v11
// {value, available}).
type CountMetric struct {
	Value     int64 `json:"value"`
	Available bool  `json:"available"`
}

// MemberSummary is the member total/new_today pair (v11 member block).
type MemberSummary struct {
	Total    CountMetric `json:"total"`
	NewToday CountMetric `json:"new_today"`
}

// QueueBacklogSummary is the queue-backlog block (v11 queue_backlog):
// connections is nil when unavailable.
type QueueBacklogSummary struct {
	Available   bool                      `json:"available"`
	Connections map[string]map[string]int `json:"connections"`
}

// ObjectStorageSummary is the object-storage usage block (v11 object_storage).
type ObjectStorageSummary struct {
	Available   bool   `json:"available"`
	ObjectCount *int64 `json:"object_count"`
	Bytes       *int64 `json:"bytes"`
	Approximate *bool  `json:"approximate"`
}

// Summary is the dashboard summary snapshot (v11 DashboardSummaryService::
// refresh return shape). Meili is a raw JSON object ({"available":…, …status})
// because the Meilisearch status field set is owned by the 04-search probe.
type Summary struct {
	GeneratedAt    string                 `json:"generated_at"`
	ContentCounts  map[string]CountMetric `json:"content_counts"`
	Member         MemberSummary          `json:"member"`
	QueueBacklog   QueueBacklogSummary    `json:"queue_backlog"`
	CollectRunning CountMetric            `json:"collect_running"`
	Meili          map[string]any         `json:"meili"`
	ObjectStorage  ObjectStorageSummary   `json:"object_storage"`
}

// UsersBlock is the trends users block; Total/Active are nil when unavailable.
type UsersBlock struct {
	Available bool   `json:"available"`
	Total     *int64 `json:"total,omitempty"`
	Active    *int64 `json:"active,omitempty"`
}

// DayCount is one zero-filled daily count point (registrations / content_added).
type DayCount struct {
	Date  string `json:"date"`
	Count int64  `json:"count"`
}

// RegBlock is the trends registrations block.
type RegBlock struct {
	Available          bool       `json:"available"`
	TodayChangePercent *float64   `json:"today_change_percent,omitempty"`
	Daily              []DayCount `json:"daily,omitempty"`
}

// DayAmount is one zero-filled daily amount point (payments).
type DayAmount struct {
	Date   string `json:"date"`
	Amount string `json:"amount"`
}

// PaymentsBlock is the trends payments block.
type PaymentsBlock struct {
	Available   bool        `json:"available"`
	TodayAmount *string     `json:"today_amount,omitempty"`
	Daily       []DayAmount `json:"daily,omitempty"`
}

// ContentBlock is the trends content_added block (vod/art/manga).
type ContentBlock struct {
	Available bool       `json:"available"`
	Vod       []DayCount `json:"vod,omitempty"`
	Art       []DayCount `json:"art,omitempty"`
	Manga     []DayCount `json:"manga,omitempty"`
}

// TrafficDay is one daily traffic point; each counter is null when metric_day
// has no aggregated row for that date (v11 "缺汇总与真的零请求不同").
type TrafficDay struct {
	Date        string `json:"date"`
	HTTPRequest *int64 `json:"http_request"`
	HTTPError   *int64 `json:"http_error"`
	QueueJob    *int64 `json:"queue_job"`
}

// TrafficBlock is the trends traffic block.
type TrafficBlock struct {
	Available bool         `json:"available"`
	Daily     []TrafficDay `json:"daily,omitempty"`
}

// PeakDay is one daily resource-peak point (null when no aggregated row).
type PeakDay struct {
	Date            string   `json:"date"`
	HostCPUPercent  *float64 `json:"host_cpu_percent"`
	HostMemPercent  *float64 `json:"host_mem_percent"`
	HostDiskPercent *float64 `json:"host_disk_percent"`
}

// PeakBlock is the trends resource_peaks block.
type PeakBlock struct {
	Available bool      `json:"available"`
	Daily     []PeakDay `json:"daily,omitempty"`
}

// Trends is the dashboard trends snapshot (v11 DashboardTrendsService::
// refresh return shape).
type Trends struct {
	GeneratedAt   string        `json:"generated_at"`
	WindowDays    int           `json:"window_days"`
	Users         UsersBlock    `json:"users"`
	Registrations RegBlock      `json:"registrations"`
	Payments      PaymentsBlock `json:"payments"`
	ContentAdded  ContentBlock  `json:"content_added"`
	Traffic       TrafficBlock  `json:"traffic"`
	ResourcePeaks PeakBlock     `json:"resource_peaks"`
}
