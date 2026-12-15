// Package t50 is the wave-6 integration slice that cross-package verifies the
// read-only module server/service/collect/cj by wiring its pure list-page
// range/count boundaries onto a real persisted cj_node row and driving them
// through the save/preview call surface an integrator would use
// (docs/reference/domains/10-collect.md G6: 节点 source_type=1 序号页区间超
// 10000 页保存时 422 — MAX_LIST_PAGES).
//
// It owns only the call-point wiring v11 CjNodeService
// (app/common/service/cj/CjNodeService.php) performs around the pure
// CjRuleEngine / MAX_LIST_PAGES guard: the source_type allow-list, the
// pagesize/par_num bounds, the MAX_LIST_PAGES count check at save and
// preview, the "re-check only when the submitted patch touches
// source_type/pagesize_start/pagesize_end/par_num" rule (migrated historical
// nodes that are only renamed do not 422), and the startUrlFetch fan-out read
// from a persisted row. The boundary math itself stays in service/collect/cj
// (AssertListPageCount, BuildListPageURLs); no rule is re-modeled here.
//
// Out of scope / 待联调 (reported, not fabricated):
//
//   - HTTP routes, permissions and the 422 error-code mapping
//     (ErrListPagesOverLimit → cj.list_pages_over_limit);
//   - the three-stage cj.url/cj.content/cj.publish dispatch and the
//     cj_history md5 fingerprint dedupe (sibling slices w6/t49 and later);
//   - the full cj_node CRUD validation (mid/source_charset/url_page
//     strictUint guards, coll_order, cut/html rules) and the
//     DeadlockRetry + row-lock transaction (v11 lock(true)) — this slice
//     models only the columns the list-page boundary touches.
package t50

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/cj"
	"gorm.io/gorm"
)

// nodeRow is the GORM projection of the cj_node columns this slice touches
// (database/migrations/20260910000012_create_collect_tables.php:35). It omits
// mid/source_charset/coll_order and every extraction-rule column because the
// list-page range/count boundary never reads or writes them. The real column
// widths (id smallint unsigned, source_type/par_num tinyint unsigned,
// pagesize_start smallint unsigned, pagesize_end mediumint unsigned) are
// represented by the corresponding unsigned Go widths; fixtures stay far below
// the limits.
type nodeRow struct {
	ID            uint16 `gorm:"column:id;primaryKey;autoIncrement"`
	SourceType    uint8  `gorm:"column:source_type"`
	URLPage       string `gorm:"column:url_page"`
	PagesizeStart uint32 `gorm:"column:pagesize_start"`
	PagesizeEnd   uint32 `gorm:"column:pagesize_end"`
	ParNum        uint8  `gorm:"column:par_num"`
}

// TableName pins the cj_node table name.
func (nodeRow) TableName() string { return "cj_node" }

// Node is the list-page-relevant subset of a persisted cj_node row.
type Node struct {
	ID            uint16
	SourceType    cj.SourceType
	URLPage       string
	PagesizeStart int
	PagesizeEnd   int
	ParNum        int
}

// config returns the cj.ListPageConfig view of a persisted row.
func (r nodeRow) config() cj.ListPageConfig {
	return cj.ListPageConfig{
		SourceType:    cj.SourceType(r.SourceType),
		URLPage:       r.URLPage,
		PagesizeStart: int(r.PagesizeStart),
		PagesizeEnd:   int(r.PagesizeEnd),
		ParNum:        int(r.ParNum),
	}
}

// node returns the service-facing view of a persisted row.
func (r nodeRow) node() *Node {
	return &Node{
		ID:            r.ID,
		SourceType:    cj.SourceType(r.SourceType),
		URLPage:       r.URLPage,
		PagesizeStart: int(r.PagesizeStart),
		PagesizeEnd:   int(r.PagesizeEnd),
		ParNum:        int(r.ParNum),
	}
}

// toRow converts a config into a persisted row (ID is assigned by the DB).
func toRow(cfg cj.ListPageConfig) nodeRow {
	return nodeRow{
		SourceType:    uint8(cfg.SourceType),
		URLPage:       cfg.URLPage,
		PagesizeStart: uint32(cfg.PagesizeStart),
		PagesizeEnd:   uint32(cfg.PagesizeEnd),
		ParNum:        uint8(cfg.ParNum),
	}
}

// NodePatch is a partial update; a nil field is left untouched, mirroring the
// v11 "键存在才校验写入" partial-update semantics for the fields this slice
// owns (source_type/url_page/pagesize_start/pagesize_end/par_num).
type NodePatch struct {
	SourceType    *cj.SourceType
	URLPage       *string
	PagesizeStart *int
	PagesizeEnd   *int
	ParNum        *int
}

// Validation errors for the call-point wiring this slice owns. The over-limit
// sentinel is cj.ErrListPagesOverLimit (the pure module's v11
// cj.list_pages_over_limit guard); the rest mirror v11's generic
// ValidationFailed for the source_type/pagesize/par_num bounds.
var (
	ErrInvalidSourceType  = errors.New("t50: source_type not allowed")
	ErrPagesizeOutOfRange = errors.New("t50: pagesize_start/end out of range")
	ErrParNumOutOfRange   = errors.New("t50: par_num out of range")
	ErrNodeNotFound       = errors.New("t50: cj_node not found")
)

// validateConfig checks the source_type allow-list and the pagesize/par_num
// bounds, mirroring v11 previewListPageUrls' strictUint/max checks. The
// numbered count boundary is a separate step (assertCount) because it applies
// only to source_type=1.
func validateConfig(cfg cj.ListPageConfig) error {
	if !cj.IsAllowedSourceType(cfg.SourceType) {
		return ErrInvalidSourceType
	}
	if cfg.PagesizeStart < 0 || cfg.PagesizeEnd < 0 ||
		cfg.PagesizeStart > cj.PagesizeMax || cfg.PagesizeEnd > cj.PagesizeMax {
		return ErrPagesizeOutOfRange
	}
	if cfg.ParNum < 0 || cfg.ParNum > cj.ParNumMax {
		return ErrParNumOutOfRange
	}
	return nil
}

// assertCount re-runs the numbered count boundary against an effective config.
// It delegates to cj.AssertListPageCount, so the > MAX_LIST_PAGES rejection
// stays in the pure module; this slice only decides WHEN to call it.
func assertCount(cfg cj.ListPageConfig) error {
	if cfg.SourceType != cj.SourceTypeNumbered {
		return nil
	}
	return cj.AssertListPageCount(cfg.PagesizeStart, cfg.PagesizeEnd, cfg.ParNum)
}

// Service is the CJ node list-page orchestration: it wires the pure
// service/collect/cj boundaries onto a *gorm.DB.
type Service struct {
	db *gorm.DB
}

// New returns a Service backed by db.
func New(db *gorm.DB) *Service { return &Service{db: db} }

// PreviewListPageUrls mirrors CjNodeService::previewListPageUrls: validate the
// source_type/pagesize/par_num bounds, run the numbered count boundary, then
// build the list-page URL set. It never touches the database and performs no
// network I/O.
func (s *Service) PreviewListPageUrls(cfg cj.ListPageConfig) ([]string, error) {
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}
	if err := assertCount(cfg); err != nil {
		return nil, err
	}
	return cj.BuildListPageURLs(cfg), nil
}

// Create validates and persists a new cj_node row. The count boundary is
// enforced before the INSERT, so an over-limit numbered node never lands.
func (s *Service) Create(ctx context.Context, cfg cj.ListPageConfig) (*Node, error) {
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}
	if err := assertCount(cfg); err != nil {
		return nil, err
	}
	row := toRow(cfg)
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return nil, err
	}
	return row.node(), nil
}

// Get reads a persisted node by id, reporting ErrNodeNotFound when absent.
func (s *Service) Get(ctx context.Context, id uint16) (*Node, error) {
	var row nodeRow
	if err := s.db.WithContext(ctx).Where("id = ?", id).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNodeNotFound
		}
		return nil, err
	}
	return row.node(), nil
}

// Update applies a partial patch to an existing node. The count boundary is
// re-checked only when the patch touches source_type/pagesize_start/
// pagesize_end/par_num and the effective source_type is numbered — mirroring
// v11's "只在本次提交触及区间/步长/类型时校验上限": a migrated historical
// node edited without those keys does not 422. The check runs against the
// effective (merged) config inside one transaction, and the row is written
// only if it passes.
func (s *Service) Update(ctx context.Context, id uint16, p NodePatch) (*Node, error) {
	var out *Node
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row nodeRow
		if err := tx.Where("id = ?", id).First(&row).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNodeNotFound
			}
			return err
		}

		eff := row.config()
		touched := false
		if p.SourceType != nil {
			eff.SourceType = *p.SourceType
			touched = true
		}
		if p.PagesizeStart != nil {
			eff.PagesizeStart = *p.PagesizeStart
			touched = true
		}
		if p.PagesizeEnd != nil {
			eff.PagesizeEnd = *p.PagesizeEnd
			touched = true
		}
		if p.ParNum != nil {
			eff.ParNum = *p.ParNum
			touched = true
		}
		if p.URLPage != nil {
			eff.URLPage = *p.URLPage
		}

		if touched {
			if err := validateConfig(eff); err != nil {
				return err
			}
			if err := assertCount(eff); err != nil {
				return err
			}
		}

		updates := map[string]interface{}{}
		if p.SourceType != nil {
			updates["source_type"] = uint8(*p.SourceType)
		}
		if p.URLPage != nil {
			updates["url_page"] = *p.URLPage
		}
		if p.PagesizeStart != nil {
			updates["pagesize_start"] = uint32(*p.PagesizeStart)
		}
		if p.PagesizeEnd != nil {
			updates["pagesize_end"] = uint32(*p.PagesizeEnd)
		}
		if p.ParNum != nil {
			updates["par_num"] = uint8(*p.ParNum)
		}
		if len(updates) > 0 {
			if err := tx.Model(&nodeRow{}).Where("id = ?", id).Updates(updates).Error; err != nil {
				return err
			}
		}

		if err := tx.Where("id = ?", id).First(&row).Error; err != nil {
			return err
		}
		out = row.node()
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ListPageUrls reads a persisted node and returns its full list-page URL set
// (the startUrlFetch fan-out: one job per list page). A missing node reports
// ErrNodeNotFound.
func (s *Service) ListPageUrls(ctx context.Context, id uint16) ([]string, error) {
	var row nodeRow
	if err := s.db.WithContext(ctx).Where("id = ?", id).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNodeNotFound
		}
		return nil, err
	}
	return cj.BuildListPageURLs(row.config()), nil
}
