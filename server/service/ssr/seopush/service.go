package seopush

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// QuotaProvider reads the current seo.daily_quota (v11 reads it fresh on every
// register/registerBatch call; config.seo.daily_quota).
type QuotaProvider interface {
	DailyQuota(ctx context.Context) (int, error)
}

// StaticQuota returns a fixed quota (test/dev convenience).
func StaticQuota(n int) QuotaProvider { return staticQuota(n) }

type staticQuota int

func (s staticQuota) DailyQuota(context.Context) (int, error) { return int(s), nil }

// Target is one fan-out target resolved for the batch path (v11
// resolvePushTargets): the site's canonical domain + scheme. SiteID is nil for
// the default site.
type Target struct {
	SiteID *int64
	Domain string
	Scheme string
}

// TargetResolver resolves the batch fan-out targets (default site + enabled
// site rows with their canonical domain/scheme; v11 resolvePushTargets). An
// empty result means "no usable domain resolved" → the service maps it to
// validation_failed, matching v11.
type TargetResolver interface {
	Resolve(ctx context.Context) ([]Target, error)
}

// ContentRow is one content row the batch path pushes (v11 select id, en).
type ContentRow struct {
	ID int64
	En *string
}

// ContentListOptions is the enumeration filter for the batch path (v11
// registerBatch rowsQuery: status=1 AND recycled_at IS NULL, scope window,
// optional ids, page/limit, order id asc). From/To are the server-local
// calendar-day window used by scope=today/today_added.
type ContentListOptions struct {
	Scope string
	From  time.Time
	To    time.Time
	IDs   []int64
	Page  int
	Limit int
}

// ContentLister enumerates the published, unrecycled content rows for a module
// (v11 registerBatch rowsQuery). The production implementation reads the seven
// content tables and applies the TypeVisibility disabled-category exclusion.
type ContentLister interface {
	List(ctx context.Context, module string, opt ContentListOptions) ([]ContentRow, error)
}

// URLBuilder builds the absolute push URL for a content row on a target (v11:
// scheme://authorityFor(domain) + install_dir + urlRuleService.build(...)).
// A non-nil error means the row cannot be represented as a URL and is skipped.
type URLBuilder interface {
	Build(ctx context.Context, scheme, domain, module string, row ContentRow) (string, error)
}

// Service implements the D05 SEO push slice: Register (single), RegisterBatch,
// Detail and List. It owns no network I/O — every push leaves through the
// injected Queue boundary.
type Service struct {
	store   Store
	queue   Queue
	quota   QuotaProvider
	targets TargetResolver
	content ContentLister
	urls    URLBuilder
	now     func() time.Time
}

// New returns a Service backed by the given dependencies. targets/content/urls
// are only used by RegisterBatch; pass nil if only the single-register /
// list / detail slice is needed.
func New(store Store, queue Queue, quota QuotaProvider, targets TargetResolver, content ContentLister, urls URLBuilder) *Service {
	return &Service{
		store:   store,
		queue:   queue,
		quota:   quota,
		targets: targets,
		content: content,
		urls:    urls,
		now:     time.Now,
	}
}

// RegisterInput is the POST /admin/seo-push body (v11 ALLOWED_CREATE_KEYS
// = endpoint, url).
type RegisterInput struct {
	Endpoint string
	URL      string
}

// BatchInput is the POST /admin/seo-push/batch body (v11 ALLOWED_BATCH_KEYS
// = endpoint, module, scope, limit, page, ids, all_pages).
type BatchInput struct {
	Endpoint string  `json:"endpoint"`
	Module   string  `json:"module"`
	Scope    string  `json:"scope"`
	Limit    int     `json:"limit"`
	Page     int     `json:"page"`
	IDs      []int64 `json:"ids,omitempty"`
	AllPages bool    `json:"all_pages"`
}

// ListInput is the GET /admin/seo-push query (v11 ALLOWED_LIST_KEYS =
// page, per_page, status, endpoint).
type ListInput struct {
	Page     int
	PerPage  int
	Status   string // optional: "" | queued | done | failed
	Endpoint string // optional: "" | a registered endpoint code
}

// TaskView is the public task shape returned by Register/Detail/List. It
// mirrors v11 SeoPushService::format(): status is the label string, timestamps
// are "2006-01-02 15:04:05", and nullable columns are pointers.
type TaskView struct {
	ID             int64   `json:"id"`
	Endpoint       string  `json:"endpoint"`
	URL            string  `json:"url"`
	Domain         string  `json:"domain"`
	Status         string  `json:"status"`
	ResponseStatus *int    `json:"response_status"`
	ErrorCode      *string `json:"error_code"`
	ErrorMessage   *string `json:"error_message"`
	CreatedAt      string  `json:"created_at"`
	UpdatedAt      string  `json:"updated_at"`
}

// SiteResult is one fan-out target's batch outcome.
type SiteResult struct {
	SiteID    *int64 `json:"site_id"`
	Domain    string `json:"domain"`
	Accepted  int    `json:"accepted"`
	Skipped   int    `json:"skipped"`
	QuotaLeft int    `json:"quota_left"`
}

// BatchResult is the POST /admin/seo-push/batch response body (v11
// SeoPushBatchResult). Accepted/Skipped are the all-site totals; QuotaLeft is
// sites[0]'s value (the default site in the single-target case, matching the
// pre-multi-site shape byte-for-byte).
type BatchResult struct {
	Accepted  int          `json:"accepted"`
	Skipped   int          `json:"skipped"`
	QuotaLeft int          `json:"quota_left"`
	Sites     []SiteResult `json:"sites"`
	NextPage  *int         `json:"next_page"`
}

// QuotaUsage is the read-only daily-quota snapshot (v11 quotaUsage).
type QuotaUsage struct {
	DailyQuota int `json:"daily_quota"`
	UsedToday  int `json:"used_today"`
	Remaining  int `json:"remaining"`
}

// ListResult is the GET /admin/seo-push response body (items + pagination
// totals + quota snapshot).
type ListResult struct {
	Items []TaskView `json:"items"`
	Total int64      `json:"total"`
	Quota QuotaUsage `json:"quota"`
}

// Register registers one push task (v11 SeoPushService::register): validate
// endpoint/url, check the per-domain daily quota (429 too_many_requests when
// exhausted, no row, no enqueue), insert one queued row, then enqueue a
// seo.push job through the Queue boundary. It returns the formatted task.
func (s *Service) Register(ctx context.Context, in RegisterInput, adminID *int64) (TaskView, error) {
	endpoint := in.Endpoint
	if !IsRegisteredEndpoint(endpoint) {
		return TaskView{}, ErrValidationFailed
	}
	rawURL := strings.TrimSpace(in.URL)
	if !validPushURL(rawURL) {
		return TaskView{}, ErrValidationFailed
	}
	domain := pushDomain(rawURL)

	quota, err := s.quota.DailyQuota(ctx)
	if err != nil {
		return TaskView{}, err
	}

	row, err := s.store.RegisterTask(ctx, NewTask{
		Endpoint: endpoint,
		URL:      rawURL,
		Domain:   domain,
		AdminID:  adminID,
	}, quota, s.now())
	if err != nil {
		return TaskView{}, err
	}

	if err := s.enqueuePush(ctx, row.ID); err != nil {
		return TaskView{}, err
	}
	return format(row), nil
}

// RegisterBatch registers a batch of push tasks (v11 registerBatch): validate,
// resolve fan-out targets, enumerate the module's published rows, build and
// validate each URL per target, then insert under each target's own domain
// quota — over-quota rows are counted as skipped, never an error (deliberately
// different from the single register's 429). Each accepted row is then
// enqueued on seo.push. all_pages relays the next page when the current page
// is full and quota remains.
func (s *Service) RegisterBatch(ctx context.Context, in BatchInput, adminID *int64) (BatchResult, error) {
	if !IsRegisteredEndpoint(in.Endpoint) {
		return BatchResult{}, ErrValidationFailed
	}
	if !containsString(BatchModules, in.Module) {
		return BatchResult{}, ErrValidationFailed
	}
	scope := in.Scope
	if scope == "" {
		scope = "all"
	}
	if !containsString(BatchScopes, scope) {
		return BatchResult{}, ErrValidationFailed
	}
	if in.IDs != nil {
		if len(in.IDs) == 0 || len(in.IDs) > BatchMaxIDs {
			return BatchResult{}, ErrValidationFailed
		}
		for _, id := range in.IDs {
			if id < 1 {
				return BatchResult{}, ErrValidationFailed
			}
		}
	}
	page := in.Page
	if page == 0 {
		page = 1
	}
	if page < 1 {
		return BatchResult{}, ErrValidationFailed
	}
	limit := in.Limit
	if limit == 0 {
		limit = BatchDefaultLimit
	}
	if limit < 1 || limit > BatchMaxLimit {
		return BatchResult{}, ErrValidationFailed
	}

	resolved, err := s.targets.Resolve(ctx)
	if err != nil {
		return BatchResult{}, err
	}
	if len(resolved) == 0 {
		return BatchResult{}, ErrValidationFailed
	}

	now := s.now()
	from, to := todayRange(now)

	rows, err := s.content.List(ctx, in.Module, ContentListOptions{
		Scope: scope,
		From:  from,
		To:    to,
		IDs:   in.IDs,
		Page:  page,
		Limit: limit,
	})
	if err != nil {
		return BatchResult{}, err
	}

	quota, err := s.quota.DailyQuota(ctx)
	if err != nil {
		return BatchResult{}, err
	}

	if len(rows) == 0 {
		// No content to push: per-target quota_left is computed unlocked
		// (read-only, no row written), exactly as v11 domainQuotaLeftUnlocked.
		sites := make([]SiteResult, len(resolved))
		for i, t := range resolved {
			used, err := s.store.CountToday(ctx, t.Domain, from, to)
			if err != nil {
				return BatchResult{}, err
			}
			sites[i] = SiteResult{
				SiteID:    t.SiteID,
				Domain:    t.Domain,
				QuotaLeft: maxInt(0, quota-int(used)),
			}
		}
		return BatchResult{QuotaLeft: sites[0].QuotaLeft, Sites: sites}, nil
	}

	// Build + validate the per-target URLs first (v11 builds inside the
	// transaction, but URL building is pure and its skip semantics are
	// identical whether it runs before or after the quota check).
	targets := make([]BatchTarget, len(resolved))
	invalidBySite := make([]int, len(resolved))
	for i, t := range resolved {
		bt := BatchTarget{SiteID: t.SiteID, Domain: t.Domain}
		invalid := 0
		for _, row := range rows {
			u, err := s.urls.Build(ctx, t.Scheme, t.Domain, in.Module, row)
			if err != nil {
				invalid++
				continue
			}
			if !validPushURL(u) {
				invalid++
				continue
			}
			bt.URLs = append(bt.URLs, u)
		}
		targets[i] = bt
		invalidBySite[i] = invalid
	}

	accepted, batchSites, err := s.store.RegisterBatch(ctx, targets, in.Endpoint, adminID, quota, now)
	if err != nil {
		return BatchResult{}, err
	}

	for _, row := range accepted {
		if err := s.enqueuePush(ctx, row.ID); err != nil {
			return BatchResult{}, err
		}
	}

	sites := make([]SiteResult, len(resolved))
	totalAccepted, totalSkipped, sumQuotaLeft := 0, 0, 0
	for i := range resolved {
		sites[i] = SiteResult{
			SiteID:    resolved[i].SiteID,
			Domain:    resolved[i].Domain,
			Accepted:  batchSites[i].Accepted,
			Skipped:   invalidBySite[i] + batchSites[i].Skipped,
			QuotaLeft: batchSites[i].QuotaLeft,
		}
		totalAccepted += sites[i].Accepted
		totalSkipped += sites[i].Skipped
		sumQuotaLeft += sites[i].QuotaLeft
	}

	var nextPage *int
	if in.AllPages && len(rows) == limit && sumQuotaLeft > 0 {
		np := page + 1
		nextPage = &np
		next := in
		next.Page = np
		next.AllPages = true
		if err := s.enqueueBatchPage(ctx, next, adminID); err != nil {
			return BatchResult{}, err
		}
	}

	return BatchResult{
		Accepted:  totalAccepted,
		Skipped:   totalSkipped,
		QuotaLeft: sites[0].QuotaLeft,
		Sites:     sites,
		NextPage:  nextPage,
	}, nil
}

// Detail returns one task by id, or ErrNotFound (404) when it does not exist.
func (s *Service) Detail(ctx context.Context, id int64) (TaskView, error) {
	row, err := s.store.FindTask(ctx, id)
	if err != nil {
		return TaskView{}, err
	}
	if row == nil {
		return TaskView{}, ErrNotFound
	}
	return format(*row), nil
}

// List returns one page of tasks (id desc) with optional status/endpoint
// filters, plus the read-only daily-quota snapshot (v11 SeoPushService::list).
func (s *Service) List(ctx context.Context, in ListInput) (ListResult, error) {
	page := in.Page
	if page == 0 {
		page = 1
	}
	perPage := in.PerPage
	if perPage == 0 {
		perPage = 20
	}
	if page < 1 || page > pageMax {
		return ListResult{}, ErrValidationFailed
	}
	if perPage < 1 || perPage > perPageMax {
		return ListResult{}, ErrValidationFailed
	}

	var status *Status
	if in.Status != "" {
		st, ok := ParseStatusLabel(in.Status)
		if !ok {
			return ListResult{}, ErrValidationFailed
		}
		status = &st
	}
	if in.Endpoint != "" && !IsRegisteredEndpoint(in.Endpoint) {
		return ListResult{}, ErrValidationFailed
	}

	rows, total, err := s.store.ListTasks(ctx, page, perPage, status, in.Endpoint)
	if err != nil {
		return ListResult{}, err
	}

	now := s.now()
	from, to := todayRange(now)
	used, err := s.store.CountTodayAll(ctx, from, to)
	if err != nil {
		return ListResult{}, err
	}
	quota, err := s.quota.DailyQuota(ctx)
	if err != nil {
		return ListResult{}, err
	}

	items := make([]TaskView, len(rows))
	for i, r := range rows {
		items[i] = format(r)
	}
	return ListResult{
		Items: items,
		Total: total,
		Quota: QuotaUsage{
			DailyQuota: quota,
			UsedToday:  int(used),
			Remaining:  maxInt(0, quota-int(used)),
		},
	}, nil
}

// enqueuePush marshals and enqueues one {task_id} seo.push job.
func (s *Service) enqueuePush(ctx context.Context, taskID int64) error {
	payload, err := json.Marshal(PushPayload{TaskID: taskID})
	if err != nil {
		return err
	}
	return s.queue.Push(ctx, QueueName, payload)
}

// enqueueBatchPage marshals and enqueues one {batch, admin_id} seo.push relay
// job (v11 BatchPageJob, issue #709).
func (s *Service) enqueueBatchPage(ctx context.Context, in BatchInput, adminID *int64) error {
	payload, err := json.Marshal(BatchPagePayload{Batch: in, AdminID: adminID})
	if err != nil {
		return err
	}
	return s.queue.Push(ctx, QueueName, payload)
}

// format converts a stored row to the public TaskView (v11 format()).
// error_message is returned verbatim; read-path credential redaction
// (v11 redactQueryCredentials/CredentialMask) is the shared util + D16 worker
// concern and is wired by the integrator, not this slice.
func format(row Task) TaskView {
	v := TaskView{
		ID:             row.ID,
		Endpoint:       row.Endpoint,
		URL:            row.URL,
		Domain:         row.Domain,
		Status:         row.Status.Label(),
		ResponseStatus: row.ResponseStatus,
		CreatedAt:      row.CreatedAt.Format(TimeLayout),
		UpdatedAt:      row.UpdatedAt.Format(TimeLayout),
	}
	if row.ErrorCode != "" {
		code := row.ErrorCode
		v.ErrorCode = &code
	}
	if row.ErrorMessage != nil {
		v.ErrorMessage = row.ErrorMessage
	}
	return v
}

// urlSchemeRe mirrors v11 assertValidPushUrl's `#^https?://\S+$#Di` — scheme
// (case-insensitive, the `i` flag) followed by one or more non-whitespace
// characters.
var urlSchemeRe = regexp.MustCompile(`(?i)^https?://\S+$`)

// validPushURL ports v11 SeoPushService::assertValidPushUrl: non-empty,
// <= URLMaxLength runes, no FormatCharGuard-disallowed characters, an
// http(s):// prefix with no whitespace, and parseable with a host.
func validPushURL(s string) bool {
	if s == "" {
		return false
	}
	if utf8.RuneCountInString(s) > URLMaxLength {
		return false
	}
	if hasDisallowedChar(s) {
		return false
	}
	if !urlSchemeRe.MatchString(s) {
		return false
	}
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	if (!strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https")) || u.Host == "" {
		return false
	}
	return true
}

// pushDomain returns the normalized per-domain quota bucket for a push URL:
// lowercase parse_url(host) (v11 register: strtolower(parse_url(url,
// PHP_URL_HOST))). A URL that fails to parse yields "" (the "unknown domain"
// bucket, same as v11).
func pushDomain(s string) string {
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// hasDisallowedChar is the single-line port of v11 FormatCharGuard::PATTERN:
// ASCII controls (\x00-\x1F) and DEL (\x7F), Unicode line/paragraph
// separators U+2028/U+2029, and the Unicode Cf (Format) category — except the
// three allowed code points U+200C (ZWNJ), U+200D (ZWJ) and U+00AD (soft
// hyphen).
func hasDisallowedChar(s string) bool {
	for _, r := range s {
		if r <= 0x1F || r == 0x7F {
			return true
		}
		if r == 0x2028 || r == 0x2029 {
			return true
		}
		if r == 0x200C || r == 0x200D || r == 0x00AD {
			continue
		}
		if unicode.In(r, unicode.Cf) {
			return true
		}
	}
	return false
}
