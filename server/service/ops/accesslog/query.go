package accesslog

// Limits and defaults mirrored from v11. per_page caps differ per endpoint
// (AccessLogAdminListValidate 1..100, AdminUserAccessLogListValidate 1..200,
// AdminVisitListValidate 1..100); page is always >= 1.
const (
	// DefaultPerPage is the v11 default page size for all three list endpoints.
	DefaultPerPage = 20

	maxPerPageAccessLog     = 100
	maxPerPageUserAccessLog = 200
	maxPerPageVisit         = 100

	// AccessLogMaxRangeSeconds is v11 AccessLogService::MAX_RANGE_SECONDS: the
	// from..to window may span at most 7 days (access_log rows are PV-scale).
	AccessLogMaxRangeSeconds = 7 * 86400

	// MaxDeleteIDs is v11 BatchDeleteTarget::MAX_IDS: ids may hold 1..1000
	// positive integers.
	MaxDeleteIDs = 1000

	// DeleteBatchSize is the v11 all-delete chunk size (5000 rows per DELETE),
	// so one statement never locks the whole table.
	DeleteBatchSize = 5000
)

// userAccessLogActions is the v11 AdminUserAccessLogListValidate action
// whitelist (action.in:...).
var userAccessLogActions = []string{
	"login", "login_fail", "register", "play", "down", "fav", "want", "buy", "api_token", "comment",
}

// IsUserAccessLogAction reports whether a is a legal user_access_log.action.
func IsUserAccessLogAction(a string) bool {
	for _, s := range userAccessLogActions {
		if a == s {
			return true
		}
	}
	return false
}

// AccessLogQuery is the decoded GET /admin/access-logs query. Nil pointers mean
// "key absent"; empty strings mean "key present but empty" which v11 treats as
// absent for the filter. The single-field shape (method length, status_code
// range, is_admin, page/per_page) is enforced by DecodeAccessLogQuery; the
// from/to pairing + range rule is enforced by AccessLogService.List.
type AccessLogQuery struct {
	Method     string // optional; "" = no filter
	StatusCode *int   // optional; 100..599
	IsAdmin    *bool  // optional; 0/1
	From       string // optional; must pair with To
	To         string // optional; must pair with From
	Page       *int   // optional; default 1
	PerPage    *int   // optional; default 20, 1..100
}

// AccessLogFilter is the fully-resolved access_log filter the store consumes.
// Page/PerPage are concrete (defaults already applied); From/To are the raw
// date/datetime strings v11 passes to whereBetween.
type AccessLogFilter struct {
	Method     string
	StatusCode *int
	IsAdmin    *bool
	From       string // "" = no lower bound
	To         string // "" = no upper bound
	Page       int
	PerPage    int
}

// UserAccessLogQuery is the decoded GET /admin/user-access-logs query.
type UserAccessLogQuery struct {
	UserID     *int64 // optional; >= 0
	Action     string // optional; "" = no filter; must be in the whitelist
	IP         string // optional; LIKE %...% after trimming
	UserName   string // optional; LIKE %...% after trimming
	Anonymized *int   // optional; 0/1
	Page       *int
	PerPage    *int // 1..200
}

// UserAccessLogFilter is the resolved user_access_log filter the store
// consumes. IPLike/UserNameLike carry the already-trimmed+LIKE-escaped needle;
// the store applies the surrounding %...% wildcards (with ESCAPE '!' so the
// escaped % _ match literally).
type UserAccessLogFilter struct {
	UserID       *int64
	Action       string
	IPLike       string // "" = no filter
	UserNameLike string // "" = no filter
	Anonymized   *int
	Page         int
	PerPage      int
}

// VisitQuery is the decoded GET /admin/visits query. RefererSet distinguishes
// a referer key that is present-but-empty (v11 array_key_exists adds the
// http(s)://% prefix condition even for an empty referer) from an absent
// referer key (no filter at all).
type VisitQuery struct {
	UserID     *int64 // optional; > 0
	Days       *int   // optional; 0..36500
	Referer    string // optional; prefix match (scheme-stripped)
	RefererSet bool   // true when the referer key was present (even if empty)
	Page       *int
	PerPage    *int // 1..100
}

// VisitFilter is the resolved visit filter the store consumes. Since is the
// computed "N days ago 00:00:00" lower bound ("" = no filter); RefererBare is
// the scheme-stripped, LIKE-escaped referer the store matches with both
// http:// and https:// prefixes. RefererSet marks the filter active; when it
// is true and RefererBare is empty the filter matches every http(s)://
// referer (v11's `referer=` empty-string behaviour).
type VisitFilter struct {
	UserID      *int64
	Since       string // "Y-m-d H:i:s"; "" = no lower bound
	RefererBare string // "" = no filter (only meaningful when RefererSet)
	RefererSet  bool   // whether the referer prefix filter is active
	Page        int
	PerPage     int
}

// DeleteTarget is a validated batch-delete request for user_access_log/visit:
// exactly one of All (delete every row) or IDs (delete the given rows) is set.
// It is produced by DecodeDeleteTarget, which enforces the v11
// BatchDeleteTarget::parse shape (ids: 1..1000 positive integers, or
// all: true — never both, never neither).
type DeleteTarget struct {
	All bool    // true = delete all rows
	IDs []int64 // positive, de-duplicated, 1..1000 entries
}
