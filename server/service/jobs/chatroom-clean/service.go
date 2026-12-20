package chatroomclean

import (
	"context"
	"time"
)

// Store is the persistence boundary for the clean slice. The integrator binds
// it to the real `chat_message` table; GormStore and MemoryStore are the two
// provided adapters. The single method expresses the v11 delete 1:1
// (`Db::name('chat_message')->where('created_at', '<', threshold)->delete()`).
type Store interface {
	// DeleteOlderThan physically removes every chat_message row whose
	// created_at is strictly older than threshold, returning the rows affected.
	DeleteOlderThan(ctx context.Context, threshold time.Time) (int64, error)
}

// RetainDaysResolver resolves config.chatroom.retain_days (v11
// ConfigService::get('chatroom')['retain_days'] cast to int). A non-nil error
// means the config authority is unavailable and the command must fail closed —
// never guess a window and never report a fake success.
type RetainDaysResolver interface {
	RetainDays(ctx context.Context) (int, error)
}

// Cleaner implements the D11 chatroom:clean command body.
type Cleaner struct {
	store   Store
	resolve RetainDaysResolver
	now     func() time.Time // wall clock driving the cutoff (tests override)
}

// New returns a Cleaner backed by store and resolve. now defaults to time.Now.
func New(store Store, resolve RetainDaysResolver) *Cleaner {
	return &Cleaner{store: store, resolve: resolve, now: time.Now}
}

// Clean removes chatroom history older than config.chatroom.retain_days days,
// mirroring v11 ChatroomClean::execute():
//
//   - resolve retain_days; a resolver error propagates verbatim (the command
//     layer maps a non-nil error to a non-zero exit code — fail-closed).
//   - retain_days <= 0: skip — return Result{Skipped: true} with no delete and
//     no store access (the v11 "0 关闭" convention; negative values skip the
//     same way, with no error).
//   - otherwise: DELETE ... WHERE created_at < now - retain_days*86400s, and
//     return the rows affected.
//
// A nil store or nil resolver fails closed with errMissingDependency rather
// than panicking or reporting a fake success.
func (c *Cleaner) Clean(ctx context.Context) (Result, error) {
	if c == nil || c.store == nil || c.resolve == nil {
		return Result{}, errMissingDependency
	}

	days, err := c.resolve.RetainDays(ctx)
	if err != nil {
		return Result{}, err
	}
	if days <= 0 {
		return Result{Skipped: true}, nil
	}

	threshold := c.now().Add(-time.Duration(days) * 86400 * time.Second)
	deleted, err := c.store.DeleteOlderThan(ctx, threshold)
	if err != nil {
		return Result{}, err
	}
	return Result{Deleted: deleted, Days: days}, nil
}
