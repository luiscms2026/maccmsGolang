package visibility

import (
	"context"
	"slices"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestCategoryBoundaries(t *testing.T) {
	rows := []category{
		{ID: 1, Mid: 1, Status: 1, PID: 4},
		{ID: 2, Mid: 1, Status: 0, PID: 1},
		{ID: 3, Mid: 1, Status: 1, PID: 2},
		{ID: 4, Mid: 1, Status: 1, PID: 3},
		{ID: 5, Mid: 2, Status: 1, PID: 1},
		{ID: 6, Mid: 1, Status: 1},
	}
	if got := disabled(rows); !slices.Equal(got, []int32{2, 3}) {
		t.Fatalf("disabled only propagates one level: %v", got)
	}
	if got := publicExcludedTypeIDs(rows, parseIDs(`"2, 5,99"`)); len(got) != 0 {
		t.Fatalf("invalid roots: %v", got)
	}
	roots := append(parseIDs(`"1,1,0,-1,bad"`), parseIDs(`[" 6 ", 5, 1.5]`)...)
	if got := publicExcludedTypeIDs(rows, roots); !slices.Equal(got, []int32{1, 2, 3, 4, 6}) {
		t.Fatalf("cyclic tree or ethics root: %v", got)
	}
}

func TestGuestAndQualifiedColumns(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"))
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	defer sqlDB.Close()
	exec := func(q string) {
		t.Helper()
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	ctx := WithScope(context.Background(), &Scope{UserID: 17, Hidden: []int32{9}})
	exec(`CREATE TABLE config(scope TEXT,name TEXT,value TEXT)`)
	check := func(want ...int32) {
		t.Helper()
		if got, err := GuestHiddenTypeIDs(ctx, db); err != nil || !slices.Equal(got, want) {
			t.Fatalf("guest hidden = %v %v, want %v", got, err, want)
		}
	}
	check() // off: no taxonomy or group reads
	exec(`INSERT INTO config VALUES('content_list','popedom_filter','true')`)
	exec(`CREATE TABLE type(id INTEGER)`)
	exec(`INSERT INTO type VALUES(9),(4),(1)`)
	exec(`CREATE TABLE user_group(id INTEGER,status INTEGER,type_rules TEXT,popedom TEXT)`)
	exec(`INSERT INTO user_group VALUES(1,1,'[9]','{}'),(2,1,'["*"]','{}')`)
	check(1, 4)
	exec(`UPDATE user_group SET type_rules='["*"]' WHERE id=1`)
	check()
	exec(`UPDATE user_group SET status=0 WHERE id=1`)
	check(1, 4, 9)
	s := Scope{Disabled: []int32{4, 9}}
	for table, want := range map[string]int64{"vod": 1, "art": 1, "manga": 1, "actor": 3} {
		var n int64
		if err := s.ExcludeDisabledFor(table, db.Table("type AS t"), "t.id").Count(&n).Error; err != nil || n != want {
			t.Fatalf("%s count=%d err=%v", table, n, err)
		}
	}
}
