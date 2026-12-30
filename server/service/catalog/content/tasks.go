package content

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/batch"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/batchapply"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Task struct {
	ID           int64      `json:"task_id"`
	Resource     string     `json:"-"`
	Status       int        `json:"-"`
	Request      string     `json:"-"`
	Matched      int64      `json:"matched"`
	Processed    int64      `json:"processed"`
	Updated      int64      `json:"updated"`
	CursorID     int32      `json:"-"`
	CreatedBy    uint       `json:"-"`
	ErrorMessage *string    `json:"error_message"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"-"`
	FinishedAt   *time.Time `json:"finished_at"`
}

func (Task) TableName() string { return "content_batch_task" }
func (task Task) View() any {
	return struct {
		Task
		State   string `json:"status"`
		Skipped int64  `json:"skipped"`
	}{task, []string{"queued", "running", "done", "failed"}[task.Status], task.Processed - task.Updated}
}

type FilterChange struct {
	Filter         map[string]any  `json:"filter"`
	Set            map[string]any  `json:"set,omitempty"`
	Recycle        bool            `json:"recycle,omitempty"`
	Restore        bool            `json:"restore,omitempty"`
	Delete         bool            `json:"delete,omitempty"`
	RemovePlayFlag json.RawMessage `json:"remove_play_flag,omitempty"`
	RemoveDownFlag json.RawMessage `json:"remove_down_flag,omitempty"`
	RenamePlayFlag json.RawMessage `json:"rename_play_flag,omitempty"`
	DryRun         bool            `json:"dry_run"`
}

var batchResources = map[string]Entity{"art": Art, "manga": Manga, "website": Website, "vod": {Name: "vod", Mid: 1}}

func (change FilterChange) videoRequest(ids []int32) batch.Request {
	values := batch.Request{}
	values["ids"], _ = json.Marshal(ids)
	if len(change.Set) > 0 {
		values["set"], _ = json.Marshal(change.Set)
	}
	for name, flag := range map[string]bool{"recycle": change.Recycle, "restore": change.Restore, "delete": change.Delete} {
		if flag {
			values[name] = json.RawMessage("true")
		}
	}
	for name, raw := range map[string]json.RawMessage{"remove_play_flag": change.RemovePlayFlag, "remove_down_flag": change.RemoveDownFlag, "rename_play_flag": change.RenamePlayFlag} {
		if raw != nil {
			values[name] = raw
		}
	}
	return values
}

func (change FilterChange) query(database *gorm.DB, resource string) (*gorm.DB, error) {
	entity, valid := batchResources[resource]
	if !valid || change.Filter == nil {
		return nil, ErrBatchInvalid
	}
	operations := 0
	for _, flag := range []bool{change.Recycle, change.Restore, change.Delete} {
		if flag {
			operations++
		}
	}
	videoOnly := change.RemovePlayFlag != nil || change.RemoveDownFlag != nil || change.RenamePlayFlag != nil
	if operations > 1 || operations > 0 && (len(change.Set) > 0 || videoOnly) || resource != "vod" && videoOnly {
		return nil, ErrBatchInvalid
	}
	if resource == "vod" {
		if err := batchapply.New(database).ValidateActions(database.Statement.Context, change.videoRequest([]int32{1})); err != nil {
			return nil, ErrBatchInvalid
		}
	} else if operations == 0 {
		if len(change.Set) == 0 {
			return nil, ErrBatchInvalid
		}
		if _, err := parseChange(entity, change.Set); err != nil {
			return nil, err
		}
	}
	query := database.Table(resource)
	if change.Restore || change.Delete {
		query = query.Where("recycled_at IS NOT NULL")
	} else {
		query = query.Where("recycled_at IS NULL")
	}
	for key, raw := range change.Filter {
		if key == "name" || key == "wd" {
			keyword, ok := raw.(string)
			if !ok || len(keyword) > 255 || strings.TrimSpace(keyword) == "" {
				return nil, ErrBatchInvalid
			}
			escaped := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(strings.TrimSpace(keyword))
			query = query.Where("name LIKE ? ESCAPE '!'", "%"+escaped+"%")
			continue
		}
		if key == "recycled" {
			value, ok := BatchUint(raw, 1)
			if !ok || (value == 1) != (change.Restore || change.Delete) {
				return nil, ErrBatchInvalid
			}
			continue
		}
		limit, allowed := map[string]uint32{"status": 1, "is_locked": 1, "level": 9, "type_id": 65535}[key]
		if resource == "vod" && key == "status" {
			limit = 4
		}
		value, ok := BatchUint(raw, limit)
		if !allowed || !ok {
			return nil, ErrBatchInvalid
		}
		query = query.Where(key+" = ?", value)
	}
	if raw, found := change.Set["type_id"]; found {
		var count int64
		if err := database.Table("type").Where("id=? AND mid=?", raw, entity.Mid).Count(&count).Error; err != nil {
			return nil, err
		}
		if count != 1 {
			return nil, ErrBatchInvalid
		}
	}
	return query, nil
}
func SubmitTask(ctx context.Context, db *gorm.DB, resource string, change FilterChange, admin uint) (Task, error) {
	var task Task
	query, err := change.query(db.WithContext(ctx), resource)
	if err != nil {
		return task, err
	}
	if err = query.Count(&task.Matched).Error; err != nil || change.DryRun {
		return task, err
	}
	encoded, err := json.Marshal(change)
	if err != nil {
		return task, err
	}
	task.CreatedBy = admin
	task.Resource = resource
	task.Request = string(encoded)
	err = db.WithContext(ctx).Create(&task).Error
	return task, err
}
func RunTaskChunk(ctx context.Context, db *gorm.DB, inv WriteInvalidator) (bool, error) {
	return runTaskChunk(ctx, db, inv, 0)
}
func runTaskChunk(ctx context.Context, db *gorm.DB, inv WriteInvalidator, id int64) (bool, error) {
	var task Task
	var cursor int32
	var ids []int32
	var entity Entity
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		selection := tx.Session(&gorm.Session{})
		if id > 0 {
			selection = selection.Where("id=?", id)
		}
		err := selection.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).Where("status IN ? AND resource IN ?", []int{0, 1}, []string{"art", "manga", "website", "vod"}).Order("updated_at,id").Take(&task).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		cursor = task.CursorID
		entity = batchResources[task.Resource]
		var change FilterChange
		decoder := json.NewDecoder(strings.NewReader(task.Request))
		decoder.UseNumber()
		decoder.DisallowUnknownFields()
		if decoder.Decode(&change) != nil || change.DryRun {
			return ErrBatchInvalid
		}
		query, err := change.query(tx, task.Resource)
		if err != nil {
			return err
		}
		if err = query.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id>?", task.CursorID).Order("id").Limit(200).Pluck("id", &ids).Error; err != nil {
			return err
		}
		task.Status = 1
		if len(ids) > 0 {
			if task.Resource == "vod" {
				result, err := batchapply.New(tx).Apply(ctx, change.videoRequest(ids))
				if err != nil {
					return err
				}
				task.Updated += int64(result.Updated)
			} else if change.Recycle || change.Restore || change.Delete {
				bin := New(NewGormStore(tx))
				var affected int64
				switch {
				case change.Recycle:
					affected, err = bin.Recycle(ctx, entity, ids)
				case change.Restore:
					affected, err = bin.Restore(ctx, entity, ids)
				case change.Delete:
					affected, err = bin.Delete(ctx, entity, ids)
				}
				if err != nil {
					return err
				}
				task.Updated += affected
			} else {
				result, err := ApplyBatch(ctx, tx, nil, entity, ids, change.Set)
				if err != nil {
					return err
				}
				task.Updated += int64(result.Updated)
			}
			task.Processed += int64(len(ids))
			task.CursorID = ids[len(ids)-1]
		}
		if len(ids) < 200 {
			now := time.Now()
			task.FinishedAt = &now
			task.Status = 2
		}
		return tx.Save(&task).Error
	})
	if err != nil {
		if task.ID != 0 && ctx.Err() == nil {
			failure := db.WithContext(ctx).Model(&Task{}).Where("id=? AND cursor_id=? AND status IN ?", task.ID, cursor, []int{0, 1}).Updates(map[string]any{"status": 3, "error_message": "批量操作执行失败", "finished_at": time.Now()})
			err = errors.Join(err, failure.Error)
		}
		return false, err
	}
	if len(ids) > 0 && inv != nil {
		_ = inv.BumpDomain(ctx, entity.Name)
		for _, id := range ids {
			_ = inv.InvalidateContent(ctx, entity.Name, id, nil)
		}
		inv.SyncMeili(ctx, int(entity.Mid), ids)
	}
	return task.ID != 0, nil
}
