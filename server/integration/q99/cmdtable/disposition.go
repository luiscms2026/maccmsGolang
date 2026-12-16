// Package cmdtable implements the Q99 命令/表/新增 N 处置核对器 (command /
// table / new-N disposition checker). It cross-references the v11 inventory —
// 70 commands (docs/reference/raw/commands.tsv), 190 tables
// (docs/reference/raw/tables.tsv) and 11 wave11 new-N identifiers
// (docs/plans/wave11-teams.tsv) — against the actual server registration and
// table-creation paths, and asserts that every item carries exactly one
// disposition:
//
//   - implemented (实现): a registered command with a real handler, or a table
//     with real DDL;
//   - excluded (排除+负例): deliberately out of scope, each carrying a
//     documented negative example (v10 compat commands, the 支付回调清理
//     不移植 command, re-homed Z commands, demo-plugin tables);
//   - uncovered (未覆盖如实标注): neither implemented nor excluded — reported
//     explicitly with a reason, never silently dropped.
//
// The "no silent drop" guarantee is Validate: it fails when any inventory item
// is missing from the report, has an empty disposition, or an excluded/
// uncovered item lacks its reason. A registered-but-fail-closed command is
// classified Uncovered (未实现), never Implemented, because registration in the
// schedule registry is not the same as having a real handler.
//
// This package is a component, not the whole-site Q99 acceptance (组件不等于整站):
// it owns only the disposition mechanics and the baseline evidence. Route/menu/
// HTTP wiring, migration numbering and cross-node behaviour stay with the
// integrator.
package cmdtable

import "fmt"

// Disposition is the three-way outcome for one inventory item.
type Disposition string

const (
	// DispositionImplemented marks an item with a real server implementation.
	DispositionImplemented Disposition = "implemented"
	// DispositionExcluded marks an item deliberately out of scope; its Result
	// must carry the negative example as Reason.
	DispositionExcluded Disposition = "excluded"
	// DispositionUncovered marks an item neither implemented nor excluded; its
	// Result must carry the honest annotation as Reason (未覆盖如实标注).
	DispositionUncovered Disposition = "uncovered"
)

// Result is one item's disposition plus the supporting reason. Reason is
// mandatory for Excluded (the negative example) and Uncovered (why it is not
// yet covered); Implemented leaves it empty.
type Result struct {
	Disposition Disposition
	Reason      string
}

// Command is one v11 command inventory row (commands.tsv). Domain is the
// commands.tsv 域 column: "01".."18" for the owning domain, "X" for a v10
// compatibility candidate, "Z" for a shared / re-homed command.
type Command struct {
	Name   string // e.g. "buffer:flush-all"
	Domain string // "01".."18", "X" or "Z"
}

// Table is one v11 table inventory row (tables.tsv). Only the table name is
// tracked; the PHP migration evidence lives in tables.tsv itself.
type Table struct {
	Name string // e.g. "open_app"
}

// NewItem is one wave11 new-N identifier (wave11-teams.tsv). Package is the
// target Go package path relative to the worktree root, e.g.
// "server/service/catalog/publicapi".
type NewItem struct {
	ID      string // e.g. "N035"
	Package string // target Go package path
	Domain  string // e.g. "D03"
}

// Inventory is the complete item universe the checker must dispose. Nothing in
// it may be left without a disposition.
type Inventory struct {
	Commands []Command
	Tables   []Table
	News     []NewItem
}

// ServerState is the actual server registration, extracted from the real code
// (state.go) rather than hand-asserted, so the disposition cannot be faked.
type ServerState struct {
	// RegisteredCommands holds command names registered in the production
	// schedule registry (service/jobs/schedule.DefaultRegistry).
	RegisteredCommands map[string]bool
	// ImplementedCommands holds command names with a real handler in
	// initialize/schedule_worker.go's dispatch (a subset of
	// RegisteredCommands). Registered-but-not-implemented commands are
	// fail-closed and stay 未实现.
	ImplementedCommands map[string]bool
	// DDLTables holds v11 table names created by real DDL (versionledger
	// business migrations).
	DDLTables map[string]bool
	// ImplementedNews holds new-N identifiers whose target package exists with
	// non-test Go code.
	ImplementedNews map[string]bool
}

// Exclusions are the evidence-based exclusion rules (排除+负例). Each entry maps
// an item name to its negative example: the reason it is deliberately out of
// scope.
type Exclusions struct {
	Commands map[string]string
	Tables   map[string]string
}

// ClassifyCommands assigns each command its disposition against the real
// registration and exclusion rules.
func ClassifyCommands(cmds []Command, st ServerState, ex Exclusions) map[string]Result {
	out := make(map[string]Result, len(cmds))
	for _, c := range cmds {
		out[c.Name] = classifyCommand(c, st, ex)
	}
	return out
}

func classifyCommand(c Command, st ServerState, ex Exclusions) Result {
	if reason, ok := ex.Commands[c.Name]; ok {
		return Result{Disposition: DispositionExcluded, Reason: reason}
	}
	// Implemented strictly requires BOTH registration and a real handler: a
	// command in ImplementedCommands but not RegisteredCommands is inconsistent
	// state and falls through to uncovered, never a false "implemented".
	if st.RegisteredCommands[c.Name] && st.ImplementedCommands[c.Name] {
		return Result{Disposition: DispositionImplemented}
	}
	if st.RegisteredCommands[c.Name] {
		return Result{Disposition: DispositionUncovered, Reason: "registered in schedule registry but fail-closed (未实现)"}
	}
	return Result{Disposition: DispositionUncovered, Reason: "command not registered in server"}
}

// ClassifyTables assigns each table its disposition against the real DDL and
// exclusion rules.
func ClassifyTables(tables []Table, st ServerState, ex Exclusions) map[string]Result {
	out := make(map[string]Result, len(tables))
	for _, t := range tables {
		out[t.Name] = classifyTable(t, st, ex)
	}
	return out
}

func classifyTable(t Table, st ServerState, ex Exclusions) Result {
	if reason, ok := ex.Tables[t.Name]; ok {
		return Result{Disposition: DispositionExcluded, Reason: reason}
	}
	if st.DDLTables[t.Name] {
		return Result{Disposition: DispositionImplemented}
	}
	return Result{Disposition: DispositionUncovered, Reason: "no table DDL in server (未覆盖)"}
}

// ClassifyNews assigns each new-N identifier its disposition against the real
// package presence. New-N items have no exclusions: they are in-scope additions,
// so they are either implemented (package present) or uncovered (not yet built).
func ClassifyNews(items []NewItem, st ServerState) map[string]Result {
	out := make(map[string]Result, len(items))
	for _, n := range items {
		if st.ImplementedNews[n.ID] {
			out[n.ID] = Result{Disposition: DispositionImplemented}
		} else {
			out[n.ID] = Result{Disposition: DispositionUncovered, Reason: "new-N package not yet implemented in this baseline"}
		}
	}
	return out
}

// Report is the disposition outcome for a whole inventory.
type Report struct {
	Commands map[string]Result
	Tables   map[string]Result
	News     map[string]Result
}

// BuildReport classifies a full inventory against real state and exclusions.
func BuildReport(inv Inventory, st ServerState, ex Exclusions) Report {
	return Report{
		Commands: ClassifyCommands(inv.Commands, st, ex),
		Tables:   ClassifyTables(inv.Tables, st, ex),
		News:     ClassifyNews(inv.News, st),
	}
}

// Validate asserts the "every item has a disposition" guarantee (断言每项有处置):
// every inventory item must appear in the report with one of the three valid
// dispositions; excluded items must carry a negative example (Reason); uncovered
// items must be honestly annotated (Reason). It returns an error naming the
// first silent or mis-disposed item — the exact opposite of a silent drop
// (被标未覆盖而非静默). Extra report entries that are not in the inventory are
// not a silent drop and are left to the caller's discretion.
func Validate(inv Inventory, rep Report) error {
	for _, c := range inv.Commands {
		if err := validateOne(c.Name, "command", rep.Commands[c.Name]); err != nil {
			return err
		}
	}
	for _, t := range inv.Tables {
		if err := validateOne(t.Name, "table", rep.Tables[t.Name]); err != nil {
			return err
		}
	}
	for _, n := range inv.News {
		if err := validateOne(n.ID, "new item", rep.News[n.ID]); err != nil {
			return err
		}
	}
	return nil
}

func validateOne(name, kind string, r Result) error {
	switch r.Disposition {
	case DispositionImplemented, DispositionExcluded, DispositionUncovered:
	default:
		return fmt.Errorf("%s %q: no disposition (silent drop)", kind, name)
	}
	if r.Disposition == DispositionImplemented {
		return nil
	}
	if r.Reason == "" {
		return fmt.Errorf("%s %q: %s without reason/negative example (silent)", kind, name, r.Disposition)
	}
	return nil
}

// countDispositions returns the per-disposition tally for a result map.
func countDispositions(results map[string]Result) map[Disposition]int {
	out := make(map[Disposition]int, 3)
	for _, r := range results {
		out[r.Disposition]++
	}
	return out
}
