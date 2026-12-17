package aicontent

import (
	"context"
	"fmt"
	"sync"
)

// MemoryRepo is an in-memory Repository for tests and local development. It
// simulates the vod table (name/blurb/content) and the content_tag read, and
// records every Enqueue it is asked to perform. It is not shared across
// processes and must not be used to persist real data.
type MemoryRepo struct {
	mu      sync.Mutex
	vods    map[int64]Vod
	tags    map[int64][]string
	findErr error
	tagErr  error
}

// NewMemoryRepo returns an empty MemoryRepo.
func NewMemoryRepo() *MemoryRepo {
	return &MemoryRepo{
		vods: make(map[int64]Vod),
		tags: make(map[int64][]string),
	}
}

// SeedVod seeds a vod row's descriptive fields.
func (m *MemoryRepo) SeedVod(id int64, v Vod) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.vods[id] = v
}

// SeedTags seeds the tag names for a vod.
func (m *MemoryRepo) SeedTags(id int64, names []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tags[id] = append([]string(nil), names...)
}

// SetFindErr installs a test hook returned by FindVod.
func (m *MemoryRepo) SetFindErr(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.findErr = err
}

// SetTagErr installs a test hook returned by TagNames.
func (m *MemoryRepo) SetTagErr(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tagErr = err
}

// FindVod implements Repository.
func (m *MemoryRepo) FindVod(_ context.Context, id int64) (Vod, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.findErr != nil {
		return Vod{}, false, m.findErr
	}
	v, ok := m.vods[id]
	return v, ok, nil
}

// TagNames implements Repository.
func (m *MemoryRepo) TagNames(_ context.Context, id int64) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.tagErr != nil {
		return nil, m.tagErr
	}
	return append([]string(nil), m.tags[id]...), nil
}

// RecordingEnqueuer records every Enqueue call and returns a configurable
// error. It is the test double for the suggestion enqueue.
type RecordingEnqueuer struct {
	mu    sync.Mutex
	calls []EnqueueCall
	err   error
}

// EnqueueCall is one recorded enqueue: mid, type and the rids in order.
type EnqueueCall struct {
	Mid  int64
	Type string
	RIDs []int64
}

// NewRecordingEnqueuer returns an empty RecordingEnqueuer.
func NewRecordingEnqueuer() *RecordingEnqueuer {
	return &RecordingEnqueuer{calls: []EnqueueCall{}}
}

// SetErr installs a fixed error returned by every Enqueue. A nil error means
// success.
func (r *RecordingEnqueuer) SetErr(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.err = err
}

// Enqueue records the call and returns the configured error.
func (r *RecordingEnqueuer) Enqueue(_ context.Context, mid int64, typ string, rids []int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, EnqueueCall{Mid: mid, Type: typ, RIDs: append([]int64(nil), rids...)})
	return r.err
}

// Calls returns a copy of the recorded enqueue calls in order.
func (r *RecordingEnqueuer) Calls() []EnqueueCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]EnqueueCall, len(r.calls))
	copy(out, r.calls)
	return out
}

// String renders an EnqueueCall for test diagnostics.
func (c EnqueueCall) String() string {
	return fmt.Sprintf("mid=%d type=%s rids=%v", c.Mid, c.Type, c.RIDs)
}
