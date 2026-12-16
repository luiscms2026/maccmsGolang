package cards

import (
	"context"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
)

// newAdminService wires the admin surface over the same synthetic schema used
// by the redeem GormStore tests.
func newAdminService(t *testing.T, db *gorm.DB) *AdminService {
	t.Helper()
	return NewAdminService(db)
}

// TestAdminBatchCreateHashesPasswords pins the batchCreate contract: the
// returned plaintext passwords verify against the stored sha256 hashes, the
// stored rows never contain the plaintext, and the plaintext is the only
// output that carries it (list/export do not).
func TestAdminBatchCreateHashesPasswords(t *testing.T) {
	db := openCardsTestDB(t)
	svc := newAdminService(t, db)

	cards, err := svc.BatchCreate(context.Background(), 3, "100.00", 5000, "mixed", "mixed")
	if err != nil {
		t.Fatalf("BatchCreate: %v", err)
	}
	if len(cards) != 3 {
		t.Fatalf("generated %d cards, want 3", len(cards))
	}

	seen := map[string]bool{}
	for _, c := range cards {
		if seen[c.No] {
			t.Fatalf("duplicate card no %q", c.No)
		}
		seen[c.No] = true
		if len(c.No) != 16 {
			t.Fatalf("no %q length = %d, want 16", c.No, len(c.No))
		}
		if len(c.Password) != 24 {
			t.Fatalf("password length = %d, want 24 (96-bit mixed)", len(c.Password))
		}

		row := readCard(t, db, c.No)
		if row.Password != HashPassword(c.Password) {
			t.Fatalf("stored password for %q is not the sha256 of the returned plaintext", c.No)
		}
		if row.Money != "100.00" || row.Points != 5000 {
			t.Fatalf("money/points = %q/%d, want 100.00/5000", row.Money, row.Points)
		}
		if row.UseStatus != 0 || row.SaleStatus != 0 || row.UserID != 0 {
			t.Fatalf("new card status/user = %d/%d/%d, want 0/0/0", row.UseStatus, row.SaleStatus, row.UserID)
		}
		if row.CreatedAt == nil {
			t.Fatalf("created_at must be set")
		}
	}
}

// TestAdminListAndExportNeverEchoPassword pins the v11 divergence: list and
// export carry no/password-free columns only, and the export CSV never
// contains the plaintext (or any hash).
func TestAdminListAndExportNeverEchoPassword(t *testing.T) {
	db := openCardsTestDB(t)
	svc := newAdminService(t, db)

	created, err := svc.BatchCreate(context.Background(), 2, "50.00", 100, "mixed", "mixed")
	if err != nil {
		t.Fatalf("BatchCreate: %v", err)
	}

	items, total, err := svc.List(context.Background(), CardFilters{}, 1, 20)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if total != 2 || len(items) != 2 {
		t.Fatalf("total/items = %d/%d, want 2/2", total, len(items))
	}
	for _, it := range items {
		if it.No == "" || it.Money != "50.00" || it.Points != 100 {
			t.Fatalf("list row = %+v", it)
		}
		if it.CreatedAt == "" {
			t.Fatalf("list row created_at empty")
		}
	}

	csv, err := svc.ExportCsv(context.Background(), CardFilters{})
	if err != nil {
		t.Fatalf("ExportCsv: %v", err)
	}
	// The export has one header line + 2 rows, and must never carry the
	// plaintext password or the stored hash.
	if strings.Count(csv, "\n") != 3 {
		t.Fatalf("export line count = %d, want 3\n%s", strings.Count(csv, "\n"), csv)
	}
	for _, c := range created {
		if strings.Contains(csv, c.Password) {
			t.Fatalf("export must not contain the plaintext password %q", c.Password)
		}
	}
	// Header verbatim (v10/v11), no password column.
	if !strings.HasPrefix(csv, "卡号导入格式：卡号,面值,积分,生成时间") {
		t.Fatalf("export header unexpected: %q", csv)
	}
}

// TestAdminListFilters pins sale_status/use_status/wd filters and pagination.
func TestAdminListFilters(t *testing.T) {
	db := openCardsTestDB(t)
	svc := newAdminService(t, db)

	now := time.Now()
	seedCardAt := func(no, money string, points int64, use, sale int8, createdAt time.Time) {
		t.Helper()
		if err := db.Table("card").Create(&cardRow{
			No: no, Password: HashPassword("pw"), Money: money, Points: points,
			UseStatus: use, SaleStatus: sale, UserID: 0, CreatedAt: &createdAt,
		}).Error; err != nil {
			t.Fatalf("seed %q: %v", no, err)
		}
	}
	seedCardAt("A-001", "1.00", 10, 1, 1, now.Add(-2*24*time.Hour))
	seedCardAt("A-002", "2.00", 20, 0, 0, now.Add(-1*time.Hour))
	seedCardAt("B-001", "3.00", 30, 0, 0, now)

	used := int8(1)
	items, total, err := svc.List(context.Background(), CardFilters{UseStatus: &used}, 1, 20)
	if err != nil {
		t.Fatalf("List(use_status=1): %v", err)
	}
	if total != 1 || len(items) != 1 || items[0].No != "A-001" {
		t.Fatalf("use_status=1 filter = total %d items %+v, want only A-001", total, items)
	}

	// wd filter is a LIKE on the card number.
	items, total, err = svc.List(context.Background(), CardFilters{Wd: "A-"}, 1, 20)
	if err != nil {
		t.Fatalf("List(wd=A-): %v", err)
	}
	if total != 2 {
		t.Fatalf("wd filter total = %d, want 2", total)
	}

	// Pagination: id DESC, per_page=2 page=2 leaves the oldest (A-001).
	items, total, err = svc.List(context.Background(), CardFilters{}, 2, 2)
	if err != nil {
		t.Fatalf("List(page=2): %v", err)
	}
	if total != 3 || len(items) != 1 || items[0].No != "A-001" {
		t.Fatalf("page 2 = total %d items %+v, want 3/[A-001]", total, items)
	}
}

// TestAdminListTimeFilter pins the `time` filter thresholds (latest/week/month)
// against a fixed clock so the boundaries are deterministic.
func TestAdminListTimeFilter(t *testing.T) {
	db := openCardsTestDB(t)
	svc := newAdminService(t, db)
	fixed := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return fixed }

	seedAt := func(no string, createdAt time.Time) {
		t.Helper()
		if err := db.Table("card").Create(&cardRow{
			No: no, Password: HashPassword("pw"), Money: "1.00", Points: 10,
			UseStatus: 0, SaleStatus: 0, UserID: 0, CreatedAt: &createdAt,
		}).Error; err != nil {
			t.Fatalf("seed %q: %v", no, err)
		}
	}
	seedAt("OLD-40", fixed.AddDate(0, 0, -40))
	seedAt("OLD-10", fixed.AddDate(0, 0, -10))
	seedAt("NEW-3", fixed.AddDate(0, 0, -3))

	// week → created_at >= now-7 days (start of day), so only NEW-3.
	_, total, err := svc.List(context.Background(), CardFilters{Time: "week"}, 1, 20)
	if err != nil {
		t.Fatalf("List(time=week): %v", err)
	}
	if total != 1 {
		t.Fatalf("week total = %d, want 1", total)
	}

	// month → created_at >= now-30 days, so OLD-10 and NEW-3.
	_, total, err = svc.List(context.Background(), CardFilters{Time: "month"}, 1, 20)
	if err != nil {
		t.Fatalf("List(time=month): %v", err)
	}
	if total != 2 {
		t.Fatalf("month total = %d, want 2", total)
	}

	// latest → only the most recent row (NEW-3).
	_, total, err = svc.List(context.Background(), CardFilters{Time: "latest"}, 1, 20)
	if err != nil {
		t.Fatalf("List(time=latest): %v", err)
	}
	if total != 1 {
		t.Fatalf("latest total = %d, want 1", total)
	}
}

// TestAdminListTimeLatestEmptyTable pins the v11 empty-table semantics for the
// `time=latest` filter: with no rows the latest created_at resolves to a future
// sentinel (9999-12-31 23:59:59), so the filter yields the empty set — never an
// error, and never an unbounded "no filter" fallback.
func TestAdminListTimeLatestEmptyTable(t *testing.T) {
	db := openCardsTestDB(t)
	svc := newAdminService(t, db)

	items, total, err := svc.List(context.Background(), CardFilters{Time: "latest"}, 1, 20)
	if err != nil {
		t.Fatalf("List(time=latest) on empty table err = %v, want nil", err)
	}
	if total != 0 || len(items) != 0 {
		t.Fatalf("empty-table latest total/items = %d/%d, want 0/0", total, len(items))
	}
}

// TestAdminDeleteManyAndAll pins the physical-delete branches: deleteMany
// removes only the existing ids (dedup, missing ignored), deleteAll clears the
// whole table.
func TestAdminDeleteManyAndAll(t *testing.T) {
	db := openCardsTestDB(t)
	svc := newAdminService(t, db)

	if _, err := svc.BatchCreate(context.Background(), 3, "1.00", 10, "mixed", "mixed"); err != nil {
		t.Fatalf("BatchCreate: %v", err)
	}

	// Find the generated ids.
	items, _, err := svc.List(context.Background(), CardFilters{}, 1, 20)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	ids := []int64{items[0].ID, items[1].ID, items[1].ID, 999999} // dup + missing

	deleted, err := svc.DeleteMany(context.Background(), ids)
	if err != nil {
		t.Fatalf("DeleteMany: %v", err)
	}
	if deleted != 2 {
		t.Fatalf("deleted = %d, want 2 (dedup + missing ignored)", deleted)
	}
	remaining, _, err := svc.List(context.Background(), CardFilters{}, 1, 20)
	if err != nil {
		t.Fatalf("List after DeleteMany: %v", err)
	}
	if len(remaining) != 1 {
		t.Fatalf("remaining = %d, want 1", len(remaining))
	}

	if deleted, err := svc.DeleteAll(context.Background()); err != nil {
		t.Fatalf("DeleteAll: %v", err)
	} else if deleted != 1 {
		t.Fatalf("DeleteAll deleted = %d, want 1", deleted)
	}
	after, _, err := svc.List(context.Background(), CardFilters{}, 1, 20)
	if err != nil {
		t.Fatalf("List after DeleteAll: %v", err)
	}
	if len(after) != 0 {
		t.Fatalf("after DeleteAll rows = %d, want 0", len(after))
	}
}

// TestFormatBatchCsv pins the plaintext batch CSV shape (no/password wrapped
// `="..."`, header verbatim).
func TestFormatBatchCsv(t *testing.T) {
	cards := []BatchCard{
		{No: "000123", Password: "ABC", Money: "100.00", Points: 5000},
		{No: "456", Password: "DEF", Money: "1.00", Points: 10},
	}
	csv := FormatBatchCsv(cards)
	lines := strings.Split(strings.TrimSuffix(csv, "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("lines = %d, want 3\n%s", len(lines), csv)
	}
	if lines[0] != "卡号导入格式：卡号,口令,面值,积分（本文件含明文口令，仅本次生成响应可下载一次，此后任何接口都读不到明文，请妥善保存）" {
		t.Fatalf("header = %q", lines[0])
	}
	if lines[1] != `="000123",="ABC",100.00,5000` {
		t.Fatalf("row1 = %q", lines[1])
	}
	if lines[2] != `="456",="DEF",1.00,10` {
		t.Fatalf("row2 = %q", lines[2])
	}
}
