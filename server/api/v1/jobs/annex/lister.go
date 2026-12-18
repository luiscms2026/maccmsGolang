// lister.go owns the index endpoint's pagination boundary: the ListFilter,
// the Lister interface, and the GormLister that queries the `annex` table with
// the v11 adminList filters. The full package documentation lives in annex.go.
package annex

import (
	"context"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
	"gorm.io/gorm"
)

// imageExts / mediaExts mirror v11 AnnexService::TYPE_IMAGE_EXTS /
// TYPE_MEDIA_EXTS — the two known extension classes the index `type` filter
// classifies by; `file` is everything outside both.
var (
	imageExts = []string{"jpg", "jpeg", "png", "gif", "webp"}
	mediaExts = []string{"rm", "rmvb", "avi", "mkv", "mp4", "mp3"}
)

// createdLayout is the annex.created_at datetime format (PHP date('Y-m-d H:i:s')).
const createdLayout = "2006-01-02 15:04:05"

// ListFilter carries the GET /admin/annexes index filters (v11
// Annex::index / AnnexService::adminList). Each field is nil when the caller
// did not filter on it.
type ListFilter struct {
	// MID is the reference-source module filter (mid = ?). The handler
	// validates it against the AnnexMid whitelist, so it is never MidNone.
	MID *int32
	// RID is the reference-source record id filter (rid = ?), positive.
	RID *int64
	// Ext is the extension filter (ext = ?), ≤8 chars.
	Ext *string
	// Referenced filters by "has any reference": true → mid IS NOT NULL,
	// false → mid IS NULL (v11 whereNotNull/whereNull('mid')).
	Referenced *bool
	// Keyword is the path/original_name fuzzy filter (v11 whereLike,
	// `%`/`_`/`\` matched literally).
	Keyword *string
	// Type classifies by extension: image|media|file (v11
	// AnnexService::TYPE_IMAGE_EXTS / TYPE_MEDIA_EXTS / else).
	Type *string
}

// Lister is the paginated-list boundary for the index endpoint. The
// service/jobs/annex Store has no mid/rid paginated list method, so this
// adapter owns the pagination query (task "Store 缺列表方法时在本包适配器内补
// 分页查询"). GormLister implements it in production; tests use SQLite or a
// synthetic lister.
type Lister interface {
	List(ctx context.Context, f ListFilter, page, perPage int) ([]annex.Record, int64, error)
}

// annexRow is the GORM scan shape of the `annex` table used by the list query.
// The nullable v11 columns (hash/mid/rid/created_at) are pointers so the
// projection can fold SQL NULL back to the Go zero values, matching the
// service/jobs/annex GormStore mapping.
type annexRow struct {
	ID           int64   `gorm:"column:id"`
	Disk         string  `gorm:"column:disk"`
	Path         string  `gorm:"column:path"`
	Hash         *string `gorm:"column:hash"`
	Size         int64   `gorm:"column:size"`
	MIME         string  `gorm:"column:mime"`
	Ext          string  `gorm:"column:ext"`
	OriginalName string  `gorm:"column:original_name"`
	MID          *int32  `gorm:"column:mid"`
	RID          *int64  `gorm:"column:rid"`
	CreatedAt    *string `gorm:"column:created_at"`
}

// TableName pins the model to the v11 annex table name.
func (annexRow) TableName() string { return "annex" }

// GormLister adapts Lister to a *gorm.DB over the `annex` table. It only
// reads; the table is created by the versioned migration (service/jobs/annex
// migrations.go), never AutoMigrate.
type GormLister struct {
	db *gorm.DB
}

// NewGormLister returns a GormLister backed by db.
func NewGormLister(db *gorm.DB) *GormLister { return &GormLister{db: db} }

// Compile-time proof that GormLister satisfies the Lister interface.
var _ Lister = (*GormLister)(nil)

// List implements Lister: count then select the page (id descending, v11
// adminList order('id','desc')->page()), applying the mid/rid/ext/referenced/
// keyword/type filters. It returns an empty (non-nil) slice when no rows match.
func (l *GormLister) List(ctx context.Context, f ListFilter, page, perPage int) ([]annex.Record, int64, error) {
	var total int64
	if err := l.applyFilters(l.db.WithContext(ctx).Model(&annexRow{}), f).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var rows []annexRow
	if err := l.applyFilters(l.db.WithContext(ctx).Model(&annexRow{}), f).
		Order("id DESC").
		Offset((page - 1) * perPage).
		Limit(perPage).
		Find(&rows).Error; err != nil {
		return nil, 0, err
	}

	out := make([]annex.Record, 0, len(rows))
	for i := range rows {
		out = append(out, rows[i].toRecord())
	}
	return out, total, nil
}

// applyFilters adds the v11 adminList WHERE clauses for the non-nil filters.
func (l *GormLister) applyFilters(q *gorm.DB, f ListFilter) *gorm.DB {
	if f.MID != nil {
		q = q.Where("mid = ?", *f.MID)
	}
	if f.RID != nil {
		q = q.Where("rid = ?", *f.RID)
	}
	if f.Ext != nil {
		q = q.Where("ext = ?", *f.Ext)
	}
	if f.Referenced != nil {
		if *f.Referenced {
			q = q.Where("mid IS NOT NULL")
		} else {
			q = q.Where("mid IS NULL")
		}
	}
	if f.Keyword != nil {
		like := "%" + escapeLike(*f.Keyword) + "%"
		q = q.Where("(path LIKE ? ESCAPE '!' OR original_name LIKE ? ESCAPE '!')", like, like)
	}
	if f.Type != nil {
		switch *f.Type {
		case "image":
			q = q.Where("ext IN ?", imageExts)
		case "media":
			q = q.Where("ext IN ?", mediaExts)
		case "file":
			known := append(append([]string{}, imageExts...), mediaExts...)
			q = q.Where("ext NOT IN ?", known)
		}
	}
	return q
}

// toRecord projects a stored annexRow into the domain Record, folding SQL NULL
// (hash/mid/rid/created_at) back to the Go zero values.
func (r annexRow) toRecord() annex.Record {
	rec := annex.Record{
		ID:           r.ID,
		Disk:         r.Disk,
		Path:         r.Path,
		Size:         r.Size,
		MIME:         r.MIME,
		Ext:          r.Ext,
		OriginalName: r.OriginalName,
	}
	if r.Hash != nil {
		rec.Hash = *r.Hash
	}
	if r.MID != nil {
		rec.MID = *r.MID
	}
	if r.RID != nil {
		rec.RID = *r.RID
	}
	if r.CreatedAt != nil {
		rec.CreatedAt = parseAnnexTime(*r.CreatedAt)
	}
	return rec
}

// escapeLike escapes the MySQL/SQLite LIKE wildcards so `%`/`_`/`!` match
// literally (v11 addcslashes($keyword, '%_\\') literal-match intent). The query
// issues an explicit ESCAPE '!' clause, which is portable across MySQL 8.4 and
// SQLite: MySQL 8.4 treats `\` as an escape inside string literals, so
// `LIKE ? ESCAPE '\'` is a 1064 syntax error, while `!` is unambiguous in both
// dialects and a literal backslash then needs no escaping (the same convention
// as service/search/rebuild, ops/accesslog, ops/audit and vod/auditrule).
func escapeLike(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 4)
	for _, r := range s {
		if r == '%' || r == '_' || r == '!' {
			b.WriteByte('!')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// parseAnnexTime parses one annex.created_at value read from the store. It
// accepts the v11 'Y-m-d H:i:s' literal (the SQLite regression schema returns
// that bare string) and the RFC3339/RFC3339Nano text database/sql produces when
// a parseTime=true MySQL dialector scans a DATETIME into a string column. An
// empty or unparseable value returns the zero time.
func parseAnnexTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{createdLayout, time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}
