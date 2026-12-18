package cjstore

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/cjnode"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// timeLayout is the cj_node/cj_content/cj_history datetime format (PHP
// date('Y-m-d H:i:s')), matching v11's naive server-local literal. It is
// written as-is (no timezone conversion) and read back by accepting both the
// literal and the RFC3339 text database/sql produces when the production
// parseTime=true MySQL dialector scans a DATETIME into a string column.
const timeLayout = "2006-01-02 15:04:05"

// historyDeleteChunk is the chunk size for the cj_history md5 bulk deletes
// (v11 CjNodeService::delete chunks the whereIn at 500).
const historyDeleteChunk = 500

// GormStore adapts cjnode.NodeStore and cjnode.ContentStore to a *gorm.DB over
// the v11 cj_node / cj_content / cj_history tables. It owns the surrounding
// transaction and row lock: updates and deletes lock the node row (SELECT ...
// FOR UPDATE) before the read-modify-write, mirroring v11's DeadlockRetry +
// Db::transaction with lock(true).
type GormStore struct {
	db  *gorm.DB
	now func() time.Time
}

// NewGormStore returns a GormStore backed by db. The clock (now) is injectable
// for tests and defaults to time.Now, matching v11's date('Y-m-d H:i:s') in the
// server's local time.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db, now: time.Now}
}

// compile-time assertions that GormStore implements both boundaries.
var (
	_ cjnode.NodeStore    = (*GormStore)(nil)
	_ cjnode.ContentStore = (*GormStore)(nil)
)

func (s *GormStore) timestamp() string { return s.now().Format(timeLayout) }

// --- NodeStore ---

// FindNode implements cjnode.NodeStore.
func (s *GormStore) FindNode(ctx context.Context, id int64) (*cjnode.Node, error) {
	var m CjNodeModel
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, cjnode.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return modelToNode(&m), nil
}

// InsertNode implements cjnode.NodeStore: it inserts a new row with
// created_at/updated_at owned by the adapter and returns the assigned id.
func (s *GormStore) InsertNode(ctx context.Context, node cjnode.Node) (int64, error) {
	m := nodeToModel(node, s.timestamp())
	if err := s.db.WithContext(ctx).Create(m).Error; err != nil {
		return 0, err
	}
	return m.ID, nil
}

// UpdateNode implements cjnode.NodeStore: it locks the row, then writes only
// the non-nil fields of patch (partial update) with updated_at owned by the
// adapter, returning ErrNotFound when the row does not exist.
func (s *GormStore) UpdateNode(ctx context.Context, id int64, patch cjnode.NodeWrite) error {
	now := s.timestamp()
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var m CjNodeModel
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", id).First(&m).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return cjnode.ErrNotFound
		}
		if err != nil {
			return err
		}
		updates := nodePatchUpdates(patch)
		if updates == nil {
			updates = map[string]any{}
		}
		updates["updated_at"] = now
		return tx.Model(&CjNodeModel{}).Where("id = ?", id).Updates(updates).Error
	})
}

// DeleteNode implements cjnode.NodeStore: it locks the node row, then in the
// same transaction deletes the node's cj_content rows, their cj_history md5
// fingerprints (chunked), and the node itself. A missing node is ErrNotFound.
func (s *GormStore) DeleteNode(ctx context.Context, id int64) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var m CjNodeModel
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", id).First(&m).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return cjnode.ErrNotFound
		}
		if err != nil {
			return err
		}

		var urls []string
		if err := tx.Model(&CjContentModel{}).
			Where("node_id = ?", id).Pluck("url", &urls).Error; err != nil {
			return err
		}
		md5s := uniqueFingerprints(urls)
		for _, chunk := range chunkStrings(md5s, historyDeleteChunk) {
			if err := tx.Where("md5 IN ?", chunk).Delete(&CjHistoryModel{}).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("node_id = ?", id).Delete(&CjContentModel{}).Error; err != nil {
			return err
		}
		return tx.Where("id = ?", id).Delete(&CjNodeModel{}).Error
	})
}

// ListNode implements cjnode.NodeStore: rows newest-first (id desc), page is
// 1-based, with the total count.
func (s *GormStore) ListNode(ctx context.Context, page, perPage int) ([]cjnode.Node, int64, error) {
	q := s.db.WithContext(ctx).Model(&CjNodeModel{})
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	page, perPage = normalizePage(page, perPage)
	var rows []CjNodeModel
	if err := q.Order("id DESC").
		Offset((page - 1) * perPage).Limit(perPage).
		Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	nodes := make([]cjnode.Node, 0, len(rows))
	for i := range rows {
		nodes = append(nodes, *modelToNode(&rows[i]))
	}
	return nodes, total, nil
}

// --- ContentStore ---

// ListContentIDs implements cjnode.ContentStore: up to limit ids of nodeID's
// status rows, ascending by id. limit < 0 means uncapped.
func (s *GormStore) ListContentIDs(ctx context.Context, nodeID int64, status, limit int) ([]int64, error) {
	q := s.db.WithContext(ctx).Model(&CjContentModel{}).
		Where("node_id = ? AND status = ?", nodeID, status).
		Order("id ASC")
	if limit >= 0 {
		q = q.Limit(limit)
	}
	var ids []int64
	if err := q.Pluck("id", &ids).Error; err != nil {
		return nil, err
	}
	return nonNilIDs(ids), nil
}

// ListContentIDsIn implements cjnode.ContentStore: ascending-by-id ids in the
// ids set that belong to nodeID and are in the given status.
func (s *GormStore) ListContentIDsIn(ctx context.Context, nodeID int64, status int, ids []int64) ([]int64, error) {
	if len(ids) == 0 {
		return []int64{}, nil
	}
	var out []int64
	err := s.db.WithContext(ctx).Model(&CjContentModel{}).
		Where("node_id = ? AND status = ? AND id IN ?", nodeID, status, ids).
		Order("id ASC").
		Pluck("id", &out).Error
	if err != nil {
		return nil, err
	}
	return nonNilIDs(out), nil
}

// ListContentIDsAfter implements cjnode.ContentStore: ascending-by-id ids with
// id > afterID, capped at limit.
func (s *GormStore) ListContentIDsAfter(ctx context.Context, nodeID int64, status int, afterID int64, limit int) ([]int64, error) {
	var out []int64
	err := s.db.WithContext(ctx).Model(&CjContentModel{}).
		Where("node_id = ? AND status = ? AND id > ?", nodeID, status, afterID).
		Order("id ASC").Limit(limit).
		Pluck("id", &out).Error
	if err != nil {
		return nil, err
	}
	return nonNilIDs(out), nil
}

// InsertURLIfNew implements cjnode.ContentStore: it atomically claims the
// md5(url) cj_history slot (INSERT ... ON CONFLICT DO NOTHING, i.e. v11's
// INSERT IGNORE) and, only when the claim is new, inserts a status=1
// cj_content row — all in one transaction so a failed content insert cannot
// leave an orphaned fingerprint. It returns whether a row was inserted.
func (s *GormStore) InsertURLIfNew(ctx context.Context, nodeID int64, url, title string) (bool, error) {
	md5 := cjnode.URLFingerprint(url)
	now := s.timestamp()
	inserted := false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Clauses(clause.OnConflict{DoNothing: true}).
			Create(&CjHistoryModel{Md5: md5, CreatedStr: &now})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return nil
		}
		content := &CjContentModel{
			NodeID:     nodeID,
			Status:     int8(cjnode.StatusPendingContent),
			URL:        url,
			Title:      title,
			CreatedStr: &now,
		}
		if err := tx.Create(content).Error; err != nil {
			return err
		}
		inserted = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return inserted, nil
}

// AdvanceContent implements cjnode.ContentStore: the status 1→2 conditional
// update (UPDATE ... SET data=?, status=2 WHERE id=? AND status=1). It returns
// whether the update applied.
func (s *GormStore) AdvanceContent(ctx context.Context, contentID int64, data map[string]any) (bool, error) {
	payload, err := json.Marshal(data)
	if err != nil {
		return false, err
	}
	payloadStr := string(payload)
	res := s.db.WithContext(ctx).Model(&CjContentModel{}).
		Where("id = ? AND status = ?", contentID, cjnode.StatusPendingContent).
		Updates(map[string]any{
			"data":   payloadStr,
			"status": cjnode.StatusPendingPublish,
		})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// CompleteContent implements cjnode.ContentStore: the status 2→3 conditional
// update (UPDATE ... SET status=3 WHERE id=? AND status=2). It returns whether
// the update applied.
func (s *GormStore) CompleteContent(ctx context.Context, contentID int64) (bool, error) {
	res := s.db.WithContext(ctx).Model(&CjContentModel{}).
		Where("id = ? AND status = ?", contentID, cjnode.StatusPendingPublish).
		Update("status", cjnode.StatusPublished)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// ListContent implements cjnode.ContentStore: nodeID's rows (optionally
// filtered by status), newest-first, page is 1-based, with the total count.
func (s *GormStore) ListContent(ctx context.Context, nodeID int64, status *int, page, perPage int) ([]cjnode.ContentRow, int64, error) {
	q := s.db.WithContext(ctx).Model(&CjContentModel{}).Where("node_id = ?", nodeID)
	if status != nil {
		q = q.Where("status = ?", *status)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	page, perPage = normalizePage(page, perPage)
	var rows []CjContentModel
	if err := q.Order("id DESC").
		Offset((page - 1) * perPage).Limit(perPage).
		Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	out := make([]cjnode.ContentRow, 0, len(rows))
	for i := range rows {
		out = append(out, *modelToContentRow(&rows[i]))
	}
	return out, total, nil
}

// FindContent implements cjnode.ContentStore: one cj_content row or
// ErrNotFound.
func (s *GormStore) FindContent(ctx context.Context, id int64) (*cjnode.ContentRow, error) {
	var m CjContentModel
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, cjnode.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return modelToContentRow(&m), nil
}

// DeleteContent implements cjnode.ContentStore: it deletes nodeID's rows — all
// when all is true, otherwise only the given ids that belong to nodeID — and
// cascades their cj_history md5 fingerprints in the same transaction (so the
// freed URLs can be re-collected). It returns the number of rows deleted.
func (s *GormStore) DeleteContent(ctx context.Context, nodeID int64, ids []int64, all bool) (int, error) {
	deleted := int64(0)
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		scope := tx.Model(&CjContentModel{}).Where("node_id = ?", nodeID)
		if !all {
			if len(ids) == 0 {
				return nil
			}
			scope = scope.Where("id IN ?", ids)
		}

		var urls []string
		if err := scope.Pluck("url", &urls).Error; err != nil {
			return err
		}
		if len(urls) == 0 {
			return nil
		}

		md5s := uniqueFingerprints(urls)
		res := tx.Where("node_id = ?", nodeID)
		if !all {
			res = res.Where("id IN ?", ids)
		}
		del := res.Delete(&CjContentModel{})
		if del.Error != nil {
			return del.Error
		}
		deleted = del.RowsAffected

		for _, chunk := range chunkStrings(md5s, historyDeleteChunk) {
			if err := tx.Where("md5 IN ?", chunk).Delete(&CjHistoryModel{}).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return int(deleted), nil
}

// --- conversions ---

// nodeToModel maps a domain node to a CjNodeModel, marshaling the two JSON
// columns and owning created_at/updated_at (now). The JSON value shapes in the
// domain ([]CustomField, ProgramConfig with string/[]string map values) are
// always marshal-safe, so encoding errors are impossible here.
func nodeToModel(n cjnode.Node, now string) *CjNodeModel {
	cust, _ := json.Marshal(n.CustomizeConfig)
	prog, _ := json.Marshal(n.ProgramConfig)
	custS := string(cust)
	progS := string(prog)
	nowPtr := now
	return &CjNodeModel{
		ID:               n.ID,
		Name:             n.Name,
		Mid:              int8(n.Mid),
		SourceCharset:    n.SourceCharset,
		SourceType:       int8(n.SourceType),
		URLPage:          strPtr(n.URLPage),
		PagesizeStart:    int16(n.PagesizeStart),
		PagesizeEnd:      int32(n.PagesizeEnd),
		PageBase:         n.PageBase,
		ParNum:           int8(n.ParNum),
		URLContain:       n.URLContain,
		URLExcept:        n.URLExcept,
		URLStart:         n.URLStart,
		URLEnd:           n.URLEnd,
		TitleRule:        n.TitleRule,
		TitleHTMLRule:    strPtr(n.TitleHTMLRule),
		TypeRule:         n.TypeRule,
		TypeHTMLRule:     strPtr(n.TypeHTMLRule),
		ContentRule:      n.ContentRule,
		ContentHTMLRule:  strPtr(n.ContentHTMLRule),
		ContentPageStart: n.ContentPageStart,
		ContentPageEnd:   n.ContentPageEnd,
		ContentPageRule:  int8(n.ContentPageRule),
		ContentPage:      int8(n.ContentPage),
		ContentNextpage:  n.ContentNextpage,
		CollOrder:        int8(n.CollOrder),
		CustomizeConfig:  &custS,
		ProgramConfig:    &progS,
		LastRunStr:       nullIfEmpty(n.LastRunAt),
		CreatedStr:       &nowPtr,
		UpdatedStr:       &nowPtr,
	}
}

// modelToNode maps a CjNodeModel back to a domain node, decoding the two JSON
// columns. Null JSON columns and null datetimes decode to empty (v11 format
// renders null as the empty string), and the play_url list values are
// normalized back to []string so the domain's static list<string> shape
// survives the JSON round trip.
func modelToNode(m *CjNodeModel) *cjnode.Node {
	var cust []cjnode.CustomField
	if m.CustomizeConfig != nil {
		_ = json.Unmarshal([]byte(*m.CustomizeConfig), &cust)
	}
	if cust == nil {
		cust = []cjnode.CustomField{}
	}

	prog := cjnode.ProgramConfig{Map: map[string]any{}, Convert: map[string][]string{}}
	if m.ProgramConfig != nil {
		_ = json.Unmarshal([]byte(*m.ProgramConfig), &prog)
	}
	prog = normalizeProgramConfig(prog)

	return &cjnode.Node{
		ID:               m.ID,
		Name:             m.Name,
		Mid:              int(m.Mid),
		SourceCharset:    m.SourceCharset,
		SourceType:       int(m.SourceType),
		URLPage:          deref(m.URLPage),
		PagesizeStart:    int(m.PagesizeStart),
		PagesizeEnd:      int(m.PagesizeEnd),
		PageBase:         m.PageBase,
		ParNum:           int(m.ParNum),
		URLContain:       m.URLContain,
		URLExcept:        m.URLExcept,
		URLStart:         m.URLStart,
		URLEnd:           m.URLEnd,
		TitleRule:        m.TitleRule,
		TitleHTMLRule:    deref(m.TitleHTMLRule),
		TypeRule:         m.TypeRule,
		TypeHTMLRule:     deref(m.TypeHTMLRule),
		ContentRule:      m.ContentRule,
		ContentHTMLRule:  deref(m.ContentHTMLRule),
		ContentPageStart: m.ContentPageStart,
		ContentPageEnd:   m.ContentPageEnd,
		ContentPageRule:  int(m.ContentPageRule),
		ContentPage:      int(m.ContentPage),
		ContentNextpage:  m.ContentNextpage,
		CollOrder:        int(m.CollOrder),
		CustomizeConfig:  cust,
		ProgramConfig:    prog,
		LastRunAt:        deref(m.LastRunStr),
		CreatedAt:        deref(m.CreatedStr),
		UpdatedAt:        deref(m.UpdatedStr),
	}
}

// modelToContentRow maps a CjContentModel back to a domain content row,
// decoding the data JSON column (null → empty map).
func modelToContentRow(m *CjContentModel) *cjnode.ContentRow {
	data := map[string]any{}
	if m.DataStr != nil && *m.DataStr != "" {
		_ = json.Unmarshal([]byte(*m.DataStr), &data)
	}
	if data == nil {
		data = map[string]any{}
	}
	return &cjnode.ContentRow{
		ID:        m.ID,
		NodeID:    m.NodeID,
		Status:    int(m.Status),
		URL:       m.URL,
		Title:     m.Title,
		Data:      data,
		CreatedAt: deref(m.CreatedStr),
	}
}

// nodePatchUpdates builds the partial-update map for the non-nil fields of a
// cjnode.NodeWrite, including the two JSON columns. The map is empty when no
// field is present (a no-op update that still touches nothing).
func nodePatchUpdates(p cjnode.NodeWrite) map[string]any {
	updates := map[string]any{}
	if p.Name != nil {
		updates["name"] = *p.Name
	}
	if p.Mid != nil {
		updates["mid"] = int8(*p.Mid)
	}
	if p.SourceCharset != nil {
		updates["source_charset"] = *p.SourceCharset
	}
	if p.SourceType != nil {
		updates["source_type"] = int8(*p.SourceType)
	}
	if p.URLPage != nil {
		updates["url_page"] = *p.URLPage
	}
	if p.PagesizeStart != nil {
		updates["pagesize_start"] = int16(*p.PagesizeStart)
	}
	if p.PagesizeEnd != nil {
		updates["pagesize_end"] = int32(*p.PagesizeEnd)
	}
	if p.PageBase != nil {
		updates["page_base"] = *p.PageBase
	}
	if p.ParNum != nil {
		updates["par_num"] = int8(*p.ParNum)
	}
	if p.URLContain != nil {
		updates["url_contain"] = *p.URLContain
	}
	if p.URLExcept != nil {
		updates["url_except"] = *p.URLExcept
	}
	if p.URLStart != nil {
		updates["url_start"] = *p.URLStart
	}
	if p.URLEnd != nil {
		updates["url_end"] = *p.URLEnd
	}
	if p.TitleRule != nil {
		updates["title_rule"] = *p.TitleRule
	}
	if p.TitleHTMLRule != nil {
		updates["title_html_rule"] = *p.TitleHTMLRule
	}
	if p.TypeRule != nil {
		updates["type_rule"] = *p.TypeRule
	}
	if p.TypeHTMLRule != nil {
		updates["type_html_rule"] = *p.TypeHTMLRule
	}
	if p.ContentRule != nil {
		updates["content_rule"] = *p.ContentRule
	}
	if p.ContentHTMLRule != nil {
		updates["content_html_rule"] = *p.ContentHTMLRule
	}
	if p.ContentPageStart != nil {
		updates["content_page_start"] = *p.ContentPageStart
	}
	if p.ContentPageEnd != nil {
		updates["content_page_end"] = *p.ContentPageEnd
	}
	if p.ContentPageRule != nil {
		updates["content_page_rule"] = int8(*p.ContentPageRule)
	}
	if p.ContentPage != nil {
		updates["content_page"] = int8(*p.ContentPage)
	}
	if p.ContentNextpage != nil {
		updates["content_nextpage"] = *p.ContentNextpage
	}
	if p.CollOrder != nil {
		updates["coll_order"] = int8(*p.CollOrder)
	}
	if p.CustomizeConfig != nil {
		b, _ := json.Marshal(*p.CustomizeConfig)
		updates["customize_config"] = string(b)
	}
	if p.ProgramConfig != nil {
		b, _ := json.Marshal(*p.ProgramConfig)
		updates["program_config"] = string(b)
	}
	return updates
}

// normalizeProgramConfig restores the domain's static list<string> shape for
// the play_url source (and any other []string map value) after the JSON column
// round trip has decoded arrays to []any.
func normalizeProgramConfig(pc cjnode.ProgramConfig) cjnode.ProgramConfig {
	if pc.Map == nil {
		pc.Map = map[string]any{}
	}
	for k, v := range pc.Map {
		arr, ok := v.([]any)
		if !ok {
			continue
		}
		strs := make([]string, 0, len(arr))
		for _, e := range arr {
			if s, ok := e.(string); ok {
				strs = append(strs, s)
			}
		}
		pc.Map[k] = strs
	}
	if pc.Convert == nil {
		pc.Convert = map[string][]string{}
	}
	return pc
}

// --- helpers ---

func normalizePage(page, perPage int) (int, int) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	return page, perPage
}

func uniqueFingerprints(urls []string) []string {
	seen := make(map[string]struct{}, len(urls))
	out := make([]string, 0, len(urls))
	for _, u := range urls {
		f := cjnode.URLFingerprint(u)
		if _, ok := seen[f]; ok {
			continue
		}
		seen[f] = struct{}{}
		out = append(out, f)
	}
	return out
}

func chunkStrings(in []string, size int) [][]string {
	if len(in) == 0 {
		return nil
	}
	var out [][]string
	for i := 0; i < len(in); i += size {
		end := i + size
		if end > len(in) {
			end = len(in)
		}
		out = append(out, in[i:end])
	}
	return out
}

func nonNilIDs(ids []int64) []int64 {
	if ids == nil {
		return []int64{}
	}
	return ids
}

func strPtr(s string) *string { return &s }

func nullIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
