package dbslowqueries

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// RenderTable renders the report in the v11 `--format=table` shape (数据源 /
// header / rows / EXPLAIN blocks). Explain fingerprints are emitted in sorted
// order for deterministic output.
func RenderTable(r Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "数据源：%s，共 %d 组\n", r.Source, len(r.Groups))
	if len(r.Groups) == 0 {
		b.WriteString("没有符合条件的慢查询。")
		return b.String()
	}
	fmt.Fprintf(&b, "%-6s %10s %10s %10s %8s %10s  %s\n",
		"次数", "总耗时ms", "平均ms", "最长ms", "扫描行", "返回行", "指纹")
	for _, g := range r.Groups {
		fmt.Fprintf(&b, "%-6d %10.2f %10.2f %10.2f %8d %10d  %s\n",
			g.Count, g.TotalMs, g.AvgMs, g.MaxMs, g.RowsExamined, g.RowsSent, truncateRunes(g.Fingerprint, 160))
	}
	for _, fp := range sortedFingerprints(r.Explain) {
		b.WriteString("\n")
		fmt.Fprintf(&b, "EXPLAIN %s\n", truncateRunes(fp, 160))
		for _, row := range r.Explain[fp] {
			j, _ := json.Marshal(row)
			fmt.Fprintf(&b, "  %s\n", j)
		}
	}
	return b.String()
}

// RenderJSON renders the report in the v11 `--format=json` shape
// (JSON_PRETTY_PRINT | JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES).
func RenderJSON(r Report) (string, error) {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// sortedFingerprints returns the explain set's fingerprints in ascending order.
func sortedFingerprints(e ExplainSet) []string {
	keys := make([]string, 0, len(e))
	for fp := range e {
		keys = append(keys, fp)
	}
	sort.Strings(keys)
	return keys
}

// truncateRunes truncates to n runes with a trailing ellipsis (v11 truncate via
// mb_substr).
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
