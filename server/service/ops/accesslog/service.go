package accesslog

import (
	"context"
	"strings"
	"time"
)

// ActiveBlockIDs resolves the active ip_block ids for a page of source IPs
// (v11 IpBlockService::activeBlockIdsFor, issue #699). The returned map is
// keyed by the IP string and maps to the active ip_block id; an IP absent from
// the map is not banned. A nil hook means no block data is available (every
// row is unbanned), which is how the slice runs before the IpBlockService is
// wired.
type ActiveBlockIDs func(ctx context.Context, ips []string) (map[string]int64, error)

// authorize resolves the permission boundary first, mirroring the
// notify/webpush slice. A nil authorizer or any non-nil Assert result (a
// denial, or a broken permission lookup) is treated as a deny — ErrForbidden
// (403) — so every List/Delete fails closed and a denied request never reaches
// the store.
func authorize(ctx context.Context, a Authorizer, perm Permission) error {
	if a == nil || a.Assert(ctx, perm) != nil {
		return ErrForbidden
	}
	return nil
}

// AccessLogService implements the v11 AccessLogService::adminList read-only
// query. It owns the cross-field from/to rule (paired + at most 7 days); the
// single-field shape is the decode layer's job. It exposes no update/delete —
// access_log is sampled, append-only and read-only. List checks
// access_log.read before any Store read.
type AccessLogService struct {
	store      Store
	authorizer Authorizer
}

// NewAccessLogService returns a read-only AccessLogService backed by store.
// A nil authorizer denies every request (default deny).
func NewAccessLogService(store Store, authorizer Authorizer) *AccessLogService {
	return &AccessLogService{store: store, authorizer: authorizer}
}

// List returns one page of access_log rows for q, newest first. It applies the
// page/per_page defaults (1/20), the method/status_code/is_admin filters and
// the from/to pairing + 7-day range rule. The permission check runs before the
// store read, so a denied request reads nothing.
func (s *AccessLogService) List(ctx context.Context, q AccessLogQuery) (Page[AccessLogRow], error) {
	if err := authorize(ctx, s.authorizer, PermAccessLogRead); err != nil {
		return Page[AccessLogRow]{}, err
	}
	page, perPage := pageParams(q.Page, q.PerPage)
	from, to, err := resolveAccessLogRange(q.From, q.To)
	if err != nil {
		return Page[AccessLogRow]{}, err
	}
	return s.store.ListAccessLogs(ctx, AccessLogFilter{
		Method:     q.Method,
		StatusCode: q.StatusCode,
		IsAdmin:    q.IsAdmin,
		From:       from,
		To:         to,
		Page:       page,
		PerPage:    perPage,
	})
}

// UserAccessLogService implements the v11 UserAccessLogAdminService list +
// delete. List checks security.read and Delete checks security.update before
// any Store access.
type UserAccessLogService struct {
	store          Store
	authorizer     Authorizer
	activeBlockIDs ActiveBlockIDs
}

// NewUserAccessLogService returns a UserAccessLogService backed by store.
// authorizer may be nil to deny every request; activeBlockIDs may be nil to
// run without the ip-block enrichment.
func NewUserAccessLogService(store Store, authorizer Authorizer, activeBlockIDs ActiveBlockIDs) *UserAccessLogService {
	return &UserAccessLogService{store: store, authorizer: authorizer, activeBlockIDs: activeBlockIDs}
}

// List returns one page of user_access_log rows for q, newest first, with each
// row enriched with is_banned/ip_block_id from the ActiveBlockIDs hook (one
// query per page, v11 issue #699). The permission check runs before the store
// read, so a denied request reads nothing.
func (s *UserAccessLogService) List(ctx context.Context, q UserAccessLogQuery) (Page[UserAccessLogRow], error) {
	if err := authorize(ctx, s.authorizer, PermUserAccessLogRead); err != nil {
		return Page[UserAccessLogRow]{}, err
	}
	page, perPage := pageParams(q.Page, q.PerPage)

	pg, err := s.store.ListUserAccessLogs(ctx, UserAccessLogFilter{
		UserID:       q.UserID,
		Action:       q.Action,
		IPLike:       likeNeedle(q.IP),
		UserNameLike: likeNeedle(q.UserName),
		Anonymized:   q.Anonymized,
		Page:         page,
		PerPage:      perPage,
	})
	if err != nil {
		return Page[UserAccessLogRow]{}, err
	}

	if s.activeBlockIDs != nil && len(pg.Items) > 0 {
		ips := make([]string, 0, len(pg.Items))
		for _, it := range pg.Items {
			ips = append(ips, it.IP)
		}
		blocked, err := s.activeBlockIDs(ctx, ips)
		if err != nil {
			return Page[UserAccessLogRow]{}, err
		}
		for i := range pg.Items {
			if id, ok := blocked[pg.Items[i].IP]; ok {
				pg.Items[i].IsBanned = true
				pg.Items[i].IPBlockID = &id
			}
		}
	}
	return pg, nil
}

// Delete physically deletes the rows named by target (v11
// UserAccessLogAdminService::delete) and returns the deleted count. The
// permission check (security.update) runs before the write, so a denied
// request deletes nothing.
func (s *UserAccessLogService) Delete(ctx context.Context, target DeleteTarget) (int, error) {
	if err := authorize(ctx, s.authorizer, PermUserAccessLogDelete); err != nil {
		return 0, err
	}
	return s.store.DeleteUserAccessLogs(ctx, target)
}

// VisitService implements the v11 VisitAdminService list + delete. List checks
// visit.read and Delete checks visit.delete before any Store access.
type VisitService struct {
	store      Store
	authorizer Authorizer
	now        func() time.Time
}

// NewVisitService returns a VisitService backed by store. authorizer may be
// nil to deny every request; now defaults to time.Now and is used only to
// resolve "days ago" to a concrete since bound.
func NewVisitService(store Store, authorizer Authorizer, now func() time.Time) *VisitService {
	if now == nil {
		now = time.Now
	}
	return &VisitService{store: store, authorizer: authorizer, now: now}
}

// List returns one page of visit rows for q, newest first, deriving each row's
// visit_mid (6 member / 11 guest) from user_id (v10 listData). The permission
// check runs before the store read, so a denied request reads nothing.
func (s *VisitService) List(ctx context.Context, q VisitQuery) (Page[VisitRow], error) {
	if err := authorize(ctx, s.authorizer, PermVisitRead); err != nil {
		return Page[VisitRow]{}, err
	}
	page, perPage := pageParams(q.Page, q.PerPage)

	since := ""
	if q.Days != nil {
		since = startOfDay(s.now()).AddDate(0, 0, -*q.Days).Format(DateTimeLayout)
	}

	refererBare := ""
	if q.RefererSet {
		refererBare = bareReferer(q.Referer)
	}

	pg, err := s.store.ListVisits(ctx, VisitFilter{
		UserID:      q.UserID,
		Since:       since,
		RefererBare: refererBare,
		RefererSet:  q.RefererSet,
		Page:        page,
		PerPage:     perPage,
	})
	if err != nil {
		return Page[VisitRow]{}, err
	}
	for i := range pg.Items {
		pg.Items[i].VisitMid = visitMid(pg.Items[i].UserID)
	}
	return pg, nil
}

// Delete physically deletes the rows named by target (v11
// VisitAdminService::delete) and returns the deleted count. The permission
// check (visit.delete) runs before the write, so a denied request deletes
// nothing.
func (s *VisitService) Delete(ctx context.Context, target DeleteTarget) (int, error) {
	if err := authorize(ctx, s.authorizer, PermVisitDelete); err != nil {
		return 0, err
	}
	return s.store.DeleteVisits(ctx, target)
}

// DateTimeLayout is the v11 date('Y-m-d H:i:s') layout used for the visit
// "days ago" since bound.
const DateTimeLayout = "2006-01-02 15:04:05"

// pageParams applies the v11 defaults: page 1, per_page DefaultPerPage.
func pageParams(page, perPage *int) (int, int) {
	p, pp := 1, DefaultPerPage
	if page != nil {
		p = *page
	}
	if perPage != nil {
		pp = *perPage
	}
	return p, pp
}

// resolveAccessLogRange enforces v11 AccessLogService::adminList from/to rule:
// from and to must be both present or both absent; both present must parse to
// timestamps with to >= from and a span of at most AccessLogMaxRangeSeconds.
// It returns the raw strings for the store's whereBetween, unchanged. The
// store compares created_at against these strings directly, so a date-only
// `to` bound is effectively midnight of that day (v11's whereBetween casts the
// string to a datetime) — rows later on the `to` day are excluded.
func resolveAccessLogRange(from, to string) (string, string, error) {
	hasFrom := from != ""
	hasTo := to != ""
	if hasFrom != hasTo {
		return "", "", ErrBadRange
	}
	if !hasFrom {
		return "", "", nil
	}

	fromTs, err := parseTime(from)
	if err != nil {
		return "", "", ErrBadRange
	}
	toTs, err := parseTime(to)
	if err != nil {
		return "", "", ErrBadRange
	}
	if toTs.Before(fromTs) {
		return "", "", ErrBadRange
	}
	if toTs.Sub(fromTs) > time.Duration(AccessLogMaxRangeSeconds)*time.Second {
		return "", "", ErrBadRange
	}
	return from, to, nil
}

// parseTime parses a date/datetime string the way this slice needs from/to to
// behave. v11 uses PHP strtotime (very permissive); this slice accepts the
// common date and datetime layouts instead — a deliberate, narrower grammar
// for a date-only query bound. Unparseable input is rejected (422), which is
// the same observable outcome as strtotime returning false.
func parseTime(s string) (time.Time, error) {
	for _, layout := range dateTimeLayouts {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, nil
		}
	}
	return time.Time{}, ErrBadRange
}

var dateTimeLayouts = []string{
	"2006-01-02 15:04:05",
	"2006-1-2 15:04:05",
	"2006/01/02 15:04:05",
	"2006/1/2 15:04:05",
	"2006-01-02",
	"2006-1-2",
	"2006/01/02",
	"2006/1/2",
	time.RFC3339,
	time.RFC3339Nano,
}

// likeNeedle trims s and, when non-empty, escapes the LIKE wildcards so they
// match literally (v11 UserAccessLogAdminService::list). Empty/whitespace
// returns "" (= no filter).
func likeNeedle(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	return escapeLike(s)
}

// escapeLike escapes the LIKE wildcards % and _ plus the escape character !
// (v11 escapes \ % _; this slice uses `!` as the explicit ESCAPE so the same
// literal semantics hold identically on MySQL and SQLite without the `ESCAPE
// '\'` string-literal ambiguity). With `!` as the escape char, backslash needs
// no escaping — it is matched as a plain literal by `LIKE ... ESCAPE '!'`.
func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `!`, `!!`)
	s = strings.ReplaceAll(s, `%`, `!%`)
	s = strings.ReplaceAll(s, `_`, `!_`)
	return s
}

// bareReferer strips one leading http:// or https:// scheme (case-insensitive)
// and trims whitespace, then LIKE-escapes the remainder (v11
// VisitAdminService::list). Empty input yields "" (the caller still marks the
// filter active via RefererSet, so an empty bare means "any http(s)://
// referer").
func bareReferer(referer string) string {
	bare := strings.TrimSpace(referer)
	bare = stripScheme(bare)
	return escapeLike(bare)
}

func stripScheme(s string) string {
	lower := strings.ToLower(s)
	for _, p := range []string{"https://", "http://"} {
		if strings.HasPrefix(lower, p) {
			return s[len(p):]
		}
	}
	return s
}

func startOfDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

// visitMid is v10 listData: a member (user_id != 0) is 6, a guest is 11.
func visitMid(userID int64) int {
	if userID == 0 {
		return 11
	}
	return 6
}
