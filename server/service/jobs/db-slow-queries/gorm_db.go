package dbslowqueries

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
)

// GormDB adapts a *gorm.DB to the DB interface. It is the production wiring for
// the report service: the performance_schema digest read and the read-only
// EXPLAIN both go through the given database handle.
type GormDB struct {
	db *gorm.DB
}

// NewGormDB returns a GormDB backed by db.
func NewGormDB(db *gorm.DB) *GormDB { return &GormDB{db: db} }

// Compile-time proof that GormDB satisfies the DB interface.
var _ DB = (*GormDB)(nil)

// QueryPerformanceSchemaDigest implements DB. It reads the digest view (already
// grouped by DIGEST) ordered by total timer wait descending, capped at MaxLimit.
// MySQL error 1142 (permission denied) is mapped to ErrNoPermission so the
// service can surface the grant hint; any other error propagates as-is.
func (g *GormDB) QueryPerformanceSchemaDigest(ctx context.Context) ([]DigestRow, error) {
	if g.db == nil {
		return nil, fmt.Errorf("%w: nil gorm db", ErrNoDB)
	}
	var rows []DigestRow
	err := g.db.WithContext(ctx).Raw(
		"SELECT DIGEST_TEXT AS digest_text, COUNT_STAR AS cnt, SUM_TIMER_WAIT AS total_ps, MAX_TIMER_WAIT AS max_ps, SUM_ROWS_EXAMINED AS rows_examined, SUM_ROWS_SENT AS rows_sent"+
			" FROM performance_schema.events_statements_summary_by_digest"+
			" WHERE DIGEST_TEXT IS NOT NULL"+
			" ORDER BY SUM_TIMER_WAIT DESC LIMIT ?",
		MaxLimit,
	).Scan(&rows).Error
	if err != nil {
		var myErr *mysql.MySQLError
		if errors.As(err, &myErr) && myErr.Number == 1142 {
			return nil, fmt.Errorf("%w: performance_schema read denied (1142)", ErrNoPermission)
		}
		return nil, err
	}
	return rows, nil
}

// ExplainSelect implements DB: it runs `EXPLAIN <sql>` inside a read-only
// transaction that is rolled back, so even if MySQL treated the statement as
// executable it could not persist any modification. The Go-idiomatic equivalent
// of v11's `SET SESSION TRANSACTION READ ONLY` + `START TRANSACTION` → EXPLAIN →
// `ROLLBACK` is `BeginTx(ReadOnly: true)` (the driver issues
// `START TRANSACTION READ ONLY` on a single pinned connection), followed by an
// unconditional rollback — stronger than v11 because the read-only property is
// enforced at the protocol level and no session state can leak to another query.
func (g *GormDB) ExplainSelect(ctx context.Context, sqlText string) ([]map[string]any, error) {
	if g.db == nil {
		return nil, fmt.Errorf("%w: nil gorm db", ErrNoDB)
	}
	sqlDB, err := g.db.DB()
	if err != nil {
		return nil, err
	}
	tx, err := sqlDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(ctx, "EXPLAIN "+sqlText)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRowsToMaps(rows)
}

// scanRowsToMaps materializes an arbitrary result set into []map[string]any,
// converting []byte values to strings so the plan rows marshal cleanly to JSON.
func scanRowsToMaps(rows *sql.Rows) ([]map[string]any, error) {
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0)
	for rows.Next() {
		values := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range values {
			ptrs[i] = &values[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		m := make(map[string]any, len(cols))
		for i, col := range cols {
			m[col] = normalizeScanValue(values[i])
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// normalizeScanValue converts the database/sql []byte representation of a text
// column back to string (int64/float64/bool/nil pass through untouched).
func normalizeScanValue(v any) any {
	if b, ok := v.([]byte); ok {
		return string(b)
	}
	return v
}
