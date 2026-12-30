package entity

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/plot"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/publish"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/sources"
	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Machine codes produced by this package. The publish/sources/plot slices carry
// their own codes; CodeOf below resolves the union for callers and tests.
const (
	CodeValidationFailed = "validation_failed"
	CodeVodTypeInvalid   = "vod_type_invalid"
	CodeNotFound         = "not_found"
)

// codeError is a structured machine-code failure (HTTP 422/404 mapping left to
// the adapter).
type codeError struct{ Code string }

func (e *codeError) Error() string { return e.Code }

// CodeOf returns the machine code for err: a *codeError's Code, else a
// publish.PreconditionError's code, else "". It is the cheap assertion hook.
func CodeOf(err error) string {
	if err == nil {
		return ""
	}
	var ce *codeError
	if errors.As(err, &ce) {
		return ce.Code
	}
	return publish.PreconditionCode(err)
}

// VodInput carries the fields a create/update may submit. A nil pointer means
// "not submitted" (merge semantics for update, default for create), mirroring
// v11's array_key_exists checks. Slice/raw-message fields use nil == "not
// submitted" and non-nil (possibly empty) == "full replace".
type VodInput struct {
	TypeID      *uint16
	Name        *string
	Status      *int // 0..4
	AuditRemark *string
	PublishedAt *time.Time

	// Split-table inputs. Sources and plots are raw JSON field values,
	// normalized by the existing pure slices (sources / plot) inside save().
	PlaySources json.RawMessage
	DownSources json.RawMessage
	Plots       json.RawMessage
	// Persons and i18n are accepted already-normalized (normalization belongs
	// to a future person/i18n slice); save() only delete-then-inserts them.
	Persons []Person
	I18n    []I18nEntry
}

// Person is one normalized vod_person row (v11 writePersons).
type Person struct {
	Role uint8 // 1演员 2导演 3编剧 4幕后
	Name string
	Sort uint16
}

// I18nEntry is one normalized vod_i18n row (v11 writeI18n).
type I18nEntry struct {
	Lang    string
	Name    string
	Sub     string
	Blurb   string
	Remarks string
	Content string
	Status  uint8
	Source  string
}

// PostCommit is the non-transactional side-effect sink invoked exactly once per
// committed save, in v11's order: cache domain bump → search-index sync →
// after-save hook. Nil funcs are no-ops. The real cache/index/hook
// implementations belong to 05/04/07 and are injected by the integrator.
type PostCommit struct {
	// BumpDomain invalidates the vod public-cache domain (v11 cacheKey->bumpDomain('vod')).
	BumpDomain func(ctx context.Context, domain string)
	// SyncIndex re-indexes one vod (v11 MeiliSyncService::syncOne(MeiliMid::VOD, id)).
	SyncIndex func(ctx context.Context, mid string, vodID uint32)
	// AfterSave notifies the after-save hook (v11 HOOK_VOD_AFTER_SAVE).
	AfterSave func(ctx context.Context, detail *Vod)
}

// VodService is the D02 vod write entry. All writes go through save(), which is
// the single transaction owner: DeadlockRetry wraps one Db transaction that
// acquires locks in the fixed order (category shared lock → main-table row lock
// → split tables), writes the main row, delete-then-inserts the split tables,
// and only after commit fires the cache/index/hook side effects.
type VodService struct {
	db   *gorm.DB
	now  func() time.Time
	post PostCommit
}

// New builds a VodService on db with the given post-commit sink.
func New(db *gorm.DB, post PostCommit) *VodService {
	return &VodService{db: db, now: time.Now, post: post}
}

// Create inserts a new vod. TypeID and Name are required.
func (s *VodService) Create(ctx context.Context, in VodInput) (*Vod, error) {
	return s.save(ctx, 0, in)
}

// Update rewrites the vod with the given id.
func (s *VodService) Update(ctx context.Context, id uint32, in VodInput) (*Vod, error) {
	return s.save(ctx, id, in)
}

// save is the single write entry. The transaction (with DeadlockRetry) is the
// only place the main table and split tables are written; the post-commit sink
// runs after it returns, so a deadlock retry that re-runs persist() never
// double-fires cache/index/hooks.
func (s *VodService) save(ctx context.Context, id uint32, in VodInput) (*Vod, error) {
	var detail *Vod
	err := s.withDeadlockRetry(func() error {
		return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			d, err := s.persist(ctx, tx, id, in)
			if err != nil {
				return err
			}
			detail = d
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	if s.post.BumpDomain != nil {
		s.post.BumpDomain(ctx, "vod")
	}
	if s.post.SyncIndex != nil {
		s.post.SyncIndex(ctx, "vod", detail.ID)
	}
	if s.post.AfterSave != nil {
		s.post.AfterSave(ctx, detail)
	}
	return detail, nil
}

// categoryRow is the minimal `type` row read under the shared lock.
type categoryRow struct {
	ID  uint16 `gorm:"column:id;primaryKey"`
	Mid uint8  `gorm:"column:mid"`
	Pid uint16 `gorm:"column:pid"`
}

// TableName pins the category table.
func (categoryRow) TableName() string { return "type" }

// persist is the whole write, in one transaction. Lock order is fixed to avoid
// deadlocks with the category-move path (v11 VodService::persist): category
// shared lock → main-table row lock → split tables.
func (s *VodService) persist(ctx context.Context, tx *gorm.DB, id uint32, in VodInput) (*Vod, error) {
	isNew := id == 0
	now := s.now()

	// 1) Category shared lock — acquired before the main-table row lock to fix
	//    the global lock order (v11 VodService::persist: 分类共享锁 → 主表行锁
	//    → 拆表), matching the category-move path.
	cat, err := s.lockCategory(ctx, tx, in.TypeID)
	if err != nil {
		return nil, err
	}

	// 2) Main-table row lock (update only).
	var existing *Vod
	if !isNew {
		var row Vod
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", id).First(&row).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, &codeError{Code: CodeNotFound}
			}
			return nil, err
		}
		if row.RecycledAt != nil {
			return nil, &codeError{Code: CodeNotFound}
		}
		existing = &row
	}

	// 3) Resolve type_id/type_id_1 from the already-locked category and/or the
	//    existing row.
	typeID, typeID1, err := resolveTypeID(in, existing, isNew, cat)
	if err != nil {
		return nil, err
	}

	// 4) Name: required non-empty for create; merged for update.
	name, err := s.resolveName(in, existing, isNew)
	if err != nil {
		return nil, err
	}

	// 5) Normalize split-table inputs (full-replace semantics).
	playSources, err := normalizePlaySources(in.PlaySources)
	if err != nil {
		return nil, err
	}
	downSources, err := normalizeDownSources(in.DownSources)
	if err != nil {
		return nil, err
	}
	plots, err := normalizePlots(in.Plots)
	if err != nil {
		return nil, err
	}
	hasPlot := plot.HasPlot(plots)
	var hasPlotFlag uint8
	if hasPlot {
		hasPlotFlag = 1
	}

	// 6) Audit + scheduled publish (v11 order: preconditions → normalize →
	//    applyAudit). The preconditions/normalize gate only runs when status or
	//    published_at was actually submitted.
	status, remark, publishedAt, err := s.resolveAudit(in, existing, isNew, name, now)
	if err != nil {
		return nil, err
	}

	// 7) Write main table.
	var vod Vod
	if isNew {
		vod = Vod{
			TypeID:      typeID,
			TypeID1:     typeID1,
			Name:        name,
			Status:      status,
			AuditRemark: remark,
			PublishedAt: publishedAt,
			HasPlot:     hasPlotFlag,
			CreatedAt:   &now,
			UpdatedAt:   &now,
		}
		if err := tx.Create(&vod).Error; err != nil {
			return nil, err
		}
	} else {
		vod = *existing
		vod.TypeID = typeID
		vod.TypeID1 = typeID1
		vod.Name = name
		vod.Status = status
		vod.AuditRemark = remark
		vod.PublishedAt = publishedAt
		vod.HasPlot = hasPlotFlag
		vod.UpdatedAt = &now
		if err := tx.Model(&Vod{}).Where("id = ?", id).Updates(map[string]interface{}{
			"type_id":      typeID,
			"type_id_1":    typeID1,
			"name":         name,
			"status":       status,
			"audit_remark": remark,
			"published_at": publishedAt,
			"has_plot":     hasPlotFlag,
			"updated_at":   now,
		}).Error; err != nil {
			return nil, err
		}
	}

	// 8) Delete-then-insert split tables.
	if err := s.writeSources(tx, vod.ID, playSources, downSources); err != nil {
		return nil, err
	}
	if err := s.writePlots(tx, vod.ID, plots); err != nil {
		return nil, err
	}
	if err := s.writePersons(tx, vod.ID, in.Persons); err != nil {
		return nil, err
	}
	if err := s.writeI18n(tx, vod.ID, in.I18n, now); err != nil {
		return nil, err
	}

	return &vod, nil
}

// lockCategory acquires the category shared lock and validates mid=1 when
// type_id was submitted; it returns nil when type_id was not submitted (an
// update then reuses the existing category without a type lock, exactly as v11
// resolveType does).
func (s *VodService) lockCategory(ctx context.Context, tx *gorm.DB, typeID *uint16) (*categoryRow, error) {
	if typeID == nil {
		return nil, nil
	}
	var cat categoryRow
	if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).
		Where("id = ?", *typeID).First(&cat).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, &codeError{Code: CodeVodTypeInvalid}
		}
		return nil, err
	}
	if cat.Mid != 1 {
		return nil, &codeError{Code: CodeVodTypeInvalid}
	}
	return &cat, nil
}

// resolveTypeID returns (type_id, type_id_1) from the already-locked category
// and/or the existing row (v11 resolveType). cat is non-nil iff type_id was
// submitted.
func resolveTypeID(in VodInput, existing *Vod, isNew bool, cat *categoryRow) (uint16, uint16, error) {
	if in.TypeID != nil {
		return *in.TypeID, cat.Pid, nil
	}
	if isNew {
		return 0, 0, &codeError{Code: CodeValidationFailed}
	}
	return existing.TypeID, existing.TypeID1, nil
}

// resolveName merges the name: create requires a non-empty trimmed name.
func (s *VodService) resolveName(in VodInput, existing *Vod, isNew bool) (string, error) {
	name := ""
	if in.Name != nil {
		name = strings.TrimSpace(*in.Name)
	} else if !isNew {
		name = existing.Name
	}
	if strings.TrimSpace(name) == "" {
		return "", &codeError{Code: CodeValidationFailed}
	}
	return name, nil
}

// resolveAudit returns the final (status, remark, published_at). It mirrors
// v11 resolveAuditInputs + the P2-1 touched gate + normalizePublish +
// applyAudit (no rules injected: the audit-rule service belongs to the
// integrator; with nil rules every status is final).
func (s *VodService) resolveAudit(in VodInput, existing *Vod, isNew bool, name string, now time.Time) (int, string, *time.Time, error) {
	var status int
	var remark string
	var publishedAt *time.Time

	if in.Status != nil {
		if *in.Status < 0 || *in.Status > 4 {
			return 0, "", nil, &codeError{Code: CodeValidationFailed}
		}
		status = *in.Status
	} else if isNew {
		status = 0
	} else {
		status = existing.Status
	}

	if in.AuditRemark != nil {
		remark = strings.TrimSpace(*in.AuditRemark)
	} else if !isNew {
		remark = existing.AuditRemark
	}

	if in.PublishedAt != nil {
		publishedAt = in.PublishedAt
	} else if !isNew {
		publishedAt = existing.PublishedAt
	}

	touched := in.Status != nil || in.PublishedAt != nil

	var normalizedStatus int
	var normalizedPublishedAt *time.Time
	if touched {
		if err := publish.ValidatePreconditions(publish.Status(status), remark, publishedAt, now, true); err != nil {
			return 0, "", nil, err
		}
		st, p := publish.Normalize(publish.Status(status), publishedAt, now)
		normalizedStatus, normalizedPublishedAt = int(st), p
	} else {
		normalizedStatus, normalizedPublishedAt = status, publishedAt
	}

	result := publish.ApplyAudit(publish.Status(normalizedStatus), remark, isNew, nil, name, "", "", "")
	if result.Status == publish.StatusApproved {
		normalizedPublishedAt = nil
	}
	return int(result.Status), result.Remark, normalizedPublishedAt, nil
}

// normalizePlaySources validates/normalizes the raw play_sources field using
// the existing sources slice.
func normalizePlaySources(raw json.RawMessage) ([]sources.Source, error) {
	if raw == nil {
		return nil, nil
	}
	return sources.NormalizeSourceList(raw, sources.PlayURLSchemes)
}

// normalizeDownSources validates/normalizes the raw down_sources field.
func normalizeDownSources(raw json.RawMessage) ([]sources.Source, error) {
	if raw == nil {
		return nil, nil
	}
	return sources.NormalizeSourceList(raw, sources.DownURLSchemes)
}

// normalizePlots validates/normalizes the raw plots field.
func normalizePlots(raw json.RawMessage) ([]plot.Plot, error) {
	if raw == nil {
		return nil, nil
	}
	return plot.NormalizePlotList(raw)
}

// writeSources delete-then-inserts play and down source/url rows for a vod.
func (s *VodService) writeSources(tx *gorm.DB, vodID uint32, playSources, downSources []sources.Source) error {
	if err := writeSourceSet(tx, vodID, playSources); err != nil {
		return err
	}
	return writeDownSourceSet(tx, vodID, downSources)
}

// writeSourceSet writes one play source/url set (delete url then source, then
// insert; v11 writeSources order).
func writeSourceSet(tx *gorm.DB, vodID uint32, list []sources.Source) error {
	if err := tx.Where("vod_id = ?", vodID).Delete(&VodPlayURL{}).Error; err != nil {
		return err
	}
	if err := tx.Where("vod_id = ?", vodID).Delete(&VodPlaySource{}).Error; err != nil {
		return err
	}
	for _, src := range list {
		row := VodPlaySource{
			VodID:      vodID,
			SID:        uint8(src.SID),
			Flag:       src.Flag,
			Server:     src.Server,
			Note:       src.Note,
			EpisodeNum: uint16(len(src.URLs)),
		}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		for _, u := range src.URLs {
			if err := tx.Create(&VodPlayURL{
				VodID:    vodID,
				SourceID: row.ID,
				SID:      uint8(src.SID),
				NID:      uint16(u.NID),
				Name:     u.Name,
				URL:      u.URL,
			}).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// writeDownSourceSet mirrors writeSourceSet for the download tables.
func writeDownSourceSet(tx *gorm.DB, vodID uint32, list []sources.Source) error {
	if err := tx.Where("vod_id = ?", vodID).Delete(&VodDownURL{}).Error; err != nil {
		return err
	}
	if err := tx.Where("vod_id = ?", vodID).Delete(&VodDownSource{}).Error; err != nil {
		return err
	}
	for _, src := range list {
		row := VodDownSource{
			VodID:      vodID,
			SID:        uint8(src.SID),
			Flag:       src.Flag,
			Server:     src.Server,
			Note:       src.Note,
			EpisodeNum: uint16(len(src.URLs)),
		}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		for _, u := range src.URLs {
			if err := tx.Create(&VodDownURL{
				VodID:    vodID,
				SourceID: row.ID,
				SID:      uint8(src.SID),
				NID:      uint16(u.NID),
				Name:     u.Name,
				URL:      u.URL,
			}).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

func (service *VodService) ReplacePlots(ctx context.Context, id uint32, raw json.RawMessage) error {
	plots, err := plot.NormalizePlotList(raw)
	if err != nil {
		return err
	}
	err = service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row Vod
		read := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Where("id=? AND recycled_at IS NULL", id).Take(&row)
		if errors.Is(read.Error, gorm.ErrRecordNotFound) {
			return &codeError{Code: CodeNotFound}
		}
		if read.Error != nil {
			return read.Error
		}
		if err := service.writePlots(tx, id, plots); err != nil {
			return err
		}
		return tx.Model(&row).Updates(map[string]any{"has_plot": plot.HasPlot(plots), "updated_at": time.Now()}).Error
	})
	if err == nil && service.post.SyncIndex != nil {
		service.post.SyncIndex(ctx, "vod", id)
	}
	return err
}

// writePlots delete-then-inserts vod_plot rows.
func (s *VodService) writePlots(tx *gorm.DB, vodID uint32, plots []plot.Plot) error {
	if err := tx.Where("vod_id = ?", vodID).Delete(&VodPlot{}).Error; err != nil {
		return err
	}
	for _, p := range plots {
		if err := tx.Create(&VodPlot{
			VodID:  vodID,
			NID:    uint16(p.NID),
			Name:   p.Name,
			Detail: p.Detail,
		}).Error; err != nil {
			return err
		}
	}
	return nil
}

// writePersons delete-then-inserts vod_person rows.
func (s *VodService) writePersons(tx *gorm.DB, vodID uint32, persons []Person) error {
	if err := tx.Where("vod_id = ?", vodID).Delete(&VodPerson{}).Error; err != nil {
		return err
	}
	for _, p := range persons {
		if err := tx.Create(&VodPerson{
			VodID: vodID,
			Role:  p.Role,
			Name:  p.Name,
			Sort:  p.Sort,
		}).Error; err != nil {
			return err
		}
	}
	return nil
}

// writeI18n delete-then-inserts vod_i18n rows.
func (s *VodService) writeI18n(tx *gorm.DB, vodID uint32, entries []I18nEntry, now time.Time) error {
	if err := tx.Where("vod_id = ?", vodID).Delete(&VodI18n{}).Error; err != nil {
		return err
	}
	for _, e := range entries {
		source := e.Source
		if source == "" {
			source = "manual"
		}
		if err := tx.Create(&VodI18n{
			VodID:     vodID,
			Lang:      e.Lang,
			Name:      e.Name,
			Sub:       e.Sub,
			Blurb:     e.Blurb,
			Remarks:   e.Remarks,
			Content:   e.Content,
			Status:    e.Status,
			Source:    source,
			UpdatedAt: &now,
		}).Error; err != nil {
			return err
		}
	}
	return nil
}

// deadlockRetryLimit mirrors v11 DeadlockRetry::RETRY_LIMIT.
const deadlockRetryLimit = 3

// withDeadlockRetry retries work up to deadlockRetryLimit times on an InnoDB
// deadlock (1213) or serialization failure (SQLSTATE 40001), with a small
// attempt-scaled backoff. Other errors (including unique violations) propagate
// immediately. Mirrors v11 util/DeadlockRetry.
func (s *VodService) withDeadlockRetry(work func() error) error {
	for attempt := 1; ; attempt++ {
		err := work()
		if err == nil || !isDeadlock(err) || attempt >= deadlockRetryLimit {
			return err
		}
		time.Sleep(time.Duration(attempt) * 10 * time.Millisecond)
	}
}

// isDeadlock reports whether err is a MySQL 1213 deadlock or 40001
// serialization failure.
func isDeadlock(err error) bool {
	var me *mysql.MySQLError
	if errors.As(err, &me) {
		return me.Number == 1213
	}
	s := err.Error()
	return strings.Contains(s, "1213") || strings.Contains(s, "40001")
}
