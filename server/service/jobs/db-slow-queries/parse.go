package dbslowqueries

import (
	"bufio"
	"io"
	"regexp"
	"strconv"
	"strings"
)

// entry is one parsed slow-log statement (v11 parseSlowLog entry shape).
// QueryTimeSec is in seconds as written in the log (`Query_time: 7.500000`),
// converted to milliseconds in group().
type entry struct {
	QueryTimeSec float64
	RowsSent     int64
	RowsExamined int64
	SQL          string
}

// queryTimeRe parses the `# Query_time: … Rows_sent: … Rows_examined:` meta
// line (v11 parseSlowLog regex).
var queryTimeRe = regexp.MustCompile(`Query_time:\s*([0-9.]+).*?Rows_sent:\s*(\d+).*?Rows_examined:\s*(\d+)`)

// parseSlowLog streams a MySQL slow-log (or stdin) through the v11 block state
// machine: it keeps only `# Time:` → `# Query_time:` → SQL body blocks,
// skipping `# User@Host:`, `# Schema:`, `SET timestamp=` and `use ` lines, and
// drops entries whose duration (query_time×1000 ms) is below minMs.
func parseSlowLog(r io.Reader, minMs float64) []entry {
	var entries []entry
	var current *entry
	var sqlLines []string

	flush := func() {
		if current == nil {
			return
		}
		text := strings.TrimSpace(strings.Join(sqlLines, "\n"))
		if text != "" && current.QueryTimeSec*1000 >= minMs {
			e := *current
			e.SQL = text
			entries = append(entries, e)
		}
	}

	br := bufio.NewReader(r)
	for {
		line, err := br.ReadString('\n')
		if line != "" {
			line = strings.TrimRight(line, "\r\n")
			switch {
			case strings.HasPrefix(line, "# Time:"):
				flush()
				current = nil
				sqlLines = nil
			case strings.HasPrefix(line, "# Query_time:"):
				if m := queryTimeRe.FindStringSubmatch(line); m != nil {
					qt, err1 := strconv.ParseFloat(m[1], 64)
					rs, err2 := strconv.ParseInt(m[2], 10, 64)
					re, err3 := strconv.ParseInt(m[3], 10, 64)
					if err1 == nil && err2 == nil && err3 == nil {
						current = &entry{QueryTimeSec: qt, RowsSent: rs, RowsExamined: re}
						sqlLines = nil
					}
				}
			case strings.HasPrefix(line, "#") ||
				strings.HasPrefix(line, "SET timestamp=") ||
				strings.HasPrefix(line, "use "):
				// metadata lines, not SQL body
			default:
				if current != nil {
					sqlLines = append(sqlLines, line)
				}
			}
		}
		if err != nil {
			break
		}
	}
	flush()
	return entries
}
