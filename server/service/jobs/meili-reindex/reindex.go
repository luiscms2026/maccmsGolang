package meilireindex

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/meiliadmin"
)

// Exit codes mirroring the v11 command (MeiliReindex.php): 0 = complete,
// 1 = invalid batch-size / lock contention / init failure, 130 = interrupted.
const (
	ExitOK          = 0
	ExitFailure     = 1
	ExitInterrupted = 130
)

// Batch-size bounds (v11 MeiliReindexService::DEFAULT/MIN/MAX_BATCH_SIZE).
const (
	DefaultBatchSize = meiliadmin.DefaultBatchSize
	MinBatchSize     = meiliadmin.MinBatchSize
	MaxBatchSize     = meiliadmin.MaxBatchSize
)

// ErrInvalidBatchSize is returned for a non-integer or out-of-range --batch-size
// (v11 MeiliReindex.php exit 1: `--batch-size 必须是 1-5000 之间的整数`).
var ErrInvalidBatchSize = errors.New("--batch-size 必须是 1-5000 之间的整数")

// Reindexer is the narrow full-reindex boundary the command drives.
// meiliadmin.ReindexService satisfies it. It reports the index uid, the
// per-module breakdown and the total processed count; a non-nil error means the
// reindex could not run (init failure), which the command maps to exit 1.
type Reindexer interface {
	Run(ctx context.Context, batchSize int) (meiliadmin.ReindexResult, error)
}

// Lock is the narrow operation-lock boundary (Valkey SET NX EX + token
// compare-and-delete). meiliadmin.MeiliOperationLock satisfies it. Acquire
// returns ("", nil) when another holder owns the lock (contention), and a
// non-nil error only on a Valkey failure.
type Lock interface {
	Acquire(ctx context.Context) (token string, err error)
	Release(ctx context.Context, token string) (bool, error)
}

// Command is the `meili:reindex` command handler (v11 MeiliReindex.php). It
// owns no state that must outlive a run beyond the injected dependencies.
type Command struct {
	lock    Lock
	reindex Reindexer
}

// New returns a Command over lock and reindex. A nil lock is fail-closed: it
// presents as permanently contended so the destructive clear+rebuild never runs
// without cross-process mutual exclusion (never a false "ran anyway").
func New(lock Lock, reindex Reindexer) *Command {
	if lock == nil {
		lock = contendedLock{}
	}
	return &Command{lock: lock, reindex: reindex}
}

// Result is the command outcome: the exit code plus the reindex summary.
type Result struct {
	ExitCode       int
	IndexUID       string
	Interrupted    bool
	TotalProcessed int
	ElapsedMS      int64
	Modules        []meiliadmin.ModuleResult
}

// Run executes the command: validate batch-size → acquire the operation lock →
// run the full reindex → render the outcome. It returns a non-nil error only
// for a fail-closed failure (invalid batch-size, lock contention, lock-store
// failure, missing reindex wiring, or reindex init failure). Interruption
// (reindexer-reported or a cancelled context) is reported as
// Result.Interrupted / ExitInterrupted, never as a fake success.
func (c *Command) Run(ctx context.Context, batchSize int) (Result, error) {
	if batchSize < MinBatchSize || batchSize > MaxBatchSize {
		return Result{ExitCode: ExitFailure}, ErrInvalidBatchSize
	}
	if c.reindex == nil {
		return Result{ExitCode: ExitFailure}, errors.New("meili:reindex: reindex service not wired")
	}

	token, err := c.lock.Acquire(ctx)
	if err != nil {
		return Result{ExitCode: ExitFailure}, fmt.Errorf("meili:reindex: acquire operation lock: %w", err)
	}
	if token == "" {
		return Result{ExitCode: ExitFailure}, meiliadmin.ErrMeiliOperationInProgress
	}
	// Release on every exit path; the token guard makes a stale release a no-op.
	// WithoutCancel mirrors v11's finally: release even after a signal/ctx cancel.
	defer func() { _, _ = c.lock.Release(context.WithoutCancel(ctx), token) }()

	res, err := c.reindex.Run(ctx, batchSize)
	if err != nil {
		if ctx.Err() != nil {
			// Interrupted mid-run (signal → context cancel): report the partial
			// progress the reindexer gathered before it stopped (v11 exit 130).
			return Result{
				ExitCode:       ExitInterrupted,
				IndexUID:       res.IndexUID,
				Interrupted:    true,
				TotalProcessed: res.TotalProcessed,
				ElapsedMS:      res.ElapsedMS,
				Modules:        res.Modules,
			}, nil
		}
		return Result{ExitCode: ExitFailure}, fmt.Errorf("meili:reindex: 初始化索引失败: %w", err)
	}

	interrupted := res.Interrupted || ctx.Err() != nil
	exit := ExitOK
	if interrupted {
		exit = ExitInterrupted
	}
	return Result{
		ExitCode:       exit,
		IndexUID:       res.IndexUID,
		Interrupted:    interrupted,
		TotalProcessed: res.TotalProcessed,
		ElapsedMS:      res.ElapsedMS,
		Modules:        res.Modules,
	}, nil
}

// Summary renders the v11 command output lines for a completed or interrupted
// run: the target index, one <error> line per failed module (visible so a
// partial rebuild is never confused with an all-clean one), and the completion
// line (or the interrupted line with exit 130 semantics).
func (r Result) Summary() string {
	var b strings.Builder
	if r.IndexUID != "" {
		fmt.Fprintf(&b, "目标索引：%s\n", r.IndexUID)
	}
	if r.Interrupted {
		fmt.Fprintf(&b, "被中断：已处理 %d 行，耗时 %dms，索引不完整，请重新运行本命令\n", r.TotalProcessed, r.ElapsedMS)
		return b.String()
	}
	for _, m := range r.Modules {
		if m.Failed {
			fmt.Fprintf(&b, "[%s] 推送失败：%s\n", m.Table, m.Error)
		}
	}
	fmt.Fprintf(&b, "重建完成：共处理 %d 行，耗时 %dms", r.TotalProcessed, r.ElapsedMS)
	return b.String()
}

// ParseBatchSize parses the --batch-size option (v11 filter_var(FILTER_VALIDATE_INT)
// plus the [MinBatchSize, MaxBatchSize] range check). It returns ErrInvalidBatchSize
// for a non-integer or out-of-range value. A missing option should be resolved
// to DefaultBatchSize by the caller before invoking Run.
func ParseBatchSize(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n < MinBatchSize || n > MaxBatchSize {
		return 0, ErrInvalidBatchSize
	}
	return n, nil
}

// contendedLock is the nil-lock fallback: Acquire never acquires, so a command
// constructed without a lock fails closed with ErrMeiliOperationInProgress
// instead of running a destructive clear+rebuild without mutual exclusion.
type contendedLock struct{}

func (contendedLock) Acquire(context.Context) (string, error) { return "", nil }
func (contendedLock) Release(context.Context, string) (bool, error) {
	return false, nil
}
