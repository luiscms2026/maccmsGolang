package searchhotrefresh

import (
	"context"
	"errors"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/bufferflush"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/querylog"
)

// ---- fakes (shared with d04_test.go) ----

type fakeFlush struct {
	res     bufferflush.FlushResult
	err     error
	gotName string
}

func (f *fakeFlush) Flush(_ context.Context, name string) (bufferflush.FlushResult, error) {
	f.gotName = name
	return f.res, f.err
}

type fakeHot struct {
	called bool
	err    error
}

func (f *fakeHot) Invalidate(context.Context) error {
	f.called = true
	return f.err
}

// ---- command output tests ----

func TestRunLockedNormal(t *testing.T) {
	fl := &fakeFlush{res: bufferflush.FlushResult{Locked: true, Batches: 3, Rows: 12}}
	hot := &fakeHot{}
	cmd := New(querylog.NewRefresher(fl, hot))

	out, err := cmd.Run(context.Background())
	if err != nil {
		t.Fatalf("Run = %v", err)
	}
	if want := "搜索关键词缓冲：3 个批次，12 行"; out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
	if fl.gotName != querylog.BufferName {
		t.Fatalf("flushed name = %q, want %q", fl.gotName, querylog.BufferName)
	}
	if !hot.called {
		t.Fatal("hot cache not invalidated")
	}
}

func TestRunLockedAborted(t *testing.T) {
	fl := &fakeFlush{res: bufferflush.FlushResult{Locked: true, Batches: 2, Rows: 7, Aborted: true}}
	hot := &fakeHot{}
	cmd := New(querylog.NewRefresher(fl, hot))

	out, err := cmd.Run(context.Background())
	if err != nil {
		t.Fatalf("Run = %v", err)
	}
	if want := "搜索关键词缓冲：2 个批次，7 行（锁被并发接管，剩余留待下一轮）"; out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
}

func TestRunLockedFalseSkips(t *testing.T) {
	fl := &fakeFlush{res: bufferflush.FlushResult{Locked: false}}
	hot := &fakeHot{}
	cmd := New(querylog.NewRefresher(fl, hot))

	out, err := cmd.Run(context.Background())
	if err != nil {
		t.Fatalf("Run = %v", err)
	}
	if want := "已有刷写者在处理搜索关键词缓冲，本次跳过"; out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
	// v11 bumps the hot cache unconditionally, even when another flusher held
	// the lock this pass.
	if !hot.called {
		t.Fatal("hot cache not invalidated on locked=false")
	}
}

func TestRunFlushErrorFailsClosed(t *testing.T) {
	fl := &fakeFlush{err: errors.New("flush failed")}
	hot := &fakeHot{}
	cmd := New(querylog.NewRefresher(fl, hot))

	if _, err := cmd.Run(context.Background()); err == nil {
		t.Fatal("Run = nil, want flush error (fail-closed, no fake success)")
	}
	if hot.called {
		t.Fatal("hot cache invalidated despite flush error")
	}
}

func TestRunNilRefresherFailsClosed(t *testing.T) {
	cmd := New(nil)
	if _, err := cmd.Run(context.Background()); err == nil {
		t.Fatal("Run(nil refresher) = nil, want error")
	}
}

func TestRunNilFlushFailsClosed(t *testing.T) {
	// A refresher with a nil flush service fails closed before touching the
	// hot cache.
	hot := &fakeHot{}
	cmd := New(querylog.NewRefresher(nil, hot))

	if _, err := cmd.Run(context.Background()); err == nil {
		t.Fatal("Run(nil flush) = nil, want error")
	}
	if hot.called {
		t.Fatal("hot cache invalidated despite nil flush")
	}
}

func TestRunNilHotFailsClosed(t *testing.T) {
	// A refresher with a nil hot cache fails closed before draining the buffer
	// (draining here would commit the flush while leaving the hot cache stale).
	fl := &fakeFlush{res: bufferflush.FlushResult{Locked: true, Rows: 1}}
	cmd := New(querylog.NewRefresher(fl, nil))

	if _, err := cmd.Run(context.Background()); err == nil {
		t.Fatal("Run(nil hot) = nil, want error")
	}
	if fl.gotName != "" {
		t.Fatalf("flush was called (name=%q) despite nil hot; want fail-closed before draining", fl.gotName)
	}
}
