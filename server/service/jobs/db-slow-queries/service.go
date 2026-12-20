// Package dbslowqueries implements the D16 `db:slow-queries` diagnostic command
// (v11 app/common/command/DbSlowQueries.php + app/common/service/database/
// SlowQueryReportService.php, issue #1824): group slow queries by fingerprint,
// report per-group duration / scanned-and-sent rows, and optionally run EXPLAIN
// on the first N SELECT samples inside a read-only transaction.
//
// The package is self-contained and side-effect free. The only external
// boundary is the database — the performance_schema digest read and the
// read-only EXPLAIN — expressed through the small injected DB interface so the
// later wiring can adapt a real *gorm.DB (GormDB) without this package changing.
// Tests run against a fake DB with synthetic data only; no real database,
// network or business data is involved.
//
// Fail-closed contract: a build that needs the database (performance_schema
// source, or --explain) returns an error when no DB is wired or when the source
// is unavailable (permission denied / read failure); it never fabricates an
// empty success. A genuinely empty result (no matching slow queries) is a
// legitimate success and is distinguished from a missing dependency.
//
// The command is deliberately NOT a schedule-registered task: v11 registers it
// only in config/console.php (a manual, side-effect-free diagnostic) and
// explicitly excludes it from ScheduleRegistry (DbSlowQueries.php
// "命令不登记 ScheduleRegistry"). CLI/console wiring is left to the integrator.
package dbslowqueries

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
)

// Command tunables (v11 SlowQueryReportService constants).
const (
	// MaxLimit is the v11 MAX_LIMIT output cap (1..200).
	MaxLimit = 200
	// MaxExplain is the v11 MAX_EXPLAIN cap (0..50).
	MaxExplain = 50
	// psPerMs converts performance_schema timer picoseconds to milliseconds.
	psPerMs = 1_000_000_000
)

// validSorts is the v11 SlowQueryReportService::SORTS set.
var validSorts = map[string]bool{
	"total": true, "avg": true, "max": true, "count": true, "rows": true,
}

// Options is the resolved command input (v11 DbSlowQueries::execute options,
// after the command layer parses flags and applies defaults). A zero value for
// Limit means "not set" and is resolved to the v11 default of 20; Sort empty
// means "total"; MinMs/Explain zero are their v11 defaults.
type Options struct {
	// File is the slow-log path; "-" reads stdin; empty reads performance_schema.
	File string
	// Sort is total|avg|max|count|rows (default total).
	Sort string
	// Limit is the output cap (1..MaxLimit, default 20).
	Limit int
	// MinMs keeps only statements whose duration is at least this many
	// milliseconds (default 0).
	MinMs float64
	// Explain runs EXPLAIN on the first N SELECT samples (0..MaxExplain).
	Explain int
}

// Group is one fingerprint group (v11 slow-log group / performance_schema digest).
type Group struct {
	Fingerprint  string  `json:"fingerprint"`
	Sample       string  `json:"sample"`
	Count        int64   `json:"count"`
	TotalMs      float64 `json:"total_ms"`
	MaxMs        float64 `json:"max_ms"`
	AvgMs        float64 `json:"avg_ms"`
	RowsSent     int64   `json:"rows_sent"`
	RowsExamined int64   `json:"rows_examined"`
}

// ExplainSet maps a fingerprint to its EXPLAIN plan rows. It marshals to JSON
// as `[]` when empty and as an object when populated, matching v11 where the
// explain field is `[]` unless `--explain` actually produced rows.
type ExplainSet map[string][]map[string]any

// MarshalJSON emits `[]` for an empty set and a fingerprint-keyed object
// otherwise (v11 `explain => []` vs `explain => array<string, list>`).
func (e ExplainSet) MarshalJSON() ([]byte, error) {
	if len(e) == 0 {
		return []byte("[]"), nil
	}
	return json.Marshal(map[string][]map[string]any(e))
}

// Report is the build result (v11 SlowQueryReportService::build return shape).
type Report struct {
	Source  string     `json:"source"`
	Groups  []Group    `json:"groups"`
	Explain ExplainSet `json:"explain"`
}

// DigestRow is one row of
// performance_schema.events_statements_summary_by_digest. The timer columns are
// picoseconds (v11 PS_PER_MS conversion happens in the service).
type DigestRow struct {
	DigestText   string `gorm:"column:digest_text"`
	Count        int64  `gorm:"column:cnt"`
	TotalPS      int64  `gorm:"column:total_ps"`
	MaxPS        int64  `gorm:"column:max_ps"`
	RowsExamined int64  `gorm:"column:rows_examined"`
	RowsSent     int64  `gorm:"column:rows_sent"`
}

// DB is the narrow database boundary the report service needs. Production
// adapts *gorm.DB via GormDB; tests use a fake.
type DB interface {
	// QueryPerformanceSchemaDigest returns the digest rows ordered by total
	// timer wait descending (the v11 performance_schema source). It reports
	// ErrNoPermission when the account lacks SELECT on performance_schema
	// (MySQL 1142).
	QueryPerformanceSchemaDigest(ctx context.Context) ([]DigestRow, error)
	// ExplainSelect runs `EXPLAIN <sql>` inside a read-only transaction that is
	// rolled back, returning the plan rows. The caller pre-filters with
	// IsExplainable; the adapter must still enforce read-only as defense in
	// depth.
	ExplainSelect(ctx context.Context, sql string) ([]map[string]any, error)
}

// Service is the D16 db:slow-queries report service (v11 SlowQueryReportService).
type Service struct {
	db    DB
	stdin io.Reader
}

// Option configures a Service.
type Option func(*Service)

// WithStdin injects the reader used when Options.File == "-". It is primarily a
// test hook; production leaves the default os.Stdin.
func WithStdin(r io.Reader) Option {
	return func(s *Service) { s.stdin = r }
}

// New returns a Service over db. db may be nil for a pure slow-log build that
// does not need performance_schema or --explain; a build that needs the
// database fails closed when db is nil.
func New(db DB, opts ...Option) *Service {
	s := &Service{db: db, stdin: os.Stdin}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Build validates options and produces the report (v11 SlowQueryReportService::
// build). It fails closed (returns an error, never a fabricated success) when
// the data source cannot be read or a required DB dependency is missing. An
// empty result is a legitimate success.
func (s *Service) Build(ctx context.Context, opts Options) (Report, error) {
	sortKey, limit, minMs, explain, err := normalize(opts)
	if err != nil {
		return Report{}, err
	}

	var source string
	var groups []Group
	if opts.File == "" {
		if s.db == nil {
			return Report{}, fmt.Errorf("%w: performance_schema 需要已接线的数据库", ErrNoDB)
		}
		groups, err = s.fromPerformanceSchema(ctx, minMs)
		if err != nil {
			return Report{}, err
		}
		groups = sortGroups(groups, sortKey)
		source = "performance_schema"
	} else {
		r, closer, err := s.open(opts.File)
		if err != nil {
			return Report{}, err
		}
		defer closer()
		groups = group(parseSlowLog(r, minMs))
		groups = sortGroups(groups, sortKey)
		source = "slow-log"
	}

	if len(groups) > limit {
		groups = groups[:limit]
	}

	var explainSet ExplainSet
	if explain > 0 {
		if s.db == nil {
			return Report{}, fmt.Errorf("%w: --explain 需要已接线的数据库", ErrNoDB)
		}
		explainSet = s.explain(ctx, groups, explain)
	}

	return Report{Source: source, Groups: groups, Explain: explainSet}, nil
}

// normalize applies the v11 option defaults (`sort ?? total`, `limit ?? 20`)
// and validates the bounds, returning the resolved values or ErrInvalidArgument.
// A zero Limit is the Go zero-value "not set" sentinel and resolves to the v11
// default 20; the command layer rejects an explicit `--limit 0` when it parses
// the flag (out of scope here).
func normalize(opts Options) (sortKey string, limit int, minMs float64, explain int, err error) {
	sortKey = opts.Sort
	if sortKey == "" {
		sortKey = "total"
	}
	if !validSorts[sortKey] {
		return "", 0, 0, 0, fmt.Errorf("%w: --sort 只接受 total|avg|max|count|rows", ErrInvalidArgument)
	}

	limit = opts.Limit
	if limit == 0 {
		limit = 20
	}
	if limit < 1 || limit > MaxLimit {
		return "", 0, 0, 0, fmt.Errorf("%w: --limit 必须是 1-%d 之间的整数", ErrInvalidArgument, MaxLimit)
	}

	minMs = opts.MinMs
	if minMs < 0 {
		return "", 0, 0, 0, fmt.Errorf("%w: --min-ms 不能为负数", ErrInvalidArgument)
	}

	explain = opts.Explain
	if explain < 0 || explain > MaxExplain {
		return "", 0, 0, 0, fmt.Errorf("%w: --explain 必须是 0-%d 之间的整数", ErrInvalidArgument, MaxExplain)
	}

	return sortKey, limit, minMs, explain, nil
}

// open returns the slow-log stream for file ("-" reads s.stdin) and a closer.
func (s *Service) open(file string) (io.Reader, func(), error) {
	if file == "-" {
		if s.stdin == nil {
			return nil, nil, fmt.Errorf("%w: stdin 不可用", ErrFileOpen)
		}
		return s.stdin, func() {}, nil
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %s", ErrFileOpen, file)
	}
	return f, func() { _ = f.Close() }, nil
}

// group merges entries by fingerprint, accumulating count / total_ms / max_ms /
// rows_sent / rows_examined (v11 group; avg_ms is filled by sortGroups).
func group(entries []entry) []Group {
	idx := make(map[string]int, len(entries))
	groups := make([]Group, 0)
	for _, e := range entries {
		fp := Fingerprint(e.SQL)
		i, ok := idx[fp]
		if !ok {
			idx[fp] = len(groups)
			groups = append(groups, Group{Fingerprint: fp, Sample: e.SQL})
			i = len(groups) - 1
		}
		g := &groups[i]
		g.Count++
		ms := e.QueryTimeSec * 1000
		g.TotalMs += ms
		if ms > g.MaxMs {
			g.MaxMs = ms
		}
		g.RowsSent += e.RowsSent
		g.RowsExamined += e.RowsExamined
	}
	return groups
}

// sortGroups fills avg_ms and sorts descending by the requested key, tie-broken
// by fingerprint ascending (v11 sortGroups).
func sortGroups(groups []Group, sortKey string) []Group {
	for i := range groups {
		if groups[i].Count > 0 {
			groups[i].AvgMs = groups[i].TotalMs / float64(groups[i].Count)
		}
	}
	sort.SliceStable(groups, func(i, j int) bool {
		a, b := groups[i], groups[j]
		switch sortKey {
		case "avg":
			if a.AvgMs != b.AvgMs {
				return a.AvgMs > b.AvgMs
			}
		case "max":
			if a.MaxMs != b.MaxMs {
				return a.MaxMs > b.MaxMs
			}
		case "count":
			if a.Count != b.Count {
				return a.Count > b.Count
			}
		case "rows":
			if a.RowsExamined != b.RowsExamined {
				return a.RowsExamined > b.RowsExamined
			}
		default:
			if a.TotalMs != b.TotalMs {
				return a.TotalMs > b.TotalMs
			}
		}
		return a.Fingerprint < b.Fingerprint
	})
	return groups
}

// fromPerformanceSchema reads the digest view (already grouped by DIGEST),
// converts picoseconds to milliseconds, applies the minMs filter and unifies
// the shape (v11 fromPerformanceSchema). Permission denial (1142) and any read
// failure surface as ErrDataSourceUnavailable — never an empty success.
func (s *Service) fromPerformanceSchema(ctx context.Context, minMs float64) ([]Group, error) {
	rows, err := s.db.QueryPerformanceSchemaDigest(ctx)
	if err != nil {
		if errors.Is(err, ErrNoPermission) {
			return nil, fmt.Errorf("%w: 应用账号无 performance_schema 读权限（1142）。授权后重试，或用 --file=<慢日志路径> 指定数据源：GRANT SELECT ON performance_schema.* TO '<当前用户>'@'%%';", ErrDataSourceUnavailable)
		}
		return nil, fmt.Errorf("%w: %v", ErrDataSourceUnavailable, err)
	}

	groups := make([]Group, 0, len(rows))
	for _, r := range rows {
		totalMs := float64(r.TotalPS) / psPerMs
		if totalMs < minMs {
			continue
		}
		count := r.Count
		if count < 1 {
			count = 1
		}
		groups = append(groups, Group{
			Fingerprint:  r.DigestText,
			Sample:       r.DigestText,
			Count:        count,
			TotalMs:      totalMs,
			MaxMs:        float64(r.MaxPS) / psPerMs,
			AvgMs:        totalMs / float64(count),
			RowsSent:     r.RowsSent,
			RowsExamined: r.RowsExamined,
		})
	}
	return groups, nil
}

// explain runs EXPLAIN on the first limit groups whose sample is explainable.
// Non-explainable samples are skipped silently and a single sample's EXPLAIN
// failure skips only that sample (v11 explain) — it never aborts the report.
func (s *Service) explain(ctx context.Context, groups []Group, limit int) ExplainSet {
	out := ExplainSet{}
	for i := 0; i < limit && i < len(groups); i++ {
		g := groups[i]
		if !IsExplainable(g.Sample) {
			continue
		}
		plan, err := s.db.ExplainSelect(ctx, g.Sample)
		if err != nil {
			continue
		}
		out[g.Fingerprint] = plan
	}
	return out
}

// IsExplainable reports whether a sample may be EXPLAINed (v11 isExplainable):
// only a leading SELECT, no semicolon (multi-statement), no comment markers
// (/*, --, # — MySQL treats comments as statement separators), and no
// INTO OUTFILE / INTO DUMPFILE (which writes a file even without a semicolon).
func IsExplainable(sql string) bool {
	trimmed := strings.TrimSpace(sql)
	upper := strings.ToUpper(trimmed)
	if !strings.HasPrefix(upper, "SELECT") || strings.Contains(trimmed, ";") {
		return false
	}
	if strings.Contains(trimmed, "/*") || strings.Contains(trimmed, "--") || strings.Contains(trimmed, "#") {
		return false
	}
	return !intoOutfileDumpfileRe.MatchString(trimmed)
}
