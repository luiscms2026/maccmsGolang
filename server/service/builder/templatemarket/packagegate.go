package templatemarket

import (
	"path"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg"
)

// This file implements the whole-package gate (v11 ThemeGate::runPackage) used
// by the market install: every .twig file in the extracted package must pass the
// Go ThemeGate equivalent (contract regex blacklist + whitelist-function compile,
// never invoking PHP), with the rejection reason prefixed by the relpath.
//
// The Go gate is the one owned by templatepkg (the online-edit slice): the
// authoritative contract blacklist and whitelisted FuncMap live there, so this
// package reuses templatepkg.Gate rather than duplicating them. v11's additional
// "smoke render" of html/index/index, html/type/index and html/vod/detail is a
// Twig-specific concern ({% extends %}/{% include %}/macro across an ArrayLoader
// namespace) that has no html/template equivalent — the Go themes are rewritten
// in html/template + Alpine.js (confirmed.md D1b) and the Go-side gate is
// "模板语法解析 + 白名单函数 + 危险构造拒绝" (06-builder.md E). Running the
// per-file gate over every .twig in the package is therefore the documented Go
// equivalent of the whole-package gate.

// PackageGate runs the whole-package gate over an extracted package's files.
type PackageGate struct {
	gate *templatepkg.Gate
}

// NewPackageGate returns a PackageGate reusing the templatepkg single-file gate.
func NewPackageGate() *PackageGate {
	return &PackageGate{gate: templatepkg.NewGate()}
}

// GateResult is one whole-package gate outcome. Errors are log-only (v11 logs
// them; the thrown exception carries only template_package_invalid).
type GateResult struct {
	Passed bool
	Errors []string
}

// RunPackage runs the per-file gate over every .twig file, collecting
// relpath-prefixed errors. The extension test is case-insensitive (mirroring
// the fileguard's own strtolower of the extension), so a package shipping
// `html/index/index.TWIG` with a forbidden construct cannot bypass the gate on
// the case of the extension. A package with zero .twig files passes the gate
// here (the fileguard already rejected such a package via missing_html); v11
// runPackage likewise reports no gate errors for an empty template set.
func (g *PackageGate) RunPackage(files map[string]string, packName string) GateResult {
	var errs []string
	for relpath, content := range files {
		if !strings.EqualFold(path.Ext(relpath), ".twig") {
			continue
		}
		if r := g.gate.Run(content); !r.Passed {
			for _, e := range r.Errors {
				errs = append(errs, relpath+": "+e)
			}
		}
	}
	if len(errs) > 0 {
		return GateResult{Passed: false, Errors: errs}
	}
	return GateResult{Passed: true}
}
