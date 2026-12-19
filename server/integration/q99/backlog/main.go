// Command backlog dumps the v11 feature-surface backlog — the uncovered theme
// pages/templates/components, commands and tables — as a TSV for the
// feature-surface-oriented dispatch plan. It uses the same inventories and
// classifiers as the Q99 checkers, so the numbers match the acceptance gates.
package main

import (
	"fmt"
	"os"

	"github.com/flipped-aurora/gin-vue-admin/server/integration/q99/assetmatrix"
	"github.com/flipped-aurora/gin-vue-admin/server/integration/q99/cmdtable"
)

func main() {
	inv := assetmatrix.DefaultInventory()
	st, err := assetmatrix.ExtractServerState()
	if err != nil {
		fmt.Fprintln(os.Stderr, "ExtractServerState:", err)
		os.Exit(1)
	}
	rep := assetmatrix.BuildReport(inv, st)

	uncovered := func(d cmdtable.Disposition) bool { return d == cmdtable.DispositionUncovered }

	var pages, templates, components int
	for _, p := range inv.Pages {
		if r, ok := rep.Pages[pageKey(p)]; ok && uncovered(r.Disposition) {
			pt, _ := assetmatrix.PageTypeOf(p.Action)
			fmt.Printf("PAGE\t%s\t%s\t%s\t%s\t%s\n", p.Theme, p.Method, p.Route, p.Action, pt)
			pages++
		}
	}
	for _, t := range inv.Templates {
		if r, ok := rep.Templates[templateKey(t)]; ok && uncovered(r.Disposition) {
			fmt.Printf("TEMPLATE\t%s\t%s\n", t.Theme, t.Path)
			templates++
		}
	}
	for _, c := range inv.Components {
		if r, ok := rep.Components[componentKey(c)]; ok && uncovered(r.Disposition) {
			fmt.Printf("COMPONENT\t%s\n", c.Path)
			components++
		}
	}

	cinv := cmdtable.DefaultInventory()
	cst, err := cmdtable.ExtractServerState(cinv.News)
	if err != nil {
		fmt.Fprintln(os.Stderr, "cmdtable ExtractServerState:", err)
		os.Exit(1)
	}
	crep := cmdtable.BuildReport(cinv, cst, cmdtable.DefaultExclusions())

	var commands, tables int
	for _, c := range cinv.Commands {
		if r, ok := crep.Commands[c.Name]; ok && uncovered(r.Disposition) {
			fmt.Printf("COMMAND\t%s\t%s\n", c.Name, c.Domain)
			commands++
		}
	}
	for _, t := range cinv.Tables {
		if r, ok := crep.Tables[t.Name]; ok && uncovered(r.Disposition) {
			fmt.Printf("TABLE\t%s\n", t.Name)
			tables++
		}
	}

	fmt.Fprintf(os.Stderr, "backlog: pages=%d templates=%d components=%d commands=%d tables=%d\n",
		pages, templates, components, commands, tables)
}

func pageKey(p assetmatrix.Page) string {
	return p.Theme + "\x00" + p.Method + "\x00" + p.Route + "\x00" + p.Action
}
func templateKey(t assetmatrix.Template) string   { return t.Theme + "\x00" + t.Path }
func componentKey(c assetmatrix.Component) string { return c.Path }
