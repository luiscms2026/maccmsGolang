// Valkey adapter for the customschedule Enqueuer contract: the production queue
// boundary that delivers one run job onto the `custom_schedule.run` list.
//
// The contract it fulfils (defined by the Enqueuer type in service.go and by
// the v11 think-queue Redis connector):
//
//   - the queue name is the registered literal `custom_schedule.run`
//     (task.Registry RoleQueue, jobs/task/registry.go), and the physical list
//     key is v11's `{queues:<name>}` hash-tag shape — the Go worker consumes
//     the same list, so a run is observable as a real RPUSH onto that key;
//   - the payload is {task_id} (v11 RunJob data ['task_id'=>...]), so the
//     consumer can read the already-claimed task row and execute the action
//     without any synchronous execution here;
//   - a nil client or a Valkey failure is returned as an error (fail closed),
//     never a silent no-op — Run turns that into a non-success result, so a
//     failed or missing delivery never surfaces as a false 201 success.
//
// The producer surface is deliberately narrow (RPUSH only): no POP, no DEL and
// no FLUSH command, so a mis-wired producer can never drain or clear the queue.
package customschedule

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/redis/go-redis/v9"
)

// CustomScheduleRunQueueName is the v11 queue name for custom-schedule task
// execution (QueueRegistry ENTRIES['custom_schedule.run'], role=queue). It is
// the single literal this enqueuer pushes onto; task/registry.go already
// registers it (no consumer yet — that worker is the integrator's concern).
const CustomScheduleRunQueueName = "custom_schedule.run"

// customScheduleRunPayload is the job payload a worker consumes to execute a
// custom schedule run: the claimed task id (v11 RunJob data ['task_id'=>...]).
type customScheduleRunPayload struct {
	TaskID int64 `json:"task_id"`
}

// valkeyQueueClient is the narrow Valkey command surface the enqueuer needs:
// RPush (atomic append to the queue list). There is deliberately no POP, no DEL
// and no FLUSH here — the producer can never drain or clear the queue.
type valkeyQueueClient interface {
	RPush(ctx context.Context, key string, values ...any) error
}

// ValkeyEnqueuer pushes custom_schedule.run jobs onto the queue list. It
// implements the Enqueuer contract over a real Valkey RPUSH.
type ValkeyEnqueuer struct {
	client valkeyQueueClient
	prefix string
}

// NewValkeyEnqueuer returns a ValkeyEnqueuer over the given client. prefix is
// the project/environment key prefix applied uniformly to the queue list key
// (01-boundaries.md §4: 键前缀隔离项目/环境/站点); an empty prefix yields the
// bare v11 `{queues:custom_schedule.run}` key.
func NewValkeyEnqueuer(client valkeyQueueClient, prefix string) *ValkeyEnqueuer {
	return &ValkeyEnqueuer{client: client, prefix: prefix}
}

// NewValkeyEnqueuerFromRedis returns an Enqueuer backed by a go-redis command
// surface (any *redis.Client, *redis.ClusterClient or redis.UniversalClient).
// It is the production wiring the router/integrator passes into the Service.
func NewValkeyEnqueuerFromRedis(cmd redis.Cmdable, prefix string) Enqueuer {
	v := NewValkeyEnqueuer(redisQueueClient{cmd: cmd}, prefix)
	return v.Enqueue
}

// Enqueue implements Enqueuer: it serializes {task_id} and RPUSHes it onto the
// custom_schedule.run list. A nil client fails closed (an error, never a
// silent no-op), and a Valkey failure is returned to the caller so Run never
// reports false success.
func (v *ValkeyEnqueuer) Enqueue(ctx context.Context, taskID int64) error {
	if v.client == nil {
		return fmt.Errorf("customschedule: valkey enqueuer: nil client")
	}
	payload, err := json.Marshal(customScheduleRunPayload{TaskID: taskID})
	if err != nil {
		return fmt.Errorf("customschedule: valkey enqueuer: marshal payload: %w", err)
	}
	if err := v.client.RPush(ctx, v.queueKey(), payload); err != nil {
		return fmt.Errorf("customschedule: valkey enqueuer: rpush %s: %w", v.queueKey(), err)
	}
	return nil
}

// queueKey returns the physical list key. think-queue wraps the queue name as
// {queues:<name>} (the hash tag keeps the list and its :delayed/:reserved
// siblings on one cluster slot); the Go worker consumes the same list, so the
// producer writes the same shape under the configured prefix.
func (v *ValkeyEnqueuer) queueKey() string {
	return v.prefix + "{queues:" + CustomScheduleRunQueueName + "}"
}

// redisQueueClient adapts a go-redis command surface to the plain
// valkeyQueueClient interface. The zero value is not usable; construct via
// NewValkeyEnqueuerFromRedis.
type redisQueueClient struct {
	cmd redis.Cmdable
}

// errNilRedisClient is returned when the adapted go-redis command surface is
// nil (a missing dependency), so a NewValkeyEnqueuerFromRedis(nil, ...) wired
// by a mis-configured integrator fails closed at Enqueue time instead of
// panicking on a nil Cmdable call.
var errNilRedisClient = errors.New("customschedule: valkey enqueuer: nil redis client")

func (r redisQueueClient) RPush(ctx context.Context, key string, values ...any) error {
	if r.cmd == nil {
		return errNilRedisClient
	}
	args := make([]any, 0, len(values))
	args = append(args, values...)
	return r.cmd.RPush(ctx, key, args...).Err()
}
