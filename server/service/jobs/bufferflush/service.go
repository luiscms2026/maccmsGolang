package bufferflush

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/buffer"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

// Flush tuning constants (v11 BufferFlushService): a fixed lock TTL with
// per-chunk renewal (30s is ample for the default chunk/max_rows), 7-day log
// retention, and a bounded per-flush cleanup batch.
const (
	lockTTL          = 30 * time.Second
	logRetentionDays = 7
	logCleanupBatch  = 5000
	defaultChunkSize = 500
	defaultMaxRows   = 50000
)

// lock scripts: the lock carries a token; renew and release only act when the
// token still matches, so a lock that expired and was re-acquired by another
// flusher is never renewed or released by the stale holder (v11 renewLock /
// releaseLock).
const (
	renewLockScript   = "if redis.call('GET', KEYS[1]) == ARGV[1] then return redis.call('PEXPIRE', KEYS[1], ARGV[2]) end return 0"
	releaseLockScript = "if redis.call('GET', KEYS[1]) == ARGV[1] then return redis.call('DEL', KEYS[1]) end return 0"
)

// FlushResult reports one flush(name) outcome (v11 flush() return shape).
type FlushResult struct {
	Locked  bool
	Batches int
	Rows    int
	Aborted bool
	// StuckUncleaned is the count of buffer_flush_log rows for this name that
	// are older than the retention window yet still have cleaned_at IS NULL —
	// a signal for human investigation, never auto-deleted.
	StuckUncleaned int64
}

// NameResult is one name's outcome inside FlushAll.
type NameResult struct {
	Name   string
	Result FlushResult
	Err    error
}

// FlushAllResult summarizes a buffer:flush-all pass.
type FlushAllResult struct {
	Names   int          // names in the registry
	Flushed int          // names that actually acquired the lock this pass
	Results []NameResult // per-name outcome (one entry per registered name)
}

// FailedNames returns the names whose flush errored this pass (each kept its
// data in Valkey for the next flush — v11 per-name fault isolation).
func (r FlushAllResult) FailedNames() []NameResult {
	out := make([]NameResult, 0)
	for _, nr := range r.Results {
		if nr.Err != nil {
			out = append(out, nr)
		}
	}
	return out
}

// Summary renders the pass as the v11 buffer:flush-all command output: one line
// per name (an error line for a failed name, "N 个批次，M 行" for a locked
// name, "已有刷写者，本次跳过" for a contended name) plus a total line. The
// schedule.run worker records this text into run.output even though the overall
// pass still exits 0 (v11 BufferFlushAll::execute returns 0 while printing
// per-name <error>/<info> lines), so a failed name is always visible and an
// empty flush ("0 个批次，0 行") is distinguishable from an all-failed flush.
func (r FlushAllResult) Summary() string {
	var b strings.Builder
	for _, nr := range r.Results {
		if nr.Err != nil {
			fmt.Fprintf(&b, "%s：刷写异常，已跳过（%v）\n", nr.Name, nr.Err)
			continue
		}
		if nr.Result.Locked {
			fmt.Fprintf(&b, "%s：%d 个批次，%d 行\n", nr.Name, nr.Result.Batches, nr.Result.Rows)
		} else {
			fmt.Fprintf(&b, "%s：已有刷写者，本次跳过\n", nr.Name)
		}
	}
	fmt.Fprintf(&b, "共处理 %d 个缓冲名（%d 个本次实际拿到锁）", r.Names, r.Flushed)
	return b.String()
}

// valkeyClient is the narrow Valkey command surface the flush service needs.
// Production adapts redis.Cmdable; tests use an in-memory fake. It is
// deliberately read/rename/hdel-shaped — no DEL/FLUSH of the counter hash except
// through the token-guarded lock scripts.
type valkeyClient interface {
	setNX(ctx context.Context, key, value string, ttl time.Duration) (bool, error)
	evalInt(ctx context.Context, script string, keys []string, args ...any) (int64, error)
	getSet(ctx context.Context, key, value string) (string, error)
	exists(ctx context.Context, key string) (bool, error)
	rename(ctx context.Context, key, newKey string) error
	hScanAll(ctx context.Context, key string) (map[string]string, error)
	hDel(ctx context.Context, key string, fields ...string) (int64, error)
	scanMatch(ctx context.Context, pattern string) ([]string, error)
	set(ctx context.Context, key, value string) error
	del(ctx context.Context, key string) error
}

// Service is the D16 shared buffer-flush orchestrator (v11
// BufferFlushService). Flush(name) drains one registered buffer's accumulated
// Valkey increments into its business table in exactly-once batches; FlushAll
// iterates every registered name with per-name fault isolation (v11
// buffer:flush-all). The Service holds no business rule — the per-row merge is
// owned by each registered Flusher.
type Service struct {
	registry  *buffer.Registry
	db        *gorm.DB
	rdb       valkeyClient
	prefix    string
	now       func() time.Time
	chunkSize int
	maxRows   int
	log       *logStore
}

// New returns a Service over rdb (a go-redis command surface) and db (the
// buffer_flush_log + business-table connection). prefix is the
// project/environment key prefix (01-boundaries.md §4). chunkSize/maxRows
// default to v11's buffer.chunk / buffer.max_rows.
func New(registry *buffer.Registry, db *gorm.DB, rdb redis.Cmdable, prefix string) *Service {
	return newService(registry, db, redisValkey{cmd: rdb}, prefix)
}

// newService is the test constructor over a narrow valkeyClient.
func newService(registry *buffer.Registry, db *gorm.DB, rdb valkeyClient, prefix string) *Service {
	return &Service{
		registry:  registry,
		db:        db,
		rdb:       rdb,
		prefix:    prefix,
		now:       time.Now,
		chunkSize: defaultChunkSize,
		maxRows:   defaultMaxRows,
		log:       newLogStore(db),
	}
}

// DefaultRegistry returns the explicit production buffer registry: the three
// buffers whose Go counter/flusher slices are already delivered (vod_hits,
// vod_hits_total, live_hits). Every other v11 config/buffer.php name has no
// delivered Go flusher yet and is deliberately NOT registered — buffer:flush-all
// cannot and must not fake a flush for an unsupported buffer.
func DefaultRegistry() *buffer.Registry {
	return buffer.NewRegistry([]buffer.Entry{
		{Name: "vod_hits", Fields: []string{"hits"}, Flusher: VodHitsFlusher()},
		{Name: "vod_hits_total", Fields: []string{"hits"}, Flusher: VodHitsTotalFlusher()},
		{Name: "live_hits", Fields: []string{"hits"}, Flusher: LiveHitsFlusher()},
		{Name: "comment_reply_count", Fields: []string{"reply_count"}, Flusher: replyFlusher{}},
	})
}

// Flush drains one buffer name (v11 BufferFlushService::flush). It returns an
// error only for a fail-closed precondition (unregistered name, missing db, or
// a real infrastructure failure); a transaction failure inside a chunk rolls
// back that chunk and leaves its members in the flushing hash, so a later Flush
// retries them exactly once — counts are never lost and never double-applied.
func (s *Service) Flush(ctx context.Context, name string) (FlushResult, error) {
	entry, err := s.registry.Entry(name)
	if err != nil {
		return FlushResult{}, err
	}
	fields := entry.Fields
	flusher := entry.Flusher

	if s.db == nil || s.rdb == nil {
		return FlushResult{}, fmt.Errorf("bufferflush: %s: missing dependency (db or valkey not wired)", name)
	}

	lockKey := s.prefix + buffer.LockKey(name)
	token := randomToken()
	acquired, err := s.rdb.setNX(ctx, lockKey, token, lockTTL)
	if err != nil {
		return FlushResult{}, fmt.Errorf("bufferflush: %s: acquire lock: %w", name, err)
	}
	if !acquired {
		return FlushResult{Locked: false}, nil
	}
	// Release on every exit path; the token guard makes a stale release a no-op.
	defer func() { _ = s.releaseLock(ctx, lockKey, token) }()

	// Approximate pending → 0 (does not affect correctness, only early-trigger).
	_, _ = s.rdb.getSet(ctx, s.prefix+buffer.PendingKey(name), "0")

	// Crash recovery first: re-HDEL any member whose business write committed
	// but whose Valkey cleanup never finished, then mark it cleaned.
	if err := s.recoverUncleaned(ctx, name, fields); err != nil {
		return FlushResult{}, err
	}

	batchID, err := s.findLeftoverBatchID(ctx, name, fields)
	if err != nil {
		return FlushResult{}, err
	}
	if batchID == "" {
		batchID, err = s.renameToNewBatch(ctx, name, fields)
		if err != nil {
			return FlushResult{}, err
		}
		if batchID == "" {
			// Nothing pending: normal end.
			res := FlushResult{Locked: true, StuckUncleaned: s.markFlushedAndClean(ctx, name)}
			return res, nil
		}
	}

	exists, maxChunk, err := s.log.maxChunkNo(ctx, batchID)
	if err != nil {
		return FlushResult{}, err
	}
	nextChunkNo := 0
	if exists {
		nextChunkNo = maxChunk + 1
	}

	bres, err := s.processBatch(ctx, name, fields, flusher, batchID, nextChunkNo, lockKey, token)
	if err != nil {
		return FlushResult{}, err
	}

	stuck := s.markFlushedAndClean(ctx, name)
	return FlushResult{Locked: true, Batches: bres.batches, Rows: bres.rows, Aborted: bres.aborted, StuckUncleaned: stuck}, nil
}

// FlushAll iterates every registered name with per-name fault isolation (v11
// BufferFlushAll::execute): one name's failure is recorded and skipped without
// aborting the rest, and the pass reports success — matching v11's exit-0
// contract, where a failed name keeps its data in Valkey for the next flush.
// It returns an error only when it cannot run at all (fail-closed precondition).
func (s *Service) FlushAll(ctx context.Context) (FlushAllResult, error) {
	if s.db == nil || s.rdb == nil {
		return FlushAllResult{}, fmt.Errorf("bufferflush: flush-all: missing dependency (db or valkey not wired)")
	}
	names := s.registry.Names()
	out := FlushAllResult{Names: len(names), Results: make([]NameResult, 0, len(names))}
	for _, name := range names {
		res, err := s.Flush(ctx, name)
		if err != nil {
			out.Results = append(out.Results, NameResult{Name: name, Err: err})
			continue
		}
		if res.Locked {
			out.Flushed++
		}
		out.Results = append(out.Results, NameResult{Name: name, Result: res})
	}
	return out, nil
}

// markFlushedAndClean writes the last-flush timestamp and prunes old cleaned
// ledger rows, returning the stuck-uncleaned signal count.
func (s *Service) markFlushedAndClean(ctx context.Context, name string) int64 {
	_ = s.rdb.set(ctx, s.prefix+buffer.LastFlushKey(name), strconv.FormatInt(s.now().Unix(), 10))
	stuck, err := s.log.cleanupOld(ctx, logRetentionDays, logCleanupBatch, s.now())
	if err != nil {
		return 0
	}
	return stuck
}

type batchResult struct {
	batches int
	rows    int
	aborted bool
}

// processBatch drains one batch's flushing hashes in sorted-member chunks,
// committing each chunk's business upsert and ledger row in one transaction,
// then HDELs the chunk's members and marks it cleaned (v11 processBatch).
// A failed transaction rolls back the chunk and leaves its members in the
// flushing hash for the next flush — exactly-once by construction.
func (s *Service) processBatch(ctx context.Context, name string, fields []string, flusher buffer.Flusher, batchID string, startChunkNo int, lockKey, token string) (batchResult, error) {
	fieldMaps := make(map[string]map[string]string, len(fields))
	for _, field := range fields {
		m, err := s.rdb.hScanAll(ctx, s.prefix+buffer.CounterFlushingKey(name, field, batchID))
		if err != nil {
			return batchResult{}, err
		}
		fieldMaps[field] = m
	}

	memberSet := map[string]struct{}{}
	for _, m := range fieldMaps {
		for member := range m {
			memberSet[member] = struct{}{}
		}
	}
	members := make([]string, 0, len(memberSet))
	for member := range memberSet {
		members = append(members, member)
	}
	sort.Strings(members)
	total := len(members)

	processed, batches, chunkNo, cursor, aborted := 0, 0, startChunkNo, 0, false
	for cursor < total {
		remaining := s.maxRows - processed
		if remaining <= 0 {
			break
		}
		take := min(s.chunkSize, remaining, total-cursor)
		chunkMembers := members[cursor : cursor+take]

		renewed, err := s.renewLock(ctx, lockKey, token)
		if err != nil {
			return batchResult{}, err
		}
		if !renewed {
			// Lock lost: another holder took over. Stop before commit/HDEL.
			aborted = true
			break
		}

		rows := make(map[string]map[string]uint32, len(chunkMembers))
		for _, member := range chunkMembers {
			row := make(map[string]uint32, len(fields))
			for _, field := range fields {
				if raw, ok := fieldMaps[field][member]; ok {
					n, err := strconv.ParseUint(raw, 10, 32)
					if err != nil {
						return batchResult{}, fmt.Errorf("bufferflush: %s: malformed increment %q for member %s: %w", name, raw, member, err)
					}
					row[field] = uint32(n)
				}
			}
			rows[member] = row
		}

		if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := flusher.UpsertChunk(ctx, tx, rows); err != nil {
				return err
			}
			return s.log.insert(ctx, tx, batchID, chunkNo, name, chunkMembers, s.now())
		}); err != nil {
			// Rolled back: business rows unchanged, ledger row absent, members
			// still in the flushing hash → a later Flush retries them once.
			return batchResult{}, err
		}

		for _, field := range fields {
			membersInField := intersect(chunkMembers, fieldMaps[field])
			if len(membersInField) > 0 {
				if _, err := s.rdb.hDel(ctx, s.prefix+buffer.CounterFlushingKey(name, field, batchID), membersInField...); err != nil {
					return batchResult{}, err
				}
			}
		}
		if err := s.log.markCleaned(ctx, batchID, chunkNo, s.now()); err != nil {
			return batchResult{}, err
		}

		processed += len(chunkMembers)
		cursor += len(chunkMembers)
		batches++
		chunkNo++
	}

	if cursor >= total && !aborted {
		for _, field := range fields {
			if err := s.rdb.del(ctx, s.prefix+buffer.CounterFlushingKey(name, field, batchID)); err != nil {
				return batchResult{}, err
			}
		}
	}

	return batchResult{batches: batches, rows: processed, aborted: aborted}, nil
}

// recoverUncleaned replays the Valkey HDEL for every ledger row whose business
// data committed but whose cleanup never finished (cleaned_at IS NULL), then
// marks it cleaned. HDEL of an already-deleted member (or a missing flushing
// hash) is a safe no-op, so this never double-counts (v11 crash points B/C/F).
func (s *Service) recoverUncleaned(ctx context.Context, name string, fields []string) error {
	rows, err := s.log.uncleanedRows(ctx, name)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if len(row.Members) > 0 {
			for _, field := range fields {
				if _, err := s.rdb.hDel(ctx, s.prefix+buffer.CounterFlushingKey(name, field, row.BatchID), row.Members...); err != nil {
					return err
				}
			}
		}
		if err := s.log.markCleaned(ctx, row.BatchID, row.ChunkNo, s.now()); err != nil {
			return err
		}
	}
	return nil
}

// findLeftoverBatchID locates the flushing batch a crashed flush left behind
// (v11 findLeftoverBatchId): any flushing hash of this name whose members were
// not yet fully HDEL'd. The batch id is the suffix after the last ":flushing:".
func (s *Service) findLeftoverBatchID(ctx context.Context, name string, fields []string) (string, error) {
	for _, field := range fields {
		keys, err := s.rdb.scanMatch(ctx, s.prefix+buffer.CounterFlushingPattern(name, field))
		if err != nil {
			return "", err
		}
		for _, key := range keys {
			if idx := strings.LastIndex(key, ":flushing:"); idx >= 0 {
				return key[idx+len(":flushing:"):], nil
			}
		}
	}
	return "", nil
}

// renameToNewBatch atomically renames each field's live counter hash into a
// fresh flushing hash under a new batch id (v11 renameToNewBatch). A concurrent
// increment lands in a fresh counter hash after the RENAME, so it is never lost
// and never double-flushed.
func (s *Service) renameToNewBatch(ctx context.Context, name string, fields []string) (string, error) {
	batchID := s.newBatchID()
	renamed := false
	for _, field := range fields {
		src := s.prefix + buffer.CounterKey(name, field)
		ok, err := s.rdb.exists(ctx, src)
		if err != nil {
			return "", err
		}
		if ok {
			if err := s.rdb.rename(ctx, src, s.prefix+buffer.CounterFlushingKey(name, field, batchID)); err != nil {
				return "", err
			}
			renamed = true
		}
	}
	if renamed {
		return batchID, nil
	}
	return "", nil
}

func (s *Service) renewLock(ctx context.Context, lockKey, token string) (bool, error) {
	n, err := s.rdb.evalInt(ctx, renewLockScript, []string{lockKey}, token, strconv.FormatInt(lockTTL.Milliseconds(), 10))
	if err != nil {
		return false, err
	}
	return n == 1, nil
}

func (s *Service) releaseLock(ctx context.Context, lockKey, token string) error {
	_, err := s.rdb.evalInt(ctx, releaseLockScript, []string{lockKey}, token)
	return err
}

func (s *Service) newBatchID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%d-%s", s.now().UnixNano(), hex.EncodeToString(b[:]))
}

// randomToken returns a random lock token.
func randomToken() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// intersect returns the members in a that also have an entry in m, in a's order.
func intersect(members []string, m map[string]string) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(members))
	for _, member := range members {
		if _, ok := m[member]; ok {
			out = append(out, member)
		}
	}
	return out
}

// redisValkey adapts a go-redis command surface to the narrow valkeyClient.
type redisValkey struct {
	cmd redis.Cmdable
}

func (r redisValkey) setNX(ctx context.Context, key, value string, ttl time.Duration) (bool, error) {
	if r.cmd == nil {
		return false, fmt.Errorf("bufferflush: nil redis client")
	}
	return r.cmd.SetNX(ctx, key, value, ttl).Result()
}

func (r redisValkey) evalInt(ctx context.Context, script string, keys []string, args ...any) (int64, error) {
	if r.cmd == nil {
		return 0, fmt.Errorf("bufferflush: nil redis client")
	}
	return r.cmd.Eval(ctx, script, keys, args...).Int64()
}

func (r redisValkey) getSet(ctx context.Context, key, value string) (string, error) {
	if r.cmd == nil {
		return "", fmt.Errorf("bufferflush: nil redis client")
	}
	return r.cmd.GetSet(ctx, key, value).Result()
}

func (r redisValkey) exists(ctx context.Context, key string) (bool, error) {
	if r.cmd == nil {
		return false, fmt.Errorf("bufferflush: nil redis client")
	}
	n, err := r.cmd.Exists(ctx, key).Result()
	return n > 0, err
}

func (r redisValkey) rename(ctx context.Context, key, newKey string) error {
	if r.cmd == nil {
		return fmt.Errorf("bufferflush: nil redis client")
	}
	return r.cmd.Rename(ctx, key, newKey).Err()
}

func (r redisValkey) hScanAll(ctx context.Context, key string) (map[string]string, error) {
	if r.cmd == nil {
		return nil, fmt.Errorf("bufferflush: nil redis client")
	}
	out := map[string]string{}
	var cursor uint64
	for {
		vals, next, err := r.cmd.HScan(ctx, key, cursor, "", 1000).Result()
		if err != nil {
			return nil, err
		}
		for i := 0; i+1 < len(vals); i += 2 {
			out[vals[i]] = vals[i+1]
		}
		cursor = next
		if cursor == 0 {
			return out, nil
		}
	}
}

func (r redisValkey) hDel(ctx context.Context, key string, fields ...string) (int64, error) {
	if r.cmd == nil {
		return 0, fmt.Errorf("bufferflush: nil redis client")
	}
	return r.cmd.HDel(ctx, key, fields...).Result()
}

func (r redisValkey) scanMatch(ctx context.Context, pattern string) ([]string, error) {
	if r.cmd == nil {
		return nil, fmt.Errorf("bufferflush: nil redis client")
	}
	var out []string
	var cursor uint64
	for {
		keys, next, err := r.cmd.Scan(ctx, cursor, pattern, 100).Result()
		if err != nil {
			return nil, err
		}
		out = append(out, keys...)
		cursor = next
		if cursor == 0 {
			return out, nil
		}
	}
}

func (r redisValkey) set(ctx context.Context, key, value string) error {
	if r.cmd == nil {
		return fmt.Errorf("bufferflush: nil redis client")
	}
	return r.cmd.Set(ctx, key, value, 0).Err()
}

func (r redisValkey) del(ctx context.Context, key string) error {
	if r.cmd == nil {
		return fmt.Errorf("bufferflush: nil redis client")
	}
	return r.cmd.Del(ctx, key).Err()
}
