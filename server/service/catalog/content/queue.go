package content

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

const batchQueue = "{queues:content.batch}"

type delivery struct {
	TaskID int64 `json:"task_id"`
}

func EnqueueTask(ctx context.Context, client redis.UniversalClient, id int64) error {
	if client == nil || id < 1 {
		return errors.New("content batch queue unavailable")
	}
	payload, err := json.Marshal(delivery{TaskID: id})
	if err != nil {
		return err
	}
	return client.RPush(ctx, batchQueue, payload).Err()
}

func ConsumeTask(ctx context.Context, db *gorm.DB, client redis.UniversalClient, inv WriteInvalidator) error {
	if client == nil {
		return errors.New("content batch queue unavailable")
	}
	payload, err := client.BLPop(ctx, 2*time.Second, batchQueue).Result()
	var job delivery
	if errors.Is(err, redis.Nil) {
		var pending Task
		err = db.WithContext(ctx).Select("id").Where("status IN ? AND updated_at < ? AND resource IN ?", []int{0, 1}, time.Now().Add(-time.Minute), []string{"art", "manga", "website", "vod"}).Order("updated_at,id").Take(&pending).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		job.TaskID = pending.ID
	} else if err != nil {
		return err
	} else if len(payload) != 2 || json.Unmarshal([]byte(payload[1]), &job) != nil || job.TaskID <= 0 {
		return ErrBatchInvalid
	}
	for chunk := 0; chunk < 5; chunk++ {
		worked, err := runTaskChunk(ctx, db, inv, job.TaskID)
		if err != nil || !worked {
			return err
		}
	}
	var count int64
	if err := db.WithContext(ctx).Model(&Task{}).Where("id=? AND status=1", job.TaskID).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return nil
	}
	return EnqueueTask(ctx, client, job.TaskID)
}
