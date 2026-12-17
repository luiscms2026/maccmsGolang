package quota

import (
	"context"
	"errors"
	"testing"
)

func TestMiddlewarePassesWithinLimitsAndCallsNext(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService(t, fixedClock(2026, 9, 20, 12, 0, 0), nil)
	m := NewMiddleware(svc, 1000, 60)

	called := false
	if err := m.Handle(ctx, testAppID, 5, func(context.Context) error {
		called = true
		return nil
	}); err != nil {
		t.Fatalf("Handle = %v, want nil", err)
	}
	if !called {
		t.Fatal("next not called when within limits")
	}
}

func TestMiddlewareReturnsNextError(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService(t, fixedClock(2026, 9, 20, 12, 0, 0), nil)
	m := NewMiddleware(svc, 1000, 60)

	sentinel := errors.New("downstream")
	if err := m.Handle(ctx, testAppID, 5, func(context.Context) error { return sentinel }); !errors.Is(err, sentinel) {
		t.Fatalf("Handle = %v, want the next handler's error", err)
	}
}

func TestMiddlewareEnforcesQuota(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService(t, fixedClock(2026, 9, 20, 12, 0, 0), nil)
	m := NewMiddleware(svc, 1000, 60)

	if err := m.Handle(ctx, testAppID, 1, func(context.Context) error { return nil }); err != nil {
		t.Fatalf("call 1 = %v, want nil", err)
	}
	called := false
	err := m.Handle(ctx, testAppID, 1, func(context.Context) error {
		called = true
		return nil
	})
	if !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("call 2 = %v, want ErrQuotaExceeded", err)
	}
	if called {
		t.Fatal("next called on a quota-exceeded request")
	}
}

func TestMiddlewareRateLimitPropagates(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService(t, fixedClock(2026, 9, 20, 12, 0, 0), nil)
	// rateMax=1: second call is rate-limited.
	m := NewMiddleware(svc, 1, 60)

	if err := m.Handle(ctx, testAppID, 1000, func(context.Context) error { return nil }); err != nil {
		t.Fatalf("call 1 = %v, want nil", err)
	}
	err := m.Handle(ctx, testAppID, 1000, func(context.Context) error { return nil })
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("call 2 = %v, want ErrRateLimited", err)
	}
}

func TestMiddlewareNilNextActsAsGuard(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService(t, fixedClock(2026, 9, 20, 12, 0, 0), nil)
	m := NewMiddleware(svc, 1000, 60)

	if err := m.Handle(ctx, testAppID, 5, nil); err != nil {
		t.Fatalf("Handle(nil next) = %v, want nil (pure guard)", err)
	}
}

// TestMiddlewareNilQuotaRefusesStartup locks the P1-1 fix (17-open.md §H
// 「拒绝启动而非运行时抛异常」): constructing a quota middleware without a
// quota service panics at assembly time, so a half-wired route fails before any
// request is served.
func TestMiddlewareNilQuotaRefusesStartup(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("NewMiddleware(nil, …) = no panic, want refuse-startup panic")
		}
	}()
	NewMiddleware(nil, 1000, 60)
}
