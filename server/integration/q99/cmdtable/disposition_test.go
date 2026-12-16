package cmdtable

import (
	"strings"
	"testing"
)

// syntheticInventory is a small all-disposed inventory used to exercise the
// checker mechanics independently of the real baseline.
func syntheticInventory() Inventory {
	return Inventory{
		Commands: []Command{
			{Name: "buffer:flush-all", Domain: "16"}, // implemented
			{Name: "vod:publish-due", Domain: "02"},  // registered but fail-closed
			{Name: "v10:migrate", Domain: "X"},       // excluded (v10 compat)
			{Name: "seo:generate", Domain: "05"},     // not registered → uncovered
		},
		Tables: []Table{
			{Name: "open_app"},         // implemented (DDL)
			{Name: "plugin_demo_note"}, // excluded (demo plugin)
			{Name: "vod"},              // no DDL → uncovered
		},
		News: []NewItem{
			{ID: "N035", Package: "server/service/catalog/publicapi", Domain: "D03"}, // uncovered
		},
	}
}

func syntheticState() ServerState {
	return ServerState{
		RegisteredCommands:  map[string]bool{"buffer:flush-all": true, "vod:publish-due": true},
		ImplementedCommands: map[string]bool{"buffer:flush-all": true},
		DDLTables:           map[string]bool{"open_app": true},
		ImplementedNews:     map[string]bool{},
	}
}

func syntheticExclusions() Exclusions {
	return Exclusions{
		Commands: map[string]string{"v10:migrate": "v10 兼容入口不移植（X）"},
		Tables:   map[string]string{"plugin_demo_note": "demo 插件不移植（A01）"},
	}
}

// TestCheckerAllDisposedPasses is the positive case (正例：合成清单全处置通过): a
// synthetic inventory where every item carries a disposition builds a complete
// report and Validate returns nil.
func TestCheckerAllDisposedPasses(t *testing.T) {
	inv := syntheticInventory()
	rep := BuildReport(inv, syntheticState(), syntheticExclusions())

	if err := Validate(inv, rep); err != nil {
		t.Fatalf("Validate() = %v, want nil (every item disposed)", err)
	}

	want := map[Disposition]int{DispositionImplemented: 1, DispositionExcluded: 1, DispositionUncovered: 2}
	if got := countDispositions(rep.Commands); !dispositionsEqual(got, want) {
		t.Fatalf("command dispositions = %v, want %v", got, want)
	}
	wantTables := map[Disposition]int{DispositionImplemented: 1, DispositionExcluded: 1, DispositionUncovered: 1}
	if got := countDispositions(rep.Tables); !dispositionsEqual(got, wantTables) {
		t.Fatalf("table dispositions = %v, want %v", got, wantTables)
	}
}

// TestTableWithoutDDLIsUncovered is the negative case (反例：表无 DDL 被标未覆盖
// 而非静默): a table absent from the DDL set is classified Uncovered and stays
// present in the report — never silently dropped.
func TestTableWithoutDDLIsUncovered(t *testing.T) {
	inv := Inventory{Tables: []Table{{Name: "vod"}}}
	rep := BuildReport(inv, ServerState{DDLTables: map[string]bool{"open_app": true}}, Exclusions{})

	r, ok := rep.Tables["vod"]
	if !ok {
		t.Fatal("table \"vod\" missing from report (silent drop)")
	}
	if r.Disposition != DispositionUncovered {
		t.Fatalf("table \"vod\" disposition = %q, want %q", r.Disposition, DispositionUncovered)
	}
	if r.Reason == "" {
		t.Fatal("uncovered table must carry a reason (未覆盖如实标注)")
	}
	if err := Validate(inv, rep); err != nil {
		t.Fatalf("Validate() = %v, want nil (uncovered is a valid, honest disposition)", err)
	}
}

// TestFailClosedCommandIsUncoveredNotImplemented is the negative case (反例：命令
// 未注册/fail-closed 项仍标未实现 被标未覆盖而非静默): a command registered in
// the schedule registry but without a real handler (fail-closed) must be
// classified Uncovered, never Implemented.
func TestFailClosedCommandIsUncoveredNotImplemented(t *testing.T) {
	st := ServerState{
		RegisteredCommands:  map[string]bool{"buffer:flush-all": true, "vod:publish-due": true},
		ImplementedCommands: map[string]bool{"buffer:flush-all": true},
	}
	inv := Inventory{Commands: []Command{{Name: "vod:publish-due", Domain: "02"}}}
	rep := BuildReport(inv, st, Exclusions{})

	r := rep.Commands["vod:publish-due"]
	if r.Disposition == DispositionImplemented {
		t.Fatalf("fail-closed command classified Implemented, want %q (注册 ≠ 实现)", DispositionUncovered)
	}
	if r.Disposition != DispositionUncovered {
		t.Fatalf("disposition = %q, want %q", r.Disposition, DispositionUncovered)
	}
	if !strings.Contains(r.Reason, "fail-closed") {
		t.Fatalf("reason = %q, want it to record the fail-closed (未实现) status", r.Reason)
	}
}

// TestUnregisteredCommandIsUncovered is the negative case: a command not in the
// registry and not excluded is classified Uncovered (reported, not silent).
func TestUnregisteredCommandIsUncovered(t *testing.T) {
	inv := Inventory{Commands: []Command{{Name: "seo:generate", Domain: "05"}}}
	rep := BuildReport(inv, ServerState{}, Exclusions{})

	r := rep.Commands["seo:generate"]
	if r.Disposition != DispositionUncovered {
		t.Fatalf("disposition = %q, want %q", r.Disposition, DispositionUncovered)
	}
	if r.Reason == "" {
		t.Fatal("uncovered command must carry a reason")
	}
}

// TestSilentDropDetected is the enforcement of 而非静默: a report that omits an
// inventory item fails Validate, naming the missing item.
func TestSilentDropDetected(t *testing.T) {
	inv := Inventory{
		Commands: []Command{{Name: "buffer:flush-all", Domain: "16"}},
		Tables:   []Table{{Name: "open_app"}, {Name: "vod"}},
	}
	// A buggy report that only carries the implemented table and drops "vod".
	rep := Report{
		Commands: map[string]Result{"buffer:flush-all": {Disposition: DispositionImplemented}},
		Tables:   map[string]Result{"open_app": {Disposition: DispositionImplemented}},
		News:     map[string]Result{},
	}
	err := Validate(inv, rep)
	if err == nil {
		t.Fatal("Validate() = nil, want error for the silently-dropped table \"vod\"")
	}
	if !strings.Contains(err.Error(), "vod") {
		t.Fatalf("Validate() error = %q, want it to name the dropped item \"vod\"", err)
	}
}

// TestExcludedWithoutNegativeExampleFails enforces that Excluded items carry a
// negative example (排除+负例): an excluded item with an empty reason is a
// silent disposition and must fail validation.
func TestExcludedWithoutNegativeExampleFails(t *testing.T) {
	inv := Inventory{Commands: []Command{{Name: "v10:migrate", Domain: "X"}}}
	rep := Report{
		Commands: map[string]Result{"v10:migrate": {Disposition: DispositionExcluded}},
		Tables:   map[string]Result{},
		News:     map[string]Result{},
	}
	if err := Validate(inv, rep); err == nil {
		t.Fatal("Validate() = nil, want error for excluded item without a negative example")
	}
}

// TestImplementationsAreSubsetOfRegistered asserts the classifier never marks a
// command implemented unless it is both registered and has a real handler.
func TestImplementationsAreSubsetOfRegistered(t *testing.T) {
	st := ServerState{
		RegisteredCommands:  map[string]bool{"buffer:flush-all": true},
		ImplementedCommands: map[string]bool{"buffer:flush-all": true, "ghost:command": true},
	}
	inv := Inventory{Commands: []Command{{Name: "ghost:command", Domain: "16"}}}
	rep := BuildReport(inv, st, Exclusions{})
	if rep.Commands["ghost:command"].Disposition == DispositionImplemented {
		t.Fatal("ghost:command marked implemented despite not being registered")
	}
}

func dispositionsEqual(a, b map[Disposition]int) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range b {
		if a[k] != v {
			return false
		}
	}
	return true
}
