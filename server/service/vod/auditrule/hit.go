package auditrule

import (
	"context"
	"encoding/base64"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
)

// Buffer name and field registered for the audit-rule-hit slice (v11
// config/buffer.php): vod_audit_rule_hit carries the single "count" field that
// records how many times one encoded member appeared in the flush window.
const (
	NameHit  = "vod_audit_rule_hit"
	FieldHit = "count"
)

// defaultSampleLimit mirrors VodAuditRuleHitService::DEFAULT_SAMPLE_LIMIT and
// the 1..100 bound of VodAuditRuleHitsValidate (limit is optional; out-of-range
// values are a validation_failed 422 rather than silently clamping).
const (
	defaultSampleLimit = 20
	sampleLimitMin     = 1
	sampleLimitMax     = 100
)

// Pending is the drained buffer contents for one name: member → field → delta.
type Pending map[string]map[string]uint32

// Buffer is the hit-accumulation boundary (v11 CounterBuffer). The integrator
// implements it against the Valkey counter hash; MemoryBuffer backs tests. The
// buffer only accumulates and reads pending increments — it never writes the
// business table, which is the Flusher's job.
type Buffer interface {
	// Incr adds by to the pending increment for (name, member, field).
	Incr(ctx context.Context, name, member, field string, by uint32) error
	// Peek returns the pending increment for (name, member, field) without
	// consuming it (0 when nothing is pending).
	Peek(ctx context.Context, name, member, field string) (uint32, error)
	// Drain atomically removes and returns all pending increments for name.
	Drain(ctx context.Context, name string) (Pending, error)
}

// MemoryBuffer is an in-memory Buffer for tests and local development only. It
// is not shared across processes and must not be used to persist real data.
type MemoryBuffer struct {
	mu       sync.Mutex
	counters map[string]map[string]map[string]uint32 // name → field → member → delta
}

// NewMemoryBuffer returns an empty in-memory buffer.
func NewMemoryBuffer() *MemoryBuffer {
	return &MemoryBuffer{counters: make(map[string]map[string]map[string]uint32)}
}

// Incr implements Buffer.
func (b *MemoryBuffer) Incr(_ context.Context, name, member, field string, by uint32) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	fields := b.counters[name]
	if fields == nil {
		fields = make(map[string]map[string]uint32)
		b.counters[name] = fields
	}
	members := fields[field]
	if members == nil {
		members = make(map[string]uint32)
		fields[field] = members
	}
	members[member] += by
	return nil
}

// Peek implements Buffer.
func (b *MemoryBuffer) Peek(_ context.Context, name, member, field string) (uint32, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.counters[name][field][member], nil
}

// Drain implements Buffer.
func (b *MemoryBuffer) Drain(_ context.Context, name string) (Pending, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	fields := b.counters[name]
	delete(b.counters, name)
	if len(fields) == 0 {
		return Pending{}, nil
	}
	out := make(Pending)
	for field, members := range fields {
		for member, delta := range members {
			if out[member] == nil {
				out[member] = make(map[string]uint32)
			}
			out[member][field] = delta
		}
	}
	return out, nil
}

// HitInput is one audit-rule hit to record (v11 VodAuditRuleHitService::record):
// the matched rule's configured action (not the final vod status) and the
// point-in-time name/remark snapshots.
type HitInput struct {
	RuleID   uint32
	RuleName string
	Action   uint8 // 0待审 1通过 2驳回
	VodID    uint32
	VodName  string
	Remark   string
}

// RuleHits is the per-rule hits result (v11 hitsForRule): the hit count plus
// the most recent samples.
type RuleHits struct {
	RuleID  uint32
	Hits    int64
	Samples []Hit
}

// HitPage is the cross-rule hits list result (v11 listHits {items, total}).
type HitPage struct {
	Items []Hit
	Total int64
}

// HitService is the vod_audit_rule_hit read + record slice. record() writes
// only to the buffer (never the business table), so a save is never blocked by
// a hit write; the persisted rows appear only after the Flusher drains and
// flushes the buffer.
type HitService struct {
	db  *gorm.DB
	buf Buffer
}

// NewHitService builds a HitService on db with the given buffer.
func NewHitService(db *gorm.DB, buf Buffer) *HitService {
	return &HitService{db: db, buf: buf}
}

// Record buffers one hit (v11 record): it encodes the member and increments the
// count field, returning without any database write. A buffer failure is
// surfaced (never silently swallowed) so the caller decides the degradation
// policy; the save transaction itself is already committed at this point.
func (s *HitService) Record(ctx context.Context, in HitInput) error {
	return s.buf.Incr(ctx, NameHit, encodeMember(in), FieldHit, 1)
}

// HitsForRule returns the hit count and the most recent samples for a rule
// (v11 hitsForRule). A missing rule id is a 404; limit defaults to 20 and is
// validated to 1..100 (v11 VodAuditRuleHitsValidate).
func (s *HitService) HitsForRule(ctx context.Context, ruleID uint32, limit *int) (RuleHits, error) {
	var cnt int64
	if err := s.db.WithContext(ctx).Model(&Rule{}).Where("id = ?", ruleID).Count(&cnt).Error; err != nil {
		return RuleHits{}, err
	}
	if cnt == 0 {
		return RuleHits{}, &codeError{Code: CodeNotFound}
	}

	l := defaultSampleLimit
	if limit != nil {
		if *limit < sampleLimitMin || *limit > sampleLimitMax {
			return RuleHits{}, &codeError{Code: CodeValidationFailed}
		}
		l = *limit
	}

	var hits int64
	if err := s.db.WithContext(ctx).Model(&Hit{}).Where("rule_id = ?", ruleID).Count(&hits).Error; err != nil {
		return RuleHits{}, err
	}
	var samples []Hit
	if err := s.db.WithContext(ctx).Where("rule_id = ?", ruleID).
		Order("id DESC").Limit(l).Find(&samples).Error; err != nil {
		return RuleHits{}, err
	}
	return RuleHits{RuleID: ruleID, Hits: hits, Samples: samples}, nil
}

// ListHits returns a page of hit records ordered id DESC, optionally filtered
// by rule_id (v11 listHits).
func (s *HitService) ListHits(ctx context.Context, page, perPage int, ruleID *uint32) (HitPage, error) {
	q := func() *gorm.DB {
		d := s.db.WithContext(ctx).Model(&Hit{})
		if ruleID != nil {
			d = d.Where("rule_id = ?", *ruleID)
		}
		return d
	}
	var total int64
	if err := q().Count(&total).Error; err != nil {
		return HitPage{}, err
	}
	var items []Hit
	if err := q().Order("id DESC").
		Offset((page - 1) * perPage).Limit(perPage).
		Find(&items).Error; err != nil {
		return HitPage{}, err
	}
	return HitPage{Items: items, Total: total}, nil
}

// FlushResult reports the outcome of one idempotent hit write-back.
type FlushResult struct {
	// Members is the number of distinct members decoded from the drained chunk.
	Members int
	// Rows is the number of vod_audit_rule_hit rows inserted.
	Rows int
}

// Flusher applies a drained buffer chunk to the vod_audit_rule_hit table (v11
// VodAuditRuleHitFlusher). One Flush drains the buffer and expands each member
// by its count into that many rows; a second Flush over the same buffer is a
// no-op (no double insert). created_at is the flush time, not the real hit time
// (the v11 CounterBuffer count-model skew). The Valkey RENAME/buffer_flush_log
// crash-recovery machinery is owned by the 16-domain shared flusher and left to
// the integrator; this slice provides the observable idempotency and the exact
// member decode + row expansion.
type Flusher struct {
	db  *gorm.DB
	now func() time.Time
}

// NewFlusher returns a Flusher backed by db.
func NewFlusher(db *gorm.DB) *Flusher {
	return &Flusher{db: db, now: time.Now}
}

// Flush drains buf for NameHit and inserts one row per buffered count. It is
// idempotent: the drain happens before any write, so a second Flush over the
// same buffer finds nothing and returns FlushResult{} without touching the
// table. Members that fail to decode are defensively dropped (v11 the same
// member format is only ever produced by Record).
func (f *Flusher) Flush(ctx context.Context, buf Buffer) (FlushResult, error) {
	pending, err := buf.Drain(ctx, NameHit)
	if err != nil {
		return FlushResult{}, err
	}
	if len(pending) == 0 {
		return FlushResult{}, nil
	}

	members := make([]string, 0, len(pending))
	for m := range pending {
		members = append(members, m)
	}
	sort.Strings(members)

	now := f.now()
	rows := make([]Hit, 0, len(members))
	decoded := 0
	for _, member := range members {
		n := pending[member][FieldHit]
		if n == 0 {
			continue
		}
		hit, ok := decodeMember(member)
		if !ok {
			continue
		}
		hit.CreatedAt = &now
		for i := uint32(0); i < n; i++ {
			rows = append(rows, hit)
		}
		decoded++
	}
	if len(rows) == 0 {
		return FlushResult{}, nil
	}
	if err := f.db.WithContext(ctx).Create(&rows).Error; err != nil {
		return FlushResult{}, err
	}
	return FlushResult{Members: decoded, Rows: len(rows)}, nil
}

// encodeMember builds the v11 hit member: "<rule_id>|<vod_id>|<action>|
// <base64(rule_name)>|<base64(vod_name)>|<base64(remark)>". The three free-text
// fields are base64-encoded (standard alphabet, no padding-free variant) so
// arbitrary `|` in names/remarks cannot break the split.
func encodeMember(in HitInput) string {
	return strconv.FormatUint(uint64(in.RuleID), 10) + "|" +
		strconv.FormatUint(uint64(in.VodID), 10) + "|" +
		strconv.FormatUint(uint64(in.Action), 10) + "|" +
		base64.StdEncoding.EncodeToString([]byte(in.RuleName)) + "|" +
		base64.StdEncoding.EncodeToString([]byte(in.VodName)) + "|" +
		base64.StdEncoding.EncodeToString([]byte(in.Remark))
}

// decodeMember reverses encodeMember, truncating the three free-text fields to
// their column widths (v11 mb_substr). ok is false for a malformed member
// (wrong segment count or non-numeric ids/action), which the flusher drops.
func decodeMember(member string) (Hit, bool) {
	parts := strings.SplitN(member, "|", 6)
	if len(parts) != 6 {
		return Hit{}, false
	}
	ruleID, err1 := strconv.ParseUint(parts[0], 10, 32)
	vodID, err2 := strconv.ParseUint(parts[1], 10, 32)
	action, err3 := strconv.ParseUint(parts[2], 10, 8)
	if err1 != nil || err2 != nil || err3 != nil {
		return Hit{}, false
	}
	return Hit{
		RuleID:   uint32(ruleID),
		VodID:    uint32(vodID),
		Action:   uint8(action),
		RuleName: truncateRunes(b64Decode(parts[3]), nameMaxRunes),
		VodName:  truncateRunes(b64Decode(parts[4]), 255),
		Remark:   truncateRunes(b64Decode(parts[5]), remarkMaxRunes),
	}, true
}

// b64Decode is base64_decode($s, true): an invalid encoding yields "" (the v11
// strict decode returns false, which record-side casts to ”).
func b64Decode(s string) string {
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return ""
	}
	return string(raw)
}

// truncateRunes keeps the first n runes of s (PHP mb_substr($s, 0, n)).
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
