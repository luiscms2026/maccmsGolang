package cmdtable

import (
	"sort"
	"testing"
)

// failClosedCommands are the 12 schedule-registry commands that are registered
// but fail-closed (未实现) in initialize/schedule_worker.go at this baseline —
// every registry entry except buffer_flush. They are asserted by name so the
// "registered ≠ implemented" distinction cannot drift silently.
var failClosedCommands = []string{
	"vod:publish-due",
	"meili:check-tasks",
	"user:expire-vip",
	"collect:dispatch-due",
	"push:dispatch-due",
	"search:hot-refresh",
	"update:check",
	"user:profile-calc",
	"cj:history-prune",
	"notify:prune",
	"chatroom:clean",
	"dashboard:refresh",
}

// ddlTables are the five v11 tables with real versioned DDL at this baseline
// (openapp → open_app; adminbootstrap → admin_audit; schedule → schedule_lock/
// schedule_run; bufferflush → buffer_flush_log).
var ddlTables = []string{"open_app", "admin_audit", "schedule_lock", "schedule_run", "buffer_flush_log"}

// TestQ99 is the Q99 domain entry for the command/table/new-N disposition
// checker. It runs the real baseline: extracts the actual server registration
// and DDL, classifies the full 70/190/11 inventory, asserts the counts and the
// key distinctions (implemented vs fail-closed vs excluded vs uncovered), and
// proves no item is silently dropped. It is a component-level check, not the
// whole-site Q99 acceptance (组件不等于整站).
func TestQ99(t *testing.T) {
	t.Run("InventoryCounts", func(t *testing.T) {
		inv := DefaultInventory()
		if got := len(inv.Commands); got != 70 {
			t.Fatalf("commands = %d, want 70", got)
		}
		if got := len(inv.Tables); got != 190 {
			t.Fatalf("tables = %d, want 190", got)
		}
		if got := len(inv.News); got != 11 {
			t.Fatalf("new items = %d, want 11", got)
		}
		// No duplicate names: a duplicate would let an item be double-counted.
		if d := duplicateNames(inv.Commands); d != "" {
			t.Fatalf("duplicate command name %q", d)
		}
		if d := duplicateTableNames(inv.Tables); d != "" {
			t.Fatalf("duplicate table name %q", d)
		}
	})

	t.Run("ServerState", func(t *testing.T) {
		registered := RegisteredCommandNames()
		// Monotonic floor: the registry may grow as commands land.
		if got := len(registered); got < 13 {
			t.Fatalf("registered commands = %d, want >= 13 (regression)", got)
		}
		impl, err := ImplementedCommandNames()
		if err != nil {
			t.Fatalf("ImplementedCommandNames(): %v", err)
		}
		// Monotonic floor: buffer:flush-all must stay implemented (regression
		// lock); additional implemented commands are forward progress.
		if !containsString(impl, "buffer:flush-all") {
			t.Fatalf("implemented commands = %v, want to include buffer:flush-all", impl)
		}
		// Monotonic floor: the five known DDL tables must stay present; new DDL
		// tables are forward progress.
		ddl := DDLTableNames()
		for _, name := range ddlTables {
			if !containsString(ddl, name) {
				t.Fatalf("DDL table %q missing (regression)", name)
			}
		}
	})

	t.Run("AutoMigratePaths", func(t *testing.T) {
		// ensure_tables.go + RegisterTables (gorm.go) AutoMigrate only GVA
		// infrastructure models (server/model 仅 common/example/system + the
		// announcement plugin model + the casbin adapter) — none of the 190 v11
		// business tables. The versionledger path is the only table-creation
		// path overlapping the v11 inventory.
		pkgs, err := AutoMigrateModelPackages()
		if err != nil {
			t.Fatalf("AutoMigrateModelPackages(): %v", err)
		}
		want := []string{"adapter", "example", "model", "sysModel", "system"}
		if !stringSliceEqual(pkgs, want) {
			t.Fatalf("AutoMigrate model packages = %v, want %v (GVA infra only, no v11 business model)", pkgs, want)
		}
	})

	t.Run("CommandDispositions", func(t *testing.T) {
		inv := DefaultInventory()
		st, err := ExtractServerState(inv.News)
		if err != nil {
			t.Fatalf("ExtractServerState(): %v", err)
		}
		rep := BuildReport(inv, st, DefaultExclusions())

		got := countDispositions(rep.Commands)
		// Monotonic: implemented must not regress below the floor; excluded is
		// stable; uncovered is the remainder and only shrinks as commands land.
		if got[DispositionImplemented] < 1 {
			t.Fatalf("command implemented = %d, want >= 1 (regression)", got[DispositionImplemented])
		}
		if got[DispositionExcluded] != 7 {
			t.Fatalf("command excluded = %d, want 7", got[DispositionExcluded])
		}

		// buffer:flush-all must stay implemented.
		if rep.Commands["buffer:flush-all"].Disposition != DispositionImplemented {
			t.Fatal("buffer:flush-all not classified implemented")
		}

		// Fail-closed entries may become implemented (forward progress) but
		// must never be excluded (silent drop).
		for _, name := range failClosedCommands {
			if rep.Commands[name].Disposition == DispositionExcluded {
				t.Fatalf("fail-closed command %q excluded (silent drop)", name)
			}
		}
	})

	t.Run("TableDispositions", func(t *testing.T) {
		inv := DefaultInventory()
		st, err := ExtractServerState(inv.News)
		if err != nil {
			t.Fatalf("ExtractServerState(): %v", err)
		}
		rep := BuildReport(inv, st, DefaultExclusions())

		got := countDispositions(rep.Tables)
		// Monotonic: implemented must not regress below the floor; excluded is
		// stable; uncovered is the remainder.
		if got[DispositionImplemented] < 5 {
			t.Fatalf("table implemented = %d, want >= 5 (regression)", got[DispositionImplemented])
		}
		if got[DispositionExcluded] != 1 {
			t.Fatalf("table excluded = %d, want 1", got[DispositionExcluded])
		}
		for _, name := range ddlTables {
			if rep.Tables[name].Disposition != DispositionImplemented {
				t.Fatalf("table %q = %q, want implemented", name, rep.Tables[name].Disposition)
			}
		}
	})

	t.Run("NewItemDispositions", func(t *testing.T) {
		inv := DefaultInventory()
		st, err := ExtractServerState(inv.News)
		if err != nil {
			t.Fatalf("ExtractServerState(): %v", err)
		}
		rep := BuildReport(inv, st, DefaultExclusions())

		// Monotonic: a new-N item may move from uncovered to implemented
		// (forward progress), but must never be excluded (silent drop) and the
		// total must stay stable (11 identifiers).
		got := countDispositions(rep.News)
		if got[DispositionExcluded] != 0 {
			t.Fatalf("new-item dispositions = %v, want 0 excluded (silent drop)", got)
		}
		if got[DispositionImplemented]+got[DispositionUncovered] != 11 {
			t.Fatalf("new-item dispositions = %v, want 11 total (implemented+uncovered)", got)
		}
	})

	t.Run("NoSilentDrop", func(t *testing.T) {
		inv := DefaultInventory()
		st, err := ExtractServerState(inv.News)
		if err != nil {
			t.Fatalf("ExtractServerState(): %v", err)
		}
		rep := BuildReport(inv, st, DefaultExclusions())
		if err := Validate(inv, rep); err != nil {
			t.Fatalf("Validate() = %v, want nil (every inventory item disposed)", err)
		}
	})

	t.Run("ExclusionMarkersConsistent", func(t *testing.T) {
		// The X/Z domain markers in commands.tsv must map exactly onto the
		// exclusion list, so the excluded/re-homed set cannot drift silently.
		inv := DefaultInventory()
		ex := DefaultExclusions()
		var xz []string
		for _, c := range inv.Commands {
			if c.Domain == "X" || c.Domain == "Z" {
				xz = append(xz, c.Name)
			}
		}
		sort.Strings(xz)
		want := []string{"anomaly:detect", "quality:rebuild", "template:convert-v10", "v10:migrate", "v10:post-migrate", "v10:precheck"}
		if !stringSliceEqual(xz, want) {
			t.Fatalf("X/Z commands = %v, want %v", xz, want)
		}
		for _, name := range xz {
			if _, ok := ex.Commands[name]; !ok {
				t.Fatalf("X/Z command %q missing from exclusion list (silent)", name)
			}
		}
	})

	t.Run("Summary", func(t *testing.T) {
		inv := DefaultInventory()
		st, err := ExtractServerState(inv.News)
		if err != nil {
			t.Fatalf("ExtractServerState(): %v", err)
		}
		rep := BuildReport(inv, st, DefaultExclusions())
		t.Logf("commands: implemented=%d excluded=%d uncovered=%d",
			countDispositions(rep.Commands)[DispositionImplemented],
			countDispositions(rep.Commands)[DispositionExcluded],
			countDispositions(rep.Commands)[DispositionUncovered])
		t.Logf("tables: implemented=%d excluded=%d uncovered=%d",
			countDispositions(rep.Tables)[DispositionImplemented],
			countDispositions(rep.Tables)[DispositionExcluded],
			countDispositions(rep.Tables)[DispositionUncovered])
		t.Logf("new items: implemented=%d uncovered=%d (组件不等于整站：命令/表/新增 N 处置核对器已闭环，路由/菜单/迁移接线归整合人)",
			countDispositions(rep.News)[DispositionImplemented],
			countDispositions(rep.News)[DispositionUncovered])
	})
}

// TestStateExtractionMatchesBaseline pins the real extraction results (真实调用点)
// so a future change that silently rewires registration or DDL is caught.
func TestStateExtractionMatchesBaseline(t *testing.T) {
	registered := RegisteredCommandNames()
	// Monotonic floor: the registry may grow as commands land.
	if got := len(registered); got < 13 {
		t.Fatalf("registered = %d, want >= 13", got)
	}
	if registered[0] != "buffer:flush-all" {
		t.Fatalf("first registered command = %q, want buffer:flush-all", registered[0])
	}

	keys, err := ImplementedCommandKeys()
	if err != nil {
		t.Fatalf("ImplementedCommandKeys(): %v", err)
	}
	// Monotonic floor: buffer_flush must remain implemented.
	if !containsString(keys, "buffer_flush") {
		t.Fatalf("implemented keys = %v, want to include buffer_flush", keys)
	}
}

func duplicateNames(cmds []Command) string {
	seen := map[string]bool{}
	for _, c := range cmds {
		if seen[c.Name] {
			return c.Name
		}
		seen[c.Name] = true
	}
	return ""
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func duplicateTableNames(tables []Table) string {
	seen := map[string]bool{}
	for _, t := range tables {
		if seen[t.Name] {
			return t.Name
		}
		seen[t.Name] = true
	}
	return ""
}

func stringSetEqual(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	gs := append([]string(nil), got...)
	ws := append([]string(nil), want...)
	sort.Strings(gs)
	sort.Strings(ws)
	for i := range gs {
		if gs[i] != ws[i] {
			return false
		}
	}
	return true
}

func stringSliceEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
