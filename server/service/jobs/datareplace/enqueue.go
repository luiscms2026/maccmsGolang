package datareplace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/redis/go-redis/v9"
)

// DataReplaceQueueName is the v11 queue name for batch-replace execution
// (QueueRegistry ENTRIES['data.replace'], role=queue-data). It is the single
// literal this enqueuer pushes onto; service/jobs/task Registry pins its
// registration. The physical list key follows think-queue's {queues:<name>}
// hash-tag shape so the Go worker consumes the same list.
const DataReplaceQueueName = "data.replace"

// Enqueuer pushes one data.replace job after a successful submit commits. The
// submit never executes the replace synchronously; the queue consumer reads the
// already-committed task row. A nil enqueuer makes submit fail closed
// (ErrEnqueueUnavailable) instead of silently succeeding.
type Enqueuer func(ctx context.Context, taskID uint64) error

// dataReplacePayload is the job payload a worker consumes (v11 DataReplaceJob
// data ['task_id'=>id]).
type dataReplacePayload struct {
	TaskID uint64 `json:"task_id"`
}

// valkeyQueueClient is the narrow Valkey command surface the enqueuer needs
// (RPush only — no POP/DEL/FLUSH, so a mis-wired producer can never drain or
// clear the queue).
type valkeyQueueClient interface {
	RPush(ctx context.Context, key string, values ...any) error
}

// ValkeyEnqueuer pushes data.replace jobs onto the queue list. It implements the
// Enqueuer contract over a real Valkey RPUSH.
type ValkeyEnqueuer struct {
	client valkeyQueueClient
	prefix string
}

// NewValkeyEnqueuer returns a ValkeyEnqueuer over the given client. prefix is
// the project/environment key prefix applied uniformly to the queue list key
// (01-boundaries.md §4); an empty prefix yields the bare v11
// `{queues:data.replace}` key.
func NewValkeyEnqueuer(client valkeyQueueClient, prefix string) *ValkeyEnqueuer {
	return &ValkeyEnqueuer{client: client, prefix: prefix}
}

// NewValkeyEnqueuerFromRedis returns an Enqueuer backed by a go-redis command
// surface (any *redis.Client, *redis.ClusterClient or redis.UniversalClient).
func NewValkeyEnqueuerFromRedis(cmd redis.Cmdable, prefix string) Enqueuer {
	v := NewValkeyEnqueuer(redisQueueClient{cmd: cmd}, prefix)
	return v.Enqueue
}

// Enqueue implements Enqueuer: it serializes {task_id} and RPUSHes it onto the
// data.replace list. A nil client fails closed (an error, never a silent no-op).
func (v *ValkeyEnqueuer) Enqueue(ctx context.Context, taskID uint64) error {
	if v.client == nil {
		return errors.New("datareplace: valkey enqueuer: nil client")
	}
	payload, err := json.Marshal(dataReplacePayload{TaskID: taskID})
	if err != nil {
		return fmt.Errorf("datareplace: valkey enqueuer: marshal payload: %w", err)
	}
	if err := v.client.RPush(ctx, v.queueKey(), payload); err != nil {
		return fmt.Errorf("datareplace: valkey enqueuer: rpush %s: %w", v.queueKey(), err)
	}
	return nil
}

// queueKey returns the physical list key (think-queue {queues:<name>} shape).
func (v *ValkeyEnqueuer) queueKey() string {
	return v.prefix + "{queues:" + DataReplaceQueueName + "}"
}

// redisQueueClient adapts a go-redis command surface to the plain
// valkeyQueueClient interface.
type redisQueueClient struct {
	cmd redis.Cmdable
}

// errNilRedisClient is returned when the adapted command surface is nil.
var errNilRedisClient = errors.New("datareplace: valkey enqueuer: nil redis client")

func (r redisQueueClient) RPush(ctx context.Context, key string, values ...any) error {
	if r.cmd == nil {
		return errNilRedisClient
	}
	args := make([]any, 0, len(values))
	args = append(args, values...)
	return r.cmd.RPush(ctx, key, args...).Err()
}
