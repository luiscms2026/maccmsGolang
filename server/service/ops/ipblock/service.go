package ipblock

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

// ValkeyClient is the narrow slice of the go-redis client IpBlockService needs
// for the active-state half. redis.UniversalClient (global.GVA_REDIS) satisfies
// it directly; tests use an in-memory double.
type ValkeyClient interface {
	SMembers(ctx context.Context, key string) *redis.StringSliceCmd
	SAdd(ctx context.Context, key string, members ...interface{}) *redis.IntCmd
	SRem(ctx context.Context, key string, members ...interface{}) *redis.IntCmd
	Get(ctx context.Context, key string) *redis.StringCmd
	Set(ctx context.Context, key string, value interface{}, expiration time.Duration) *redis.StatusCmd
	Del(ctx context.Context, keys ...string) *redis.IntCmd
}

// IpBlockService is the create/revoke/query/decision contract for IP blocks.
// Construct with New; the zero value is not usable (client and store must be
// non-nil).
type IpBlockService struct {
	valkey ValkeyClient
	store  Store
	now    func() time.Time
	log    *zap.Logger
}

// Option configures an IpBlockService.
type Option func(*IpBlockService)

// WithClock overrides the time source (used by tests).
func WithClock(now func() time.Time) Option {
	return func(s *IpBlockService) { s.now = now }
}

// WithLogger overrides the failure logger (default zap.NewNop).
func WithLogger(log *zap.Logger) Option {
	return func(s *IpBlockService) { s.log = log }
}

// New builds an IpBlockService over client and store. The integrator passes
// global.GVA_REDIS (a redis.UniversalClient) and a GormStore at wiring time.
func New(client ValkeyClient, store Store, opts ...Option) *IpBlockService {
	s := &IpBlockService{
		valkey: client,
		store:  store,
		now:    time.Now,
		log:    zap.NewNop(),
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// CreateRequest is the input to Create (v11 IpBlockService::create).
type CreateRequest struct {
	IPOrCIDR string
	Reason   string
	// Source is SourceAuto or SourceManual.
	Source string
	// CreatedBy is the operator username snapshot for manual blocks, "system"
	// for auto blocks.
	CreatedBy string
	// DurationSeconds is the block lifetime; nil means "use the default
	// duration" unless Permanent is set. Mutually exclusive with Permanent.
	DurationSeconds *int64
	// Permanent makes expires_at the sentinel and the Valkey entry carry no
	// TTL. Mutually exclusive with DurationSeconds.
	Permanent bool
	// OperatorIP is the current request client IP, used for the manual
	// self-protection guard (ip_block_self); empty disables the check.
	OperatorIP string
}

// Create creates a block (persist the audit row, then activate in Valkey best
// effort) and returns the persisted row. It is idempotent per
// (ip_or_cidr, source): when the same target/source already has an active
// block, the existing row is returned without inserting a new one (issue #824).
func (s *IpBlockService) Create(ctx context.Context, req CreateRequest) (*BlockRow, error) {
	if req.Permanent && req.DurationSeconds != nil {
		return nil, ErrValidationFailed
	}
	if !IsValidIPOrCIDR(req.IPOrCIDR) {
		return nil, ErrValidationFailed
	}
	if req.Source != SourceAuto && req.Source != SourceManual {
		return nil, ErrValidationFailed
	}
	if req.Source == SourceManual && req.OperatorIP != "" && IPMatches(req.OperatorIP, req.IPOrCIDR) {
		return nil, ErrIPBlockSelf
	}

	now := s.now()
	nowStr := now.Format(DateTimeLayout)

	existing, err := s.store.FindActiveByTarget(ctx, req.IPOrCIDR, req.Source, nowStr)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return existing, nil
	}

	var expires string
	var duration *int64
	if req.Permanent {
		expires = PermanentExpiresAt
		duration = nil
	} else {
		d := int64(DefaultDurationSeconds)
		if req.DurationSeconds != nil {
			d = *req.DurationSeconds
		}
		if d < 0 {
			d = 0
		}
		expires = now.Add(time.Duration(d) * time.Second).Format(DateTimeLayout)
		duration = &d
	}

	row := &BlockRow{
		IPOrCIDR:  req.IPOrCIDR,
		Reason:    req.Reason,
		Source:    req.Source,
		CreatedBy: req.CreatedBy,
		ExpiresAt: expires,
		CreatedAt: nowStr,
	}
	if err := s.store.Insert(ctx, row); err != nil {
		return nil, err
	}

	s.activateInValkey(ctx, row.ID, row.IPOrCIDR, row.Reason, row.Source, duration)

	return s.store.FindByID(ctx, row.ID)
}

// Revoke soft-deletes the block (revoked_at/revoked_by) and removes it from
// Valkey. The Valkey removal is best-effort: a Valkey failure only logs, the
// DB row remains the authoritative auditable fact (v11 fail-open symmetry).
// Revoking an already-revoked row succeeds (re-stamps revoked_at), so it is
// idempotent. Returns ErrNotFound when the id does not exist.
func (s *IpBlockService) Revoke(ctx context.Context, id int64, revokedBy string) error {
	if _, err := s.store.FindByID(ctx, id); err != nil {
		return err
	}
	nowStr := s.now().Format(DateTimeLayout)
	if err := s.store.MarkRevoked(ctx, id, nowStr, revokedBy); err != nil {
		return err
	}

	idStr := strconv.FormatInt(id, 10)
	if err := s.valkey.Del(ctx, entryKey(id)).Err(); err != nil {
		s.logWarn("Revoke", "Valkey 摘除失败（DB 已标记解封）", err)
	}
	if err := s.valkey.SRem(ctx, ActiveSetKey, idStr).Err(); err != nil {
		s.logWarn("Revoke", "摘除封禁索引失败", err)
	}
	return nil
}

// RevokeByTarget unbans by target (v11 POST /admin/ip-blocks/unban): revokes
// every active manual block whose ip_or_cidr literally equals ipOrCIDR, and
// returns the count. With no matching rows it returns 0 and no error (idempotent).
func (s *IpBlockService) RevokeByTarget(ctx context.Context, ipOrCIDR, revokedBy string) (int, error) {
	if !IsValidIPOrCIDR(ipOrCIDR) {
		return 0, ErrValidationFailed
	}
	ids, err := s.store.ActiveTargetIDs(ctx, ipOrCIDR, s.now().Format(DateTimeLayout))
	if err != nil {
		return 0, err
	}
	for _, id := range ids {
		if err := s.Revoke(ctx, id, revokedBy); err != nil {
			return 0, err
		}
	}
	return len(ids), nil
}

// List returns the management/audit list, a read-only query over the ip_block
// table. It never mutates state and never consults Valkey.
func (s *IpBlockService) List(ctx context.Context, f ListFilter, page, perPage int) (ListResult, error) {
	rows, total, err := s.store.List(ctx, f, s.now().Format(DateTimeLayout), page, perPage)
	if err != nil {
		return ListResult{}, err
	}
	return ListResult{Items: rows, Total: total}, nil
}

// Find returns one block row by id (read-only), or ErrNotFound.
func (s *IpBlockService) Find(ctx context.Context, id int64) (*BlockRow, error) {
	return s.store.FindByID(ctx, id)
}

// IsBlocked reports whether ip currently hits an active block among the given
// sources. It reads only Valkey and fails open: any Valkey failure (the active
// set read, or an entry read mid-scan) logs a warning and returns nil (allow),
// never querying the database. A non-nil result means "blocked".
//
// sources defaults to {auto, manual} when empty (v11 IpBlockService::isBlocked).
func (s *IpBlockService) IsBlocked(ctx context.Context, ip string, sources []string) *BlockHit {
	if len(sources) == 0 {
		sources = []string{SourceAuto, SourceManual}
	}

	ids, err := s.valkey.SMembers(ctx, ActiveSetKey).Result()
	if err != nil {
		s.logWarn("IsBlocked", "读取 Valkey 失败，本次判定放行", err)
		return nil
	}

	for _, idStr := range ids {
		id, err := strconv.ParseInt(idStr, 10, 64)
		if err != nil {
			continue
		}
		raw, err := s.valkey.Get(ctx, entryKey(id)).Result()
		if err == redis.Nil {
			// TTL-expired entry with a stale id still in the index set:
			// best-effort cleanup, then continue (v11 behavior).
			_ = s.valkey.SRem(ctx, ActiveSetKey, idStr).Err()
			continue
		}
		if err != nil {
			s.logWarn("IsBlocked", "读取 Valkey 失败，本次判定放行", err)
			return nil
		}

		var entry valkeyEntry
		if err := json.Unmarshal([]byte(raw), &entry); err != nil {
			continue
		}
		src := entry.Source
		if src == "" {
			src = legacyEntrySource
		}
		if containsString(sources, src) && IPMatches(ip, entry.IPOrCIDR) {
			return &BlockHit{ID: id, Reason: entry.Reason, Source: src}
		}
	}
	return nil
}

// activateInValkey writes one active block entry plus its index membership.
// Best-effort: a Valkey failure only logs (the DB row is already created and
// is the auditable fact); the operator can re-trigger the block. A nil
// duration writes with no TTL (permanent).
func (s *IpBlockService) activateInValkey(ctx context.Context, id int64, ipOrCIDR, reason, source string, durationSeconds *int64) {
	raw, err := json.Marshal(valkeyEntry{IPOrCIDR: ipOrCIDR, Reason: reason, Source: source})
	if err != nil {
		s.logWarn("activateInValkey", "序列化封禁条目失败", err)
		return
	}
	var ttl time.Duration
	if durationSeconds != nil {
		d := *durationSeconds
		if d < 1 {
			d = 1
		}
		ttl = time.Duration(d) * time.Second
	}
	if err := s.valkey.Set(ctx, entryKey(id), raw, ttl).Err(); err != nil {
		s.logWarn("activateInValkey", "写入 Valkey 失败（DB 记录已创建）", err)
		return
	}
	if err := s.valkey.SAdd(ctx, ActiveSetKey, strconv.FormatInt(id, 10)).Err(); err != nil {
		s.logWarn("activateInValkey", "写入封禁索引失败", err)
	}
}

func (s *IpBlockService) logWarn(method, msg string, err error) {
	if s.log == nil {
		return
	}
	s.log.Warn("IpBlockService "+method+" "+msg,
		zap.Error(err),
	)
}

func entryKey(id int64) string {
	return EntryPrefix + strconv.FormatInt(id, 10)
}
