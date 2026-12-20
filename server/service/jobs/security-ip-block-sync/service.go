// Package ipblocksync implements the D15「security:ip-block-sync」command body
// (v11 app/common/command/IpBlockSync.php → IpBlockService::syncActiveFromDb).
//
// The pass/block decision reads only Valkey (`security:ip_block:active_ids` +
// `security:ip_block:<id>`); the `ip_block` table is only the auditable event
// record. After a Valkey restart/wipe the permanent list silently stops
// applying, so this command rebuilds the active state from the table — run
// hourly and once after migration (issue #40). It is idempotent.
//
// Unlike create()/revoke()'s best-effort Valkey writes, this command must not
// swallow a Valkey failure: Run/Sync return the error so the schedule.run
// worker marks the run failed and the CLI exits non-zero — never a fake
// success. The request path is unaffected either way (IpAccessGuard still
// fails open).
//
// This package is the command body only. Registering it in the shared
// ScheduleRegistry and wiring it into the schedule.run dispatch switch is the
// integrator's serial concern (shared registry, out of this slice's write
// scope).
package ipblocksync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/ipblock"
	"github.com/redis/go-redis/v9"
)

// Valkey is the narrow command face Sync needs. redis.Cmdable (and therefore
// redis.UniversalClient, e.g. global.GVA_REDIS) satisfies it directly; tests
// use an in-memory double. It deliberately exposes no FLUSH/scan, so a
// mis-wired client cannot clear unrelated keys.
type Valkey interface {
	Type(ctx context.Context, key string) *redis.StatusCmd
	Set(ctx context.Context, key string, value interface{}, expiration time.Duration) *redis.StatusCmd
	SAdd(ctx context.Context, key string, members ...interface{}) *redis.IntCmd
	SMembers(ctx context.Context, key string) *redis.StringSliceCmd
	SRem(ctx context.Context, key string, members ...interface{}) *redis.IntCmd
	Del(ctx context.Context, keys ...string) *redis.IntCmd
}

// Service is the security:ip-block-sync command body. Construct with New; the
// zero value is not usable (source and valkey must be non-nil).
type Service struct {
	source Source
	valkey Valkey
	now    func() time.Time
}

// Option configures a Service.
type Option func(*Service)

// WithClock overrides the time source (used by tests).
func WithClock(now func() time.Time) Option {
	return func(s *Service) { s.now = now }
}

// New builds a Service over the ip_block row source and the Valkey client. The
// integrator passes NewGormSource(db) and global.GVA_REDIS at wiring time.
func New(source Source, valkey Valkey, opts ...Option) *Service {
	s := &Service{
		source: source,
		valkey: valkey,
		now:    time.Now,
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Result summarizes one sync pass (v11 syncActiveFromDb return shape).
type Result struct {
	Activated int // active rows rewritten into Valkey
	Removed   int // stale index members removed (revoked/expired/unknown)
}

// Summary renders the v11 command output line.
func (r Result) Summary() string {
	return fmt.Sprintf("已同步：生效 %d 条，摘除 %d 条", r.Activated, r.Removed)
}

// Run is the command body: it returns the captured output plus its status
// (nil error = exit 0). On any failure it returns a non-nil error and no
// output, so the caller marks the run failed — never a fake success.
func (s *Service) Run(ctx context.Context) (string, error) {
	res, err := s.Sync(ctx)
	if err != nil {
		return "", fmt.Errorf("security:ip-block-sync: %w", err)
	}
	return res.Summary(), nil
}

// Sync rebuilds the Valkey active state from the ip_block table. It is the Go
// equivalent of IpBlockService::syncActiveFromDb:
//
//  1. every `revoked_at IS NULL AND expires_at > now` row is rewritten into
//     Valkey (TTL = remaining seconds; the permanent sentinel carries no TTL);
//  2. the active-index key is repaired if its type was polluted (not a set);
//  3. index members whose row is no longer active (revoked/expired/unknown)
//     have their entry key deleted and are removed from the index set.
//
// Idempotent. Valkey read/write failures are returned (not swallowed) so the
// command reports non-zero — fail-closed.
func (s *Service) Sync(ctx context.Context) (Result, error) {
	if s.source == nil {
		return Result{}, errors.New("ipblocksync: source not wired (missing dependency)")
	}
	if s.valkey == nil {
		return Result{}, errors.New("ipblocksync: valkey not wired (missing dependency)")
	}

	now := s.now()
	nowStr := now.Format(ipblock.DateTimeLayout)

	rows, err := s.source.ActiveRows(ctx, nowStr)
	if err != nil {
		return Result{}, fmt.Errorf("ipblocksync: read active blocks: %w", err)
	}

	// Index-key type pollution: SADD/SMEMBERS against a non-set key fail
	// silently (the command would "succeed" while fixing nothing), so delete a
	// wrongly-typed key first and let the loop below rebuild it as a set.
	keyType, err := s.valkey.Type(ctx, ipblock.ActiveSetKey).Result()
	if err != nil {
		return Result{}, fmt.Errorf("ipblocksync: read active-index type: %w", err)
	}
	if keyType != "none" && keyType != "set" {
		if err := s.valkey.Del(ctx, ipblock.ActiveSetKey).Err(); err != nil {
			return Result{}, fmt.Errorf("ipblocksync: reset polluted active-index: %w", err)
		}
	}

	activeIDs := make(map[int64]struct{}, len(rows))
	for _, row := range rows {
		activeIDs[row.ID] = struct{}{}

		ttl, err := s.ttlFor(row, now)
		if err != nil {
			return Result{}, fmt.Errorf("ipblocksync: block %d: %w", row.ID, err)
		}
		raw, err := json.Marshal(valkeyEntry{IPOrCIDR: row.IPOrCIDR, Reason: row.Reason, Source: row.Source})
		if err != nil {
			return Result{}, fmt.Errorf("ipblocksync: block %d encode: %w", row.ID, err)
		}
		if err := s.valkey.Set(ctx, entryKey(row.ID), raw, ttl).Err(); err != nil {
			return Result{}, fmt.Errorf("ipblocksync: write block %d: %w", row.ID, err)
		}
		if err := s.valkey.SAdd(ctx, ipblock.ActiveSetKey, strconv.FormatInt(row.ID, 10)).Err(); err != nil {
			return Result{}, fmt.Errorf("ipblocksync: index block %d: %w", row.ID, err)
		}
	}

	indexed, err := s.valkey.SMembers(ctx, ipblock.ActiveSetKey).Result()
	if err != nil {
		return Result{}, fmt.Errorf("ipblocksync: read active-index members: %w", err)
	}

	removed := 0
	for _, idStr := range indexed {
		id, parseErr := strconv.ParseInt(idStr, 10, 64)
		if parseErr != nil {
			// Corrupted member (non-numeric): remove it and its entry key.
			if err := s.valkey.Del(ctx, ipblock.EntryPrefix+idStr).Err(); err != nil {
				return Result{}, fmt.Errorf("ipblocksync: delete stray entry %q: %w", idStr, err)
			}
			if err := s.valkey.SRem(ctx, ipblock.ActiveSetKey, idStr).Err(); err != nil {
				return Result{}, fmt.Errorf("ipblocksync: unindex stray member %q: %w", idStr, err)
			}
			removed++
			continue
		}
		if _, ok := activeIDs[id]; ok {
			continue
		}
		if err := s.valkey.Del(ctx, entryKey(id)).Err(); err != nil {
			return Result{}, fmt.Errorf("ipblocksync: delete stale block %d: %w", id, err)
		}
		if err := s.valkey.SRem(ctx, ipblock.ActiveSetKey, idStr).Err(); err != nil {
			return Result{}, fmt.Errorf("ipblocksync: unindex stale block %d: %w", id, err)
		}
		removed++
	}

	return Result{Activated: len(rows), Removed: removed}, nil
}

// valkeyEntry is the JSON value stored under security:ip_block:<id>.
type valkeyEntry struct {
	IPOrCIDR string `json:"ip_or_cidr"`
	Reason   string `json:"reason"`
	Source   string `json:"source"`
}

// ttlFor returns the Valkey TTL for an active row: no TTL (0) for a permanent
// block, otherwise the remaining lifetime in whole seconds, floored at 1
// (v11 max(1, strtotime(expires_at) - now)).
func (s *Service) ttlFor(row ipblock.BlockRow, now time.Time) (time.Duration, error) {
	if row.Permanent() {
		return 0, nil
	}
	expires, err := time.ParseInLocation(ipblock.DateTimeLayout, row.ExpiresAt, now.Location())
	if err != nil {
		return 0, fmt.Errorf("parse expires_at %q: %w", row.ExpiresAt, err)
	}
	remaining := int64(expires.Sub(now) / time.Second)
	if remaining < 1 {
		remaining = 1
	}
	return time.Duration(remaining) * time.Second, nil
}

func entryKey(id int64) string {
	return ipblock.EntryPrefix + strconv.FormatInt(id, 10)
}
