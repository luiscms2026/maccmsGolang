// Package seogenerate implements the D05 `seo:generate` command body (v11
// app/common/command/SeoGenerate.php): the batch AI-SEO generator for content,
// ported from v10 application/command/SeoAiGenerate.php (issue #1010, so the
// crontab entry a site owner wrote before upgrading keeps working unchanged).
//
// Behavior reproduced from v11 exactly:
//
//   - `--mid` only accepts 1 (vod) and 2 (art); any other value prints
//     "invalid mid, use 1 or 2" and exits 0 — no AI call, no write.
//   - `--id>0` generates only that one row, ignoring its audit status; otherwise
//     the command selects status=1 (approved) rows ordered by id descending,
//     limited to max(1, --limit) (default 100).
//   - Each row prints "ok: <id>" on success or "fail: <id> - <reason>" on
//     failure, then "done, success=N, fail=M". A successful generation and a
//     fallback (AI not configured / call failed) both count as ok; a missing
//     content row is reported as "vod not found" / "art not found" (v11
//     generateByMidObj wording). The pass exits 0 even when every row failed;
//     the exit code is non-zero only when the id listing itself fails (the v11
//     uncaught DB exception path).
//   - Generation runs through service/ai/contentseo (v11 SeoAiService): prepare
//     validates lang/mid and loads the row, generate persists a seo_ai_result
//     row (status 1=generated / 2=fallback). The language is config.lang.default,
//     falling back to "zh-Hans" when empty.
//
// The package is self-contained: the id listing is expressed through the Store
// interface and the generation through the Generator interface (satisfied by
// *contentseo.Service), so a GORM adapter for the vod/art tables and the
// production contentseo wiring can be plugged in without editing this package.
// Tests run against in-memory stores and driver.FakeDriver with synthetic data
// only; no database, network or real data is involved.
//
// Out of scope for this slice (left to the integrator / 16 jobs): the CLI
// option parsing (--mid/--limit/--id with their defaults), the exit-code
// mapping (a non-nil error from Run → non-zero exit), the schedule/console
// registration (v11 runs `php think seo:generate` from the system crontab, not
// from the ScheduleTick loop), the production GORM content-table adapter, and
// the driver-backed AI client / config.lang resolution.
package seogenerate

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/contentseo"
)

// Mid constants for the seo:generate command. Unlike service/ai/contentseo
// (which also handles manga = 8), the command only accepts vod and art,
// matching v11 SeoGenerate::TABLES = [1 => 'vod', 2 => 'art'].
const (
	MidVod = int64(1)
	MidArt = int64(2)
)

// defaultLang mirrors v11 SeoGenerate::execute: an empty (or unset)
// config.lang.default falls back to "zh-Hans".
const defaultLang = "zh-Hans"

// Store lists the approved content ids for the batch path, mirroring v11
// `Db::name($table)->where('status', 1)->order('id', 'desc')->limit($limit)
// ->column('id')`. The integrator implements it against the vod/art tables;
// MemoryStore backs tests and local development.
type Store interface {
	// ApprovedIDs returns the ids of status=1 rows for mid (1=vod, 2=art),
	// ordered by id descending, limited to at most limit rows.
	ApprovedIDs(ctx context.Context, mid int64, limit int) ([]int64, error)
}

// Generator is the generation boundary satisfied by *contentseo.Service:
// prepare (validate + load + build payload) followed by generate (AI call →
// normalize → persist, with fallback on any failure). Defining the interface
// here keeps the command decoupled and lets tests inject a fake.
type Generator interface {
	Prepare(ctx context.Context, mid, rid int64, lang string) (contentseo.Payload, error)
	Generate(ctx context.Context, p contentseo.Payload) (contentseo.SEO, error)
}

// Lang resolves the generation language (v11 config.lang.default). It returns
// the empty string when unset, in which case Run falls back to defaultLang.
type Lang func() string

// Command runs the seo:generate command body.
type Command struct {
	store Store
	gen   Generator
	lang  Lang
}

// New builds a Command. A nil store or generator makes the command unusable and
// is surfaced fail-closed by Run (a visible error, never a fake success), so
// wiring code never crashes the process at construction time.
func New(store Store, gen Generator, lang Lang) *Command {
	return &Command{store: store, gen: gen, lang: lang}
}

// Result summarizes one pass. Lines is the exact stdout sequence in order (v11
// writeln order: one ok/fail line per row, then the done summary — or the single
// "invalid mid" line); Success and Fail are the counts folded into the summary.
type Result struct {
	Lines   []string
	Success int
	Fail    int
}

// String renders the pass as the v11 command output (each line on its own
// line, no trailing newline), suitable for the schedule.run output column.
func (r Result) String() string {
	return strings.Join(r.Lines, "\n")
}

// Run executes the command body for one invocation. mid, limit and id are the
// already-parsed option values (the CLI layer applies --mid=1 / --limit=100 /
// --id=0 defaults before calling).
//
// It returns a non-nil error only when the command cannot run at all: a nil
// store/generator (fail-closed) or a failed id listing (the v11 uncaught DB
// exception → non-zero exit code). An invalid mid and every per-row failure are
// reported in Result.Lines with a nil error, mirroring v11's exit-0 completed
// pass; a missing row is "vod not found"/"art not found", never a silent
// success.
func (c *Command) Run(ctx context.Context, mid int64, limit int, id int64) (Result, error) {
	if c.store == nil {
		return Result{}, errors.New("seogenerate: store not configured")
	}
	if c.gen == nil {
		return Result{}, errors.New("seogenerate: generator not configured")
	}

	if mid != MidVod && mid != MidArt {
		return Result{Lines: []string{"invalid mid, use 1 or 2"}}, nil
	}

	var ids []int64
	if id > 0 {
		// Single-row mode: process exactly this id, ignoring audit status.
		ids = []int64{id}
	} else {
		n := limit
		if n < 1 {
			n = 1 // v11 max(1, intval(--limit))
		}
		var err error
		ids, err = c.store.ApprovedIDs(ctx, mid, n)
		if err != nil {
			return Result{}, err
		}
	}

	lang := c.resolveLang()

	res := Result{}
	for _, rid := range ids {
		p, err := c.gen.Prepare(ctx, mid, rid, lang)
		if err != nil {
			res.Fail++
			res.Lines = append(res.Lines, fmt.Sprintf("fail: %d - %s", rid, failReason(mid, err)))
			continue
		}
		if _, err := c.gen.Generate(ctx, p); err != nil {
			res.Fail++
			res.Lines = append(res.Lines, fmt.Sprintf("fail: %d - %s", rid, failReason(mid, err)))
			continue
		}
		res.Success++
		res.Lines = append(res.Lines, fmt.Sprintf("ok: %d", rid))
	}
	res.Lines = append(res.Lines, fmt.Sprintf("done, success=%d, fail=%d", res.Success, res.Fail))
	return res, nil
}

// resolveLang returns the configured language or the default.
func (c *Command) resolveLang() string {
	if c.lang == nil {
		return defaultLang
	}
	if l := c.lang(); l != "" {
		return l
	}
	return defaultLang
}

// failReason maps a per-row error to the v11 output reason: a missing row is
// "<table> not found" (SeoGenerate::TABLES wording); any other contentseo
// business error keeps its machine code (v11 ApiException::getMessage returns
// the ErrorCode value, e.g. "validation_failed"); a raw persistence/wiring
// error keeps its message (v11 Throwable getMessage). It never returns "ok", so
// a failed generation can never be reported as a success.
func failReason(mid int64, err error) string {
	if errors.Is(err, contentseo.ErrNotFound) {
		return tableName(mid) + " not found"
	}
	if code := contentseo.Code(err); code != "" {
		return code
	}
	return err.Error()
}

// tableName maps a command mid to the v11 table name used in the not-found
// wording (SeoGenerate::TABLES).
func tableName(mid int64) string {
	switch mid {
	case MidVod:
		return "vod"
	case MidArt:
		return "art"
	default:
		return "content"
	}
}

// compile-time lock: *contentseo.Service satisfies Generator, so the command's
// generation boundary is always the real v11 SeoAiService equivalent.
var _ Generator = (*contentseo.Service)(nil)
