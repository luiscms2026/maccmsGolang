package dbslowqueries

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// issue1824SlowLog is the v11 SlowQueryReportServiceTest::issue1824SlowLog
// fixture: three blocks — two vod queries (same fingerprint after literals are
// folded) and one stat_pv COUNT query.
const issue1824SlowLog = `# Time: 2026-11-08T08:00:00.000000Z
# User@Host: cmsai[cmsai] @ localhost []  Id:    12
# Query_time: 7.500000  Lock_time: 0.000100 Rows_sent: 10  Rows_examined: 120000
SET timestamp=1762502400;
SELECT * FROM ` + "`vod`" + ` WHERE ` + "`type_id`" + ` = 1 AND ` + "`status`" + ` = 1 ORDER BY ` + "`id`" + ` DESC LIMIT 10;
# Time: 2026-11-08T08:00:01.000000Z
# User@Host: cmsai[cmsai] @ localhost []  Id:    13
# Query_time: 2.500000  Lock_time: 0.000100 Rows_sent: 20  Rows_examined: 80000
SET timestamp=1762502401;
SELECT * FROM ` + "`vod`" + ` WHERE ` + "`type_id`" + ` = 2 AND ` + "`status`" + ` = 1 ORDER BY ` + "`id`" + ` DESC LIMIT 20;
# Time: 2026-11-08T08:00:02.000000Z
# User@Host: cmsai[cmsai] @ localhost []  Id:    14
# Query_time: 0.100000  Lock_time: 0.000100 Rows_sent: 1  Rows_examined: 5
SET timestamp=1762502402;
SELECT COUNT(*) FROM ` + "`stat_pv`" + ` WHERE ` + "`created_at`" + ` >= '2026-11-01 00:00:00';
`

func slowLogReader() *strings.Reader { return strings.NewReader(issue1824SlowLog) }

// fakeDB is an in-memory DB fake for the report service tests. It records the
// ExplainSelect calls and lets tests inject digest rows or failures.
type fakeDB struct {
	digests     []DigestRow
	digestErr   error
	explainPlan []map[string]any
	explainErr  error
	explained   []string
}

func (f *fakeDB) QueryPerformanceSchemaDigest(context.Context) ([]DigestRow, error) {
	return f.digests, f.digestErr
}

func (f *fakeDB) ExplainSelect(_ context.Context, sql string) ([]map[string]any, error) {
	f.explained = append(f.explained, sql)
	if f.explainErr != nil {
		return nil, f.explainErr
	}
	return f.explainPlan, nil
}

func TestParseSlowLogBlocks(t *testing.T) {
	entries := parseSlowLog(slowLogReader(), 0)
	if len(entries) != 3 {
		t.Fatalf("parseSlowLog entries = %d, want 3", len(entries))
	}
	if entries[0].QueryTimeSec != 7.5 {
		t.Errorf("entries[0].QueryTimeSec = %v, want 7.5", entries[0].QueryTimeSec)
	}
	if entries[0].RowsSent != 10 {
		t.Errorf("entries[0].RowsSent = %d, want 10", entries[0].RowsSent)
	}
	if entries[0].RowsExamined != 120000 {
		t.Errorf("entries[0].RowsExamined = %d, want 120000", entries[0].RowsExamined)
	}
	if !strings.Contains(entries[0].SQL, "FROM `vod`") {
		t.Errorf("entries[0].SQL = %q, want to contain FROM `vod`", entries[0].SQL)
	}
	if strings.Contains(entries[0].SQL, "SET timestamp") {
		t.Errorf("entries[0].SQL must not contain SET timestamp meta line: %q", entries[0].SQL)
	}
}

func TestParseSlowLogMinMsFilter(t *testing.T) {
	entries := parseSlowLog(slowLogReader(), 2000)
	if len(entries) != 2 {
		t.Fatalf("parseSlowLog(minMs=2000) entries = %d, want 2", len(entries))
	}
	if entries[0].QueryTimeSec != 7.5 || entries[1].QueryTimeSec != 2.5 {
		t.Errorf("entries query_times = [%v, %v], want [7.5, 2.5]", entries[0].QueryTimeSec, entries[1].QueryTimeSec)
	}
}

func TestFingerprintFoldsLiterals(t *testing.T) {
	got := Fingerprint(`SELECT * FROM vod WHERE name = 'a\'b' AND id IN (1, 2, 3) AND score > 4.5 LIMIT 10`)
	want := `SELECT * FROM vod WHERE name = ? AND id IN (?) AND score > ? LIMIT ?`
	if got != want {
		t.Errorf("Fingerprint = %q, want %q", got, want)
	}
}

func TestFingerprintKeepsIdentifierDigits(t *testing.T) {
	got := Fingerprint(`SELECT col2 FROM t1 WHERE x = 5`)
	want := `SELECT col2 FROM t1 WHERE x = ?`
	if got != want {
		t.Errorf("Fingerprint = %q, want %q", got, want)
	}
}

func TestFingerprintDoesNotCollapseJoinIn(t *testing.T) {
	// "JOIN (?, ?)" must not collapse to "JOIN (?)" — the IN is part of JOIN.
	got := Fingerprint(`SELECT * FROM a JOIN b ON a.id = b.id AND b.k IN (1, 2)`)
	if strings.Contains(got, "JOIN (?)") {
		t.Errorf("Fingerprint collapsed JOIN's IN: %q", got)
	}
	if !strings.Contains(got, "IN (?)") {
		t.Errorf("Fingerprint should still collapse the real IN list: %q", got)
	}
}

func TestGroupMergesSameFingerprint(t *testing.T) {
	groups := sortGroups(group(parseSlowLog(slowLogReader(), 0)), "total")
	if len(groups) != 2 {
		t.Fatalf("groups = %d, want 2", len(groups))
	}
	first := groups[0]
	if first.Count != 2 {
		t.Errorf("first.Count = %d, want 2", first.Count)
	}
	if first.TotalMs != 10000.0 {
		t.Errorf("first.TotalMs = %v, want 10000", first.TotalMs)
	}
	if first.AvgMs != 5000.0 {
		t.Errorf("first.AvgMs = %v, want 5000", first.AvgMs)
	}
	if first.MaxMs != 7500.0 {
		t.Errorf("first.MaxMs = %v, want 7500", first.MaxMs)
	}
	if first.RowsExamined != 200000 {
		t.Errorf("first.RowsExamined = %d, want 200000", first.RowsExamined)
	}
	if first.RowsSent != 30 {
		t.Errorf("first.RowsSent = %d, want 30", first.RowsSent)
	}
	if !strings.Contains(first.Fingerprint, "FROM `vod`") {
		t.Errorf("first.Fingerprint should contain FROM `vod`: %q", first.Fingerprint)
	}
}

func TestGroupSortCountLimit(t *testing.T) {
	groups := sortGroups(group(parseSlowLog(slowLogReader(), 0)), "count")
	if len(groups) < 1 {
		t.Fatal("groups empty")
	}
	if groups[0].Count != 2 {
		t.Errorf("groups[0].Count = %d, want 2 (count sort)", groups[0].Count)
	}
	if !strings.Contains(groups[0].Fingerprint, "FROM `vod`") {
		t.Errorf("groups[0].Fingerprint should contain FROM `vod`: %q", groups[0].Fingerprint)
	}
}

func TestIsExplainableSelectOnly(t *testing.T) {
	cases := []struct {
		sql  string
		want bool
	}{
		{"SELECT 1", true},
		{"  select * from vod limit 1", true},
		{"SELECT 1; DROP TABLE vod;", false},
		{"SELECT 1;", false},
		{"UPDATE vod SET status = 0", false},
		{"DELETE FROM vod", false},
	}
	for _, c := range cases {
		if got := IsExplainable(c.sql); got != c.want {
			t.Errorf("IsExplainable(%q) = %v, want %v", c.sql, got, c.want)
		}
	}
}

func TestIsExplainableIntoOutfile(t *testing.T) {
	cases := []struct {
		sql  string
		want bool
	}{
		{"SELECT * FROM vod INTO OUTFILE '/tmp/x'", false},
		{"select * from vod into dumpfile '/tmp/x'", false},
		{"SELECT * FROM vod INTO\nOUTFILE '/tmp/x'", false},
		{"SELECT id, name FROM vod", true},
	}
	for _, c := range cases {
		if got := IsExplainable(c.sql); got != c.want {
			t.Errorf("IsExplainable(%q) = %v, want %v", c.sql, got, c.want)
		}
	}
}

func TestIsExplainableCommentObfuscation(t *testing.T) {
	cases := []struct {
		sql  string
		want bool
	}{
		{"SELECT * FROM vod INTO/**/OUTFILE '/tmp/x'", false},
		{"SELECT * FROM vod /*!50100 INTO OUTFILE '/tmp/x' */", false},
		{"SELECT * FROM vod INTO -- x\nOUTFILE '/tmp/x'", false},
		{"SELECT * FROM vod INTO # x\nOUTFILE '/tmp/x'", false},
		{"SELECT id FROM vod WHERE name = 'ok'", true},
	}
	for _, c := range cases {
		if got := IsExplainable(c.sql); got != c.want {
			t.Errorf("IsExplainable(%q) = %v, want %v", c.sql, got, c.want)
		}
	}
}

func TestNormalizeOptionBounds(t *testing.T) {
	_, _, _, _, err := normalize(Options{Limit: MaxLimit + 1})
	if !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("limit MaxLimit+1: err = %v, want ErrInvalidArgument", err)
	}
	_, _, _, _, err = normalize(Options{Limit: -1})
	if !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("limit -1: err = %v, want ErrInvalidArgument", err)
	}
	_, _, _, _, err = normalize(Options{MinMs: -1})
	if !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("minMs -1: err = %v, want ErrInvalidArgument", err)
	}
	_, _, _, _, err = normalize(Options{Explain: MaxExplain + 1})
	if !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("explain MaxExplain+1: err = %v, want ErrInvalidArgument", err)
	}
	_, _, _, _, err = normalize(Options{Sort: "nope"})
	if !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("sort nope: err = %v, want ErrInvalidArgument", err)
	}
}

func TestNormalizeDefaults(t *testing.T) {
	sortKey, limit, minMs, explain, err := normalize(Options{})
	if err != nil {
		t.Fatalf("normalize defaults: %v", err)
	}
	if sortKey != "total" || limit != 20 || minMs != 0 || explain != 0 {
		t.Errorf("defaults = (%q, %d, %v, %d), want (total, 20, 0, 0)", sortKey, limit, minMs, explain)
	}
}

func TestBuildFileOpenError(t *testing.T) {
	svc := New(nil)
	_, err := svc.Build(context.Background(), Options{File: filepath.Join(t.TempDir(), "nonexistent", "slow.log")})
	if !errors.Is(err, ErrFileOpen) {
		t.Errorf("Build(nonexistent file): err = %v, want ErrFileOpen", err)
	}
}

func TestBuildSlowLogSuccess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "slow.log")
	if err := os.WriteFile(path, []byte(issue1824SlowLog), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	svc := New(nil)
	report, err := svc.Build(context.Background(), Options{File: path, Limit: 20})
	if err != nil {
		t.Fatalf("Build(slow log): %v", err)
	}
	if report.Source != "slow-log" {
		t.Errorf("Source = %q, want slow-log", report.Source)
	}
	if len(report.Groups) != 2 {
		t.Errorf("Groups = %d, want 2", len(report.Groups))
	}
	if len(report.Explain) != 0 {
		t.Errorf("Explain = %d entries, want 0 (explain=0)", len(report.Explain))
	}
}

func TestBuildStdin(t *testing.T) {
	svc := New(nil, WithStdin(slowLogReader()))
	report, err := svc.Build(context.Background(), Options{File: "-", Limit: 20})
	if err != nil {
		t.Fatalf("Build(stdin): %v", err)
	}
	if report.Source != "slow-log" || len(report.Groups) != 2 {
		t.Errorf("stdin report = %+v, want slow-log with 2 groups", report)
	}
}

func TestBuildNoDBPerformanceSchemaFailsClosed(t *testing.T) {
	svc := New(nil)
	_, err := svc.Build(context.Background(), Options{})
	if !errors.Is(err, ErrNoDB) {
		t.Errorf("Build(no db, performance_schema): err = %v, want ErrNoDB", err)
	}
}

func TestBuildNoDBExplainFailsClosed(t *testing.T) {
	svc := New(nil, WithStdin(slowLogReader()))
	_, err := svc.Build(context.Background(), Options{File: "-", Explain: 1})
	if !errors.Is(err, ErrNoDB) {
		t.Errorf("Build(no db, explain): err = %v, want ErrNoDB", err)
	}
}

func TestBuildPerformanceSchemaPermissionDenied(t *testing.T) {
	db := &fakeDB{digestErr: ErrNoPermission}
	svc := New(db)
	_, err := svc.Build(context.Background(), Options{})
	if !errors.Is(err, ErrDataSourceUnavailable) {
		t.Errorf("Build(permission denied): err = %v, want ErrDataSourceUnavailable", err)
	}
	if !strings.Contains(err.Error(), "1142") || !strings.Contains(err.Error(), "GRANT SELECT") {
		t.Errorf("permission error should carry 1142 + grant hint: %v", err)
	}
}

func TestBuildPerformanceSchemaConvertsAndFilters(t *testing.T) {
	db := &fakeDB{digests: []DigestRow{
		{DigestText: "SELECT 1", Count: 2, TotalPS: 3_000_000_000_000, MaxPS: 2_000_000_000_000, RowsExamined: 4, RowsSent: 2},
		{DigestText: "SELECT 2", Count: 1, TotalPS: 500_000_000_000, MaxPS: 500_000_000_000, RowsExamined: 1, RowsSent: 1},
	}}
	svc := New(db)
	report, err := svc.Build(context.Background(), Options{MinMs: 1000})
	if err != nil {
		t.Fatalf("Build(performance_schema): %v", err)
	}
	if report.Source != "performance_schema" {
		t.Errorf("Source = %q, want performance_schema", report.Source)
	}
	if len(report.Groups) != 1 {
		t.Fatalf("Groups = %d, want 1 (second digest below min-ms)", len(report.Groups))
	}
	g := report.Groups[0]
	if g.Fingerprint != "SELECT 1" || g.Count != 2 || g.TotalMs != 3000 || g.MaxMs != 2000 || g.AvgMs != 1500 {
		t.Errorf("group = %+v, want SELECT 1 count 2 total 3000 max 2000 avg 1500", g)
	}
}

func TestBuildExplainOnlyRunsForExplainableSelect(t *testing.T) {
	db := &fakeDB{
		digests: []DigestRow{
			{DigestText: "SELECT 1", Count: 1, TotalPS: 1_000_000_000, MaxPS: 1_000_000_000},
			{DigestText: "UPDATE t SET x = 1", Count: 1, TotalPS: 2_000_000_000, MaxPS: 2_000_000_000},
		},
		explainPlan: []map[string]any{{"id": int64(1), "select_type": "SIMPLE"}},
	}
	svc := New(db)
	report, err := svc.Build(context.Background(), Options{Explain: 2})
	if err != nil {
		t.Fatalf("Build(explain): %v", err)
	}
	// The UPDATE group (sorted first by total) is skipped; only SELECT 1 runs.
	if len(report.Explain) != 1 {
		t.Fatalf("Explain entries = %d, want 1", len(report.Explain))
	}
	if len(db.explained) != 1 || db.explained[0] != "SELECT 1" {
		t.Errorf("explained = %v, want [SELECT 1]", db.explained)
	}
	plan, ok := report.Explain["SELECT 1"]
	if !ok || len(plan) != 1 {
		t.Errorf("Explain[SELECT 1] = %v, want 1 plan row", report.Explain["SELECT 1"])
	}
}

func TestBuildExplainSingleSampleFailureDoesNotAbort(t *testing.T) {
	db := &fakeDB{
		digests: []DigestRow{
			{DigestText: "SELECT 1", Count: 1, TotalPS: 1_000_000_000, MaxPS: 1_000_000_000},
		},
		explainErr: errors.New("explain failed"),
	}
	svc := New(db)
	report, err := svc.Build(context.Background(), Options{Explain: 1})
	if err != nil {
		t.Fatalf("Build(explain failure): %v", err)
	}
	if len(report.Explain) != 0 {
		t.Errorf("Explain entries = %d, want 0 (single sample failure skipped)", len(report.Explain))
	}
}

func TestRenderTableEmpty(t *testing.T) {
	out := RenderTable(Report{Source: "slow-log", Groups: []Group{}})
	if !strings.Contains(out, "没有符合条件的慢查询。") {
		t.Errorf("RenderTable(empty) = %q, want empty hint", out)
	}
}

func TestRenderJSONExplainEmptyIsArray(t *testing.T) {
	report := Report{Source: "slow-log", Groups: []Group{}, Explain: ExplainSet{}}
	s, err := RenderJSON(report)
	if err != nil {
		t.Fatalf("RenderJSON: %v", err)
	}
	if !strings.Contains(s, `"explain": []`) {
		t.Errorf("RenderJSON empty explain = %q, want \"explain\": []", s)
	}
}

func TestRenderJSONExplainPopulatedIsObject(t *testing.T) {
	report := Report{
		Source:  "slow-log",
		Groups:  []Group{{Fingerprint: "SELECT 1", Sample: "SELECT 1", Count: 1, TotalMs: 10, MaxMs: 10, AvgMs: 10}},
		Explain: ExplainSet{"SELECT 1": []map[string]any{{"id": "1"}}},
	}
	s, err := RenderJSON(report)
	if err != nil {
		t.Fatalf("RenderJSON: %v", err)
	}
	if !strings.Contains(s, `"explain": {`) || !strings.Contains(s, `"SELECT 1"`) {
		t.Errorf("RenderJSON populated explain = %q, want object with fingerprint key", s)
	}
}
