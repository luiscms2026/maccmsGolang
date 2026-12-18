package collectstore

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/progress"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/run"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// activeStatuses is the collect_run.status set that counts as "active" for the
// start/resume same-params dedupe (v11 assertNoSameParamsActive: queued|running).
var activeStatuses = []int8{int8(progress.Queued), int8(progress.Running)}

// TransactStart implements run.Repository: locks the collect parent row
// (SELECT ... FOR UPDATE), verifies it exists (run.ErrNotFound otherwise), then
// invokes decide with the collect's active runs while the lock is held. A
// non-nil run is inserted (status=running, zero counters) and returned with a
// fresh id and timestamps; a nil run inserts nothing. On MySQL the parent-row
// lock serializes concurrent starts for the same collect_id; on SQLite the
// dialector strips FOR UPDATE and the transaction's write lock provides the
// same serialization.
func (s *Store) TransactStart(ctx context.Context, collectID int64, decide func([]run.ActiveRun) (*run.Run, error)) (*run.Run, error) {
	var out *run.Run
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := lockCollectRow(ctx, tx, collectID); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return run.ErrNotFound
			}
			return err
		}

		active, err := s.activeRuns(ctx, tx, collectID, 0)
		if err != nil {
			return err
		}

		r, err := decide(active)
		if err != nil {
			return err
		}
		if r == nil {
			return nil
		}

		now := s.now()
		m := CollectRun{
			CollectID:   r.CollectID,
			Status:      int8(r.Status),
			Param:       marshalParams(r.Param),
			CurrentPage: r.CurrentPage,
			CreatedAt:   now,
			UpdatedAt:   now,
		}
		if err := tx.Create(&m).Error; err != nil {
			return err
		}
		r.ID = m.ID
		r.CreatedAt = m.CreatedAt
		r.UpdatedAt = m.UpdatedAt
		out = r
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// TransactCancel implements run.Repository: locks the run row, verifies it
// exists (run.ErrNotFound otherwise), then calls decide with its status.
// decide returns true to flip the status to cancelled; the updated run is
// returned.
func (s *Store) TransactCancel(ctx context.Context, runID int64, decide func(progress.Status) (bool, error)) (*run.Run, error) {
	var out *run.Run
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var m CollectRun
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", runID).
			First(&m).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return run.ErrNotFound
			}
			return err
		}

		cancel, err := decide(progress.Status(m.Status))
		if err != nil {
			return err
		}
		if cancel {
			now := s.now()
			if err := tx.Model(&CollectRun{}).Where("id = ?", runID).Updates(map[string]any{
				"status":     int8(progress.Cancelled),
				"updated_at": now,
			}).Error; err != nil {
				return err
			}
			m.Status = int8(progress.Cancelled)
			m.UpdatedAt = now
		}

		r := s.collectRunToRun(m)
		out = &r
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// TransactResume implements run.Repository: reads the run to learn its
// collect_id, locks the collect parent row, then re-locks the run row (the
// same collect-then-run order as start, avoiding deadlocks), verifies both
// exist (run.ErrNotFound otherwise), and invokes decide with the run's
// status/param/current_page plus the collect's OTHER active runs. On success
// the adapter flips status to running and clears last_error, returning the
// updated run and the next page.
func (s *Store) TransactResume(ctx context.Context, runID int64, decide func(run.ResumeView) (int, error)) (*run.Run, int, error) {
	var out *run.Run
	var nextPage int
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Read the run to learn its collect_id (non-locking probe).
		var probe CollectRun
		if err := tx.Where("id = ?", runID).First(&probe).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return run.ErrNotFound
			}
			return err
		}

		// Lock the collect parent row.
		if _, err := lockCollectRow(ctx, tx, probe.CollectID); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return run.ErrNotFound
			}
			return err
		}

		// Re-lock the run row now that the parent is held (collect-then-run).
		var m CollectRun
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", runID).
			First(&m).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return run.ErrNotFound
			}
			return err
		}

		active, err := s.activeRuns(ctx, tx, m.CollectID, runID)
		if err != nil {
			return err
		}

		next, err := decide(run.ResumeView{
			Status:      progress.Status(m.Status),
			Param:       parseParams(m.Param),
			CurrentPage: m.CurrentPage,
			Active:      active,
		})
		if err != nil {
			return err
		}

		now := s.now()
		if err := tx.Model(&CollectRun{}).Where("id = ?", runID).Updates(map[string]any{
			"status":     int8(progress.Running),
			"last_error": "",
			"updated_at": now,
		}).Error; err != nil {
			return err
		}
		m.Status = int8(progress.Running)
		m.LastError = nil
		m.UpdatedAt = now

		r := s.collectRunToRun(m)
		out = &r
		nextPage = next
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	return out, nextPage, nil
}

// Resumable implements run.Repository: the latest run per collect (max id)
// whose status is failed|cancelled, each with its collect name, ordered by run
// id descending and limited to max. A collect whose latest run is active/done
// is excluded (a newer run supersedes an older interrupted one).
func (s *Store) Resumable(ctx context.Context, max int) ([]run.Item, error) {
	if max < 1 {
		max = 1
	}
	var rows []struct {
		CollectRun
		CollectName string `gorm:"column:collect_name"`
	}
	latest := s.db.Model(&CollectRun{}).Select("MAX(id)").Group("collect_id")
	err := s.db.WithContext(ctx).
		Table("collect_run").
		Select("collect_run.*, collect.name AS collect_name").
		Joins("JOIN collect ON collect.id = collect_run.collect_id").
		Where("collect_run.id IN (?)", latest).
		Where("collect_run.status IN ?", []int8{int8(progress.Failed), int8(progress.Cancelled)}).
		Order("collect_run.id DESC").
		Limit(max).
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]run.Item, 0, len(rows))
	for i := range rows {
		out = append(out, run.Item{
			Run:         s.collectRunToRun(rows[i].CollectRun),
			CollectName: rows[i].CollectName,
		})
	}
	return out, nil
}

// lockCollectRow locks the collect parent row (SELECT ... FOR UPDATE) on tx and
// returns it, or gorm.ErrRecordNotFound. On MySQL this is the row-level lock
// that serializes concurrent start/resume for the same collect_id (v11
// lock(true) parent-row lock); on SQLite the dialector strips the FOR clause
// and the transaction's write lock provides the same serialization.
func lockCollectRow(ctx context.Context, tx *gorm.DB, id int64) (*Collect, error) {
	var m Collect
	if err := tx.WithContext(ctx).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ?", id).
		First(&m).Error; err != nil {
		return nil, err
	}
	return &m, nil
}

// activeRuns reads the collect's active (queued|running) runs on tx, optionally
// excluding excludeID (the resume path excludes the run being resumed), as
// []run.ActiveRun.
func (s *Store) activeRuns(ctx context.Context, tx *gorm.DB, collectID, excludeID int64) ([]run.ActiveRun, error) {
	q := tx.WithContext(ctx).
		Where("collect_id = ? AND status IN ?", collectID, activeStatuses)
	if excludeID != 0 {
		q = q.Where("id <> ?", excludeID)
	}
	var rows []CollectRun
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	active := make([]run.ActiveRun, 0, len(rows))
	for i := range rows {
		active = append(active, run.ActiveRun{ID: rows[i].ID, Param: parseParams(rows[i].Param)})
	}
	return active, nil
}
