package mpt

import (
	"context"
	"fmt"
	"sync"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
)

// MemoryRepo is an in-memory Repository for tests and local development. It
// simulates plugin.status, plugin_mpt_rule, plugin_mpt_unlock and
// content_relation, and counts the points debits it performs. It is not shared
// across processes and must not be used to persist real data.
type MemoryRepo struct {
	mu        sync.Mutex
	enabled   bool
	rules     map[int64]Rule
	topics    map[int64][]int64 // vodID -> topic ids
	unlocks   map[string]bool   // "userID:scopeType:scopeID"
	debits    int               // number of actual debits performed
	ledger    map[string]bool   // full ledger idempotency keys ({biz}:{uid}:{callerKey}) already debited
	unlockErr error             // test hook: when non-nil, Unlock returns it without debiting
}

// NewMemoryRepo returns an empty MemoryRepo with the mpt plugin disabled.
func NewMemoryRepo() *MemoryRepo {
	return &MemoryRepo{
		rules:   make(map[int64]Rule),
		topics:  make(map[int64][]int64),
		unlocks: make(map[string]bool),
		ledger:  make(map[string]bool),
	}
}

// SetEnabled sets the mpt plugin enabled state (plugin.status == 2).
func (m *MemoryRepo) SetEnabled(enabled bool) { m.mu.Lock(); defer m.mu.Unlock(); m.enabled = enabled }

// AddRule seeds a plugin_mpt_rule row.
func (m *MemoryRepo) AddRule(r Rule) { m.mu.Lock(); defer m.mu.Unlock(); m.rules[r.ID] = r }

// DeleteRule removes a plugin_mpt_rule row, mirroring the admin delete path so
// tests can reproduce "delete rule A, recreate rule B for the same scope".
func (m *MemoryRepo) DeleteRule(id int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.rules, id)
}

// AddTopicRelation seeds a content_relation row linking vodID to topicID.
func (m *MemoryRepo) AddTopicRelation(vodID, topicID int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.topics[vodID] = append(m.topics[vodID], topicID)
}

// AddUnlock seeds an existing plugin_mpt_unlock row.
func (m *MemoryRepo) AddUnlock(u Unlock) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.unlocks[unlockKey(u.UserID, u.ScopeType, u.ScopeID)] = true
}

// SetUnlockErr installs a test hook returned by Unlock before any debit.
func (m *MemoryRepo) SetUnlockErr(err error) { m.mu.Lock(); defer m.mu.Unlock(); m.unlockErr = err }

// Debits returns the number of actual points debits performed so far.
func (m *MemoryRepo) Debits() int { m.mu.Lock(); defer m.mu.Unlock(); return m.debits }

// IsEnabled implements Repository.
func (m *MemoryRepo) IsEnabled(context.Context) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.enabled, nil
}

// TypeRule implements Repository: the enabled rule with scope_type=type.
func (m *MemoryRepo) TypeRule(_ context.Context, typeID int64) (*Rule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.rules {
		if r.ScopeType == ScopeType && r.ScopeID == typeID && r.Status == RuleEnabled {
			cp := r
			return &cp, nil
		}
	}
	return nil, nil
}

// TopicRules implements Repository: enabled topic rules for the vod's topics.
func (m *MemoryRepo) TopicRules(_ context.Context, vodID int64) ([]Rule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	topicIDs := m.topics[vodID]
	if len(topicIDs) == 0 {
		return nil, nil
	}
	var out []Rule
	for _, r := range m.rules {
		if r.ScopeType != ScopeTopic || r.Status != RuleEnabled {
			continue
		}
		for _, tid := range topicIDs {
			if r.ScopeID == tid {
				out = append(out, r)
				break
			}
		}
	}
	return out, nil
}

// RuleByID implements Repository: any rule by id, regardless of status.
func (m *MemoryRepo) RuleByID(_ context.Context, ruleID int64) (*Rule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.rules[ruleID]; ok {
		cp := r
		return &cp, nil
	}
	return nil, nil
}

// IsUnlocked implements Repository.
func (m *MemoryRepo) IsUnlocked(_ context.Context, userID int64, scopeType string, scopeID int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.unlocks[unlockKey(userID, scopeType, scopeID)], nil
}

// Unlock implements Repository: debit once (idempotent by key) and insert the
// unlock row; a duplicate scope insert is swallowed without a second debit.
func (m *MemoryRepo) Unlock(_ context.Context, userID, ruleID int64, scopeType string, scopeID, points int64, idempotencyKey string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.unlockErr != nil {
		return m.unlockErr
	}

	key := unlockKey(userID, scopeType, scopeID)
	if m.unlocks[key] {
		// Concurrent duplicate: swallow, no double debit (v11 catch
		// DuplicateException; record()'s idempotency key also prevented a debit).
		return nil
	}

	// The points ledger keys idempotency on {bizType}:{uid}:{callerKey}, so the
	// same scope unlocked by two different users must debit twice.
	fullKey := ledger.BuildIdempotencyKey(ledger.BizMptRuleUnlock, userID, idempotencyKey)
	if !m.ledger[fullKey] {
		m.ledger[fullKey] = true
		m.debits++
	}
	m.unlocks[key] = true
	return nil
}

func unlockKey(userID int64, scopeType string, scopeID int64) string {
	return fmt.Sprintf("%d:%s:%d", userID, scopeType, scopeID)
}
