package dbslowqueries

import "errors"

// Sentinel errors for the fail-closed diagnostic command. They map to the v11
// exit-1 paths (InvalidArgumentException / RuntimeException → non-zero exit).
var (
	// ErrInvalidArgument rejects an out-of-range option (v11 InvalidArgumentException,
	// printed to stderr and exit 1 by the command layer).
	ErrInvalidArgument = errors.New("dbslowqueries: invalid argument")
	// ErrDataSourceUnavailable rejects a data source that cannot be read —
	// performance_schema permission denied (1142) or read failure (v11
	// RuntimeException → exit 1). It never degrades into an empty success.
	ErrDataSourceUnavailable = errors.New("dbslowqueries: data source unavailable")
	// ErrFileOpen rejects a slow-log file that cannot be opened (v11 RuntimeException
	// "打不开慢日志文件" → exit 1).
	ErrFileOpen = errors.New("dbslowqueries: cannot open slow log file")
	// ErrNoDB rejects a build that needs the database (performance_schema source
	// or --explain) when no DB is wired — fail closed, never a fake empty success.
	ErrNoDB = errors.New("dbslowqueries: database not wired")
	// ErrNoPermission marks the performance_schema 1142 case. The GORM adapter
	// returns it; the service wraps it with the grant hint and surfaces
	// ErrDataSourceUnavailable.
	ErrNoPermission = errors.New("dbslowqueries: performance_schema permission denied")
)
