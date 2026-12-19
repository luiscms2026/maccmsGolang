package meilireindex

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/meiliadmin"
)

// ——— fakes ———

// fakeLock scripts Acquire (token + error) and records every Release.
type fakeLock struct {
	token      string
	acquireErr error
	released   []string
}

func (f *fakeLock) Acquire(context.Context) (string, error) { return f.token, f.acquireErr }
func (f *fakeLock) Release(_ context.Context, token string) (bool, error) {
	f.released = append(f.released, token)
	return true, nil
}

// fakeReindexer scripts Run (result + error) and records the last invocation.
type fakeReindexer struct {
	res      meiliadmin.ReindexResult
	err      error
	ran      bool
	gotBatch int
}

func (f *fakeReindexer) Run(_ context.Context, batchSize int) (meiliadmin.ReindexResult, error) {
	f.ran = true
	f.gotBatch = batchSize
	return f.res, f.err
}

func completeResult() meiliadmin.ReindexResult {
	return meiliadmin.ReindexResult{
		IndexUID:       "content_zh-hans",
		Interrupted:    false,
		TotalProcessed: 7,
		ElapsedMS:      42,
		Modules: []meiliadmin.ModuleResult{
			{Table: "vod", TotalVisible: 1, Processed: 1},
			{Table: "art", TotalVisible: 1, Processed: 1},
			{Table: "topic", TotalVisible: 1, Processed: 1},
			{Table: "actor", TotalVisible: 1, Processed: 1},
			{Table: "role", TotalVisible: 1, Processed: 1},
			{Table: "website", TotalVisible: 1, Processed: 1},
			{Table: "manga", TotalVisible: 1, Processed: 1},
		},
	}
}

// ——— positive ———

func TestRunComplete(t *testing.T) {
	reindex := &fakeReindexer{res: completeResult()}
	lock := &fakeLock{token: "tok-1"}
	cmd := New(lock, reindex)

	res, err := cmd.Run(context.Background(), DefaultBatchSize)
	if err != nil {
		t.Fatalf("Run error = %v, want nil", err)
	}
	if res.ExitCode != ExitOK {
		t.Fatalf("ExitCode = %d, want %d", res.ExitCode, ExitOK)
	}
	if res.Interrupted {
		t.Fatalf("Interrupted = true, want false")
	}
	if res.TotalProcessed != 7 || res.IndexUID != "content_zh-hans" || len(res.Modules) != 7 {
		t.Fatalf("Result = %+v, want 7 modules and total 7", res)
	}
	if !reindex.ran || reindex.gotBatch != DefaultBatchSize {
		t.Fatalf("reindex ran=%v batch=%d, want ran with batch %d", reindex.ran, reindex.gotBatch, DefaultBatchSize)
	}
	if len(lock.released) != 1 || lock.released[0] != "tok-1" {
		t.Fatalf("release = %v, want [tok-1]", lock.released)
	}
	if !strings.Contains(res.Summary(), "重建完成") || !strings.Contains(res.Summary(), "共处理 7 行") {
		t.Fatalf("Summary = %q, want 重建完成 + 共处理 7 行", res.Summary())
	}
}

// ——— batch-size ———

func TestRunBatchSizeOutOfRange(t *testing.T) {
	for _, n := range []int{0, -1, MinBatchSize - 1, MaxBatchSize + 1} {
		reindex := &fakeReindexer{res: completeResult()}
		cmd := New(&fakeLock{token: "tok"}, reindex)
		res, err := cmd.Run(context.Background(), n)
		if !errors.Is(err, ErrInvalidBatchSize) {
			t.Fatalf("Run(batch=%d) err = %v, want ErrInvalidBatchSize", n, err)
		}
		if res.ExitCode != ExitFailure {
			t.Fatalf("Run(batch=%d) ExitCode = %d, want %d", n, res.ExitCode, ExitFailure)
		}
		if reindex.ran {
			t.Fatalf("Run(batch=%d) reindex ran, want not (invalid arg must abort before run)", n)
		}
	}
}

func TestRunBatchSizeBoundaryValid(t *testing.T) {
	for _, n := range []int{MinBatchSize, MaxBatchSize} {
		reindex := &fakeReindexer{res: completeResult()}
		cmd := New(&fakeLock{token: "tok"}, reindex)
		res, err := cmd.Run(context.Background(), n)
		if err != nil {
			t.Fatalf("Run(batch=%d) err = %v, want nil", n, err)
		}
		if res.ExitCode != ExitOK || !reindex.ran || reindex.gotBatch != n {
			t.Fatalf("Run(batch=%d) = exit %d ran %v batch %d, want ok with batch %d", n, res.ExitCode, reindex.ran, reindex.gotBatch, n)
		}
	}
}

func TestParseBatchSize(t *testing.T) {
	cases := []struct {
		in   string
		want int
		err  bool
	}{
		{"500", 500, false},
		{"1", 1, false},
		{"5000", 5000, false},
		{"0", 0, true},
		{"5001", 0, true},
		{"-1", 0, true},
		{"abc", 0, true},
		{"", 0, true},
		{"500.0", 0, true},
		{" 500", 0, true}, // v11 FILTER_VALIDATE_INT rejects whitespace
	}
	for _, c := range cases {
		got, err := ParseBatchSize(c.in)
		if c.err {
			if !errors.Is(err, ErrInvalidBatchSize) {
				t.Fatalf("ParseBatchSize(%q) err = %v, want ErrInvalidBatchSize", c.in, err)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Fatalf("ParseBatchSize(%q) = %d, %v; want %d, nil", c.in, got, err, c.want)
		}
	}
}

// ——— lock fail-closed ———

func TestRunLockContention(t *testing.T) {
	reindex := &fakeReindexer{res: completeResult()}
	cmd := New(&fakeLock{token: ""}, reindex) // contended

	res, err := cmd.Run(context.Background(), DefaultBatchSize)
	if err == nil || meiliadmin.Code(err) != meiliadmin.CodeMeiliOperationInProgress {
		t.Fatalf("Run err = %v, want meili_operation_in_progress", err)
	}
	if res.ExitCode != ExitFailure {
		t.Fatalf("ExitCode = %d, want %d", res.ExitCode, ExitFailure)
	}
	if reindex.ran {
		t.Fatal("reindex ran despite contended lock (fail-closed violated)")
	}
}

func TestRunLockAcquireFailure(t *testing.T) {
	reindex := &fakeReindexer{res: completeResult()}
	cmd := New(&fakeLock{acquireErr: errors.New("valkey: connection refused")}, reindex)

	res, err := cmd.Run(context.Background(), DefaultBatchSize)
	if err == nil || !strings.Contains(err.Error(), "acquire operation lock") {
		t.Fatalf("Run err = %v, want acquire-lock failure", err)
	}
	if res.ExitCode != ExitFailure || reindex.ran {
		t.Fatalf("ExitCode=%d reindex.ran=%v, want exit 1 and not run", res.ExitCode, reindex.ran)
	}
}

func TestRunNilLockFailClosed(t *testing.T) {
	reindex := &fakeReindexer{res: completeResult()}
	cmd := New(nil, reindex)

	res, err := cmd.Run(context.Background(), DefaultBatchSize)
	if err == nil || meiliadmin.Code(err) != meiliadmin.CodeMeiliOperationInProgress {
		t.Fatalf("Run err = %v, want meili_operation_in_progress (nil lock fail-closed)", err)
	}
	if res.ExitCode != ExitFailure || reindex.ran {
		t.Fatalf("ExitCode=%d reindex.ran=%v, want exit 1 and not run", res.ExitCode, reindex.ran)
	}
}

func TestRunNilReindexerFailClosed(t *testing.T) {
	cmd := New(&fakeLock{token: "tok"}, nil)

	res, err := cmd.Run(context.Background(), DefaultBatchSize)
	if err == nil || !strings.Contains(err.Error(), "not wired") {
		t.Fatalf("Run err = %v, want reindex-not-wired failure", err)
	}
	if res.ExitCode != ExitFailure {
		t.Fatalf("ExitCode = %d, want %d", res.ExitCode, ExitFailure)
	}
}

// ——— init failure ———

func TestRunInitFailure(t *testing.T) {
	host := "10.99.99.99:7700"
	reindex := &fakeReindexer{err: errors.New("dial tcp " + host + ": connection refused")}
	lock := &fakeLock{token: "tok-1"}
	cmd := New(lock, reindex)

	res, err := cmd.Run(context.Background(), DefaultBatchSize)
	if err == nil || !strings.Contains(err.Error(), "初始化索引失败") {
		t.Fatalf("Run err = %v, want 初始化索引失败 wrap", err)
	}
	if res.ExitCode != ExitFailure {
		t.Fatalf("ExitCode = %d, want %d", res.ExitCode, ExitFailure)
	}
	if !errors.Is(err, reindex.err) {
		t.Fatalf("errors.Is(%v, cause) = false, want true (cause preserved)", err)
	}
	// The lock must still be released on the failure path (v11 finally).
	if len(lock.released) != 1 || lock.released[0] != "tok-1" {
		t.Fatalf("release = %v, want [tok-1] (lock released on init failure)", lock.released)
	}
}

// ——— interruption ———

func TestRunInterruptedFlag(t *testing.T) {
	res := completeResult()
	res.Interrupted = true
	res.TotalProcessed = 3
	cmd := New(&fakeLock{token: "tok"}, &fakeReindexer{res: res})

	out, err := cmd.Run(context.Background(), DefaultBatchSize)
	if err != nil {
		t.Fatalf("Run err = %v, want nil (interrupt is a result, not an error)", err)
	}
	if out.ExitCode != ExitInterrupted || !out.Interrupted {
		t.Fatalf("ExitCode=%d Interrupted=%v, want 130/true", out.ExitCode, out.Interrupted)
	}
	if !strings.Contains(out.Summary(), "被中断") {
		t.Fatalf("Summary = %q, want 被中断", out.Summary())
	}
}

func TestRunContextCancelInterrupt(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // signal (SIGINT/SIGTERM → context cancel)
	// Partial progress gathered before the stop must survive the interrupt.
	partial := completeResult()
	partial.TotalProcessed = 3
	partial.Modules = partial.Modules[:2]
	reindex := &fakeReindexer{err: context.Canceled, res: partial}
	cmd := New(&fakeLock{token: "tok"}, reindex)

	out, err := cmd.Run(ctx, DefaultBatchSize)
	if err != nil {
		t.Fatalf("Run err = %v, want nil (ctx cancel is interruption, not failure)", err)
	}
	if out.ExitCode != ExitInterrupted || !out.Interrupted {
		t.Fatalf("ExitCode=%d Interrupted=%v, want 130/true", out.ExitCode, out.Interrupted)
	}
	if out.TotalProcessed != 3 || out.IndexUID != "content_zh-hans" || len(out.Modules) != 2 {
		t.Fatalf("partial progress = %+v, want total 3 + index uid + 2 modules preserved", out)
	}
	if !strings.Contains(out.Summary(), "被中断") || !strings.Contains(out.Summary(), "已处理 3 行") {
		t.Fatalf("Summary = %q, want 被中断 + 已处理 3 行", out.Summary())
	}
}

// ——— per-module failure visibility (v11: module failed but command exits 0) ———

func TestRunModuleFailureVisible(t *testing.T) {
	res := completeResult()
	res.Modules[3] = meiliadmin.ModuleResult{Table: "actor", TotalVisible: 1, Processed: 0, Failed: true, Error: "meili: push timeout"}
	cmd := New(&fakeLock{token: "tok"}, &fakeReindexer{res: res})

	out, err := cmd.Run(context.Background(), DefaultBatchSize)
	if err != nil {
		t.Fatalf("Run err = %v, want nil (per-module failure is reported, not a command failure)", err)
	}
	if out.ExitCode != ExitOK {
		t.Fatalf("ExitCode = %d, want %d", out.ExitCode, ExitOK)
	}
	if !strings.Contains(out.Summary(), "actor") || !strings.Contains(out.Summary(), "推送失败") {
		t.Fatalf("Summary = %q, want the failed module visibly reported", out.Summary())
	}
}
