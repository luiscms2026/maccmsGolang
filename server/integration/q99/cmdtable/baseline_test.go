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
		if got := len(registered); got != 13 {
			t.Fatalf("registered commands = %d, want 13 (schedule.DefaultRegistry)", got)
		}
		impl, err := ImplementedCommandNames()
		if err != nil {
			t.Fatalf("ImplementedCommandNames(): %v", err)
		}
		if len(impl) != 1 || impl[0] != "buffer:flush-all" {
			t.Fatalf("implemented commands = %v, want exactly [buffer:flush-all]", impl)
		}
		if got := DDLTableNames(); !stringSetEqual(got, ddlTables) {
			t.Fatalf("DDL tables = %v, want %v", got, ddlTables)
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
		want := map[Disposition]int{
			DispositionImplemented: 1,
			DispositionExcluded:    7,
			DispositionUncovered:   62,
		}
		if !dispositionsEqual(got, want) {
			t.Fatalf("command dispositions = %v, want %v", got, want)
		}

		// The one implemented command must be buffer:flush-all.
		for name, r := range rep.Commands {
			if r.Disposition == DispositionImplemented && name != "buffer:flush-all" {
				t.Fatalf("unexpected implemented command %q", name)
			}
		}
		if rep.Commands["buffer:flush-all"].Disposition != DispositionImplemented {
			t.Fatal("buffer:flush-all not classified implemented")
		}

		// All 12 fail-closed entries must be uncovered, never implemented.
		for _, name := range failClosedCommands {
			if rep.Commands[name].Disposition == DispositionImplemented {
				t.Fatalf("fail-closed command %q classified implemented", name)
			}
			if rep.Commands[name].Disposition != DispositionUncovered {
				t.Fatalf("fail-closed command %q = %q, want uncovered", name, rep.Commands[name].Disposition)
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
		want := map[Disposition]int{
			DispositionImplemented: 5,
			DispositionExcluded:    1,
			DispositionUncovered:   184,
		}
		if !dispositionsEqual(got, want) {
			t.Fatalf("table dispositions = %v, want %v", got, want)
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

		if got := countDispositions(rep.News); got[DispositionUncovered] != 11 || got[DispositionImplemented] != 0 {
			t.Fatalf("new-item dispositions = %v, want 11 uncovered / 0 implemented", got)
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
	if got := len(registered); got != 13 {
		t.Fatalf("registered = %d, want 13", got)
	}
	if registered[0] != "buffer:flush-all" {
		t.Fatalf("first registered command = %q, want buffer:flush-all", registered[0])
	}

	keys, err := ImplementedCommandKeys()
	if err != nil {
		t.Fatalf("ImplementedCommandKeys(): %v", err)
	}
	if len(keys) != 1 || keys[0] != "buffer_flush" {
		t.Fatalf("implemented keys = %v, want exactly [buffer_flush]", keys)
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
