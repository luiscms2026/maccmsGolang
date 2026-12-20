package pushdispatchdue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/redis/go-redis/v9"
)

// NotifyPushQueueName is the v11 queue name for Web Push batch delivery
// (QueueRegistry ENTRIES['notify.push'], role=queue). It is the single literal
// this enqueuer pushes onto; service/jobs/task Registry pins its registration.
// The physical list key follows think-queue's {queues:<name>} hash-tag shape so
// the Go worker consumes the same list.
const NotifyPushQueueName = "notify.push"

// notifyPushPayload is the job payload the SendBatch consumer reads (v11 PushJob
// data ['queue_id'=>..., 'batch_size'=>...]). It deliberately does NOT carry a
// starting cursor — push_queue.last_id is the authoritative progress and is
// always re-read from the row.
type notifyPushPayload struct {
	QueueID   int64 `json:"queue_id"`
	BatchSize int   `json:"batch_size"`
}

// valkeyQueueClient is the narrow Valkey command surface the enqueuer needs
// (RPush only — no POP/DEL/FLUSH, so a mis-wired producer can never drain or
// clear the queue).
type valkeyQueueClient interface {
	RPush(ctx context.Context, key string, values ...any) error
}

// ValkeyEnqueuer pushes notify.push jobs onto the queue list. It implements the
// Enqueuer contract over a real Valkey RPUSH.
type ValkeyEnqueuer struct {
	client valkeyQueueClient
	prefix string
}

// NewValkeyEnqueuer returns a ValkeyEnqueuer over the given client. prefix is
// the project/environment key prefix applied uniformly to the queue list key; an
// empty prefix yields the bare v11 `{queues:notify.push}` key.
func NewValkeyEnqueuer(client valkeyQueueClient, prefix string) *ValkeyEnqueuer {
	return &ValkeyEnqueuer{client: client, prefix: prefix}
}

// NewValkeyEnqueuerFromRedis returns an Enqueuer backed by a go-redis command
// surface (any *redis.Client, *redis.ClusterClient or redis.UniversalClient). It
// is the production wiring the integrator passes into the command.
func NewValkeyEnqueuerFromRedis(cmd redis.Cmdable, prefix string) Enqueuer {
	v := NewValkeyEnqueuer(redisQueueClient{cmd: cmd}, prefix)
	return v.Enqueue
}

// Enqueue implements Enqueuer: it serializes {queue_id, batch_size} and RPUSHes
// it onto the notify.push list. A nil client fails closed (an error, never a
// silent no-op).
func (v *ValkeyEnqueuer) Enqueue(ctx context.Context, queueID int64, batchSize int) error {
	if v.client == nil {
		return errors.New("pushdispatchdue: valkey enqueuer: nil client")
	}
	payload, err := json.Marshal(notifyPushPayload{QueueID: queueID, BatchSize: batchSize})
	if err != nil {
		return fmt.Errorf("pushdispatchdue: valkey enqueuer: marshal payload: %w", err)
	}
	if err := v.client.RPush(ctx, v.queueKey(), payload); err != nil {
		return fmt.Errorf("pushdispatchdue: valkey enqueuer: rpush %s: %w", v.queueKey(), err)
	}
	return nil
}

// queueKey returns the physical list key (think-queue {queues:<name>} shape).
func (v *ValkeyEnqueuer) queueKey() string {
	return v.prefix + "{queues:" + NotifyPushQueueName + "}"
}

// redisQueueClient adapts a go-redis command surface to the plain
// valkeyQueueClient interface. The zero value is not usable; construct via
// NewValkeyEnqueuerFromRedis.
type redisQueueClient struct {
	cmd redis.Cmdable
}

// errNilRedisClient is returned when the adapted command surface is nil.
var errNilRedisClient = errors.New("pushdispatchdue: valkey enqueuer: nil redis client")

func (r redisQueueClient) RPush(ctx context.Context, key string, values ...any) error {
	if r.cmd == nil {
		return errNilRedisClient
	}
	args := make([]any, 0, len(values))
	args = append(args, values...)
	return r.cmd.RPush(ctx, key, args...).Err()
}
