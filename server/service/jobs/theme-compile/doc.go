// Package themecompile implements the D06 `theme:compile` command — the Go
// equivalent of v11 app/common/command/ThemeCompile.php (issue #1120): a
// build-time compile pass over the theme template files (built-in theme packs
// plus the Page Builder kit shared fragments) that produces compiled templates
// and fails closed when any template fails to compile.
//
// v11 facts reproduced (ThemeCompile.php / ThemeRenderer::precompile):
//
//   - `php think theme:compile` runs at build time only (docker/release/
//     build.inc.sh invokes it before generating the integrity manifest); the
//     runtime only reads the compiled output (ReadOnlyTwigCache).
//   - It clears the precompiled directory, then compiles every `*.twig` under
//     each built-in theme pack (the directories under TemplateListService::
//     basePath(), dot-dirs skipped) plus the Page Builder kit `@shared`
//     fragments (PageBuilderKitPaths::kitRoot()/twig and /shared).
//   - Any template that fails to compile is recorded by name with its error
//     message; the command prints each failure plus the summary
//     "已编译 N 个模板，失败 M 个" and returns exit code 0 only when there are
//     zero failures (exit 1 otherwise) — a fail-closed contract, never a
//     silent skip and never a fake success.
//
// Go adaptation (confirmed.md B04/D1b, 06-builder.md §E): the rewrite uses Go
// html/template rather than Twig, so the "Twig sandbox render" is replaced by
// the ThemeGate equivalent — a Go-template parse against a whitelist FuncMap
// plus an explicit rejection of Twig-specific constructs. This package reuses
// templatepkg.Gate (server/service/builder/templatepkg) so the build-time
// compile and the online-edit save gate enforce identical rules; PHP is never
// invoked. Go templates parse in memory with no persistent compiled cache, so
// the v11 "clear the output directory" step has no Go counterpart: the command
// is a compile-verify pass whose observable result is the compiled/failed
// counts and the per-template failure list.
//
// Scope of this slice: the compile-verify body (Compiler), the command layer
// (Command.Run → (output, error) with fail-closed semantics) and the template
// enumeration seam (Source). Out of scope (integrator / later slices): the
// production Source that enumerates the installed theme packages from object
// storage and the built-in packs (this package only consumes the seam), the
// scheduler/command dispatch registration (the 16-jobs integrator wires
// Command.Run into the schedule command runner), and the SSR runtime rendering
// of the compiled templates (05-ssr). This package touches no shared registry,
// menu, route or migration.
package themecompile
