package themecompile

import (
	"context"
	"fmt"
	"strings"
)

// Command implements the `theme:compile` command handler (v11
// app/common/command/ThemeCompile.php): enumerate the theme template files,
// compile them, render the v11-style output and fail closed — a non-nil Run
// error maps to a non-zero exit code (a visible failure recorded in
// schedule_run.output), never a silent no-op and never a fake success.
//
// The compile body lives in Compiler (this package's compile.go), which reuses
// templatepkg.Gate (the ThemeGate equivalent): contract blacklist + whitelist
// FuncMap + Go-template parse. The v11 precompile's "clear the output directory"
// step has no Go counterpart — html/template parses in memory and there is no
// persistent compiled cache — so the Go command is a compile-verify pass whose
// observable result is the compiled/failed counts and the per-template failure
// list (see the package doc).
//
// Scheduler/command-dispatch registration is the integrator's serial wiring:
// this package only exposes the handler the schedule command runner dispatches
// to. theme:compile is a build-time command in v11 (php think theme:compile,
// invoked by docker/release/build.inc.sh), not a scheduled task; whether and
// how it is registered is decided by the 16-jobs integrator, not here.
type Command struct {
	source   Source
	compiler *Compiler
}

// NewCommand returns a Command over the given source. The source is required;
// Run fails closed (ErrNotWired) when it is nil.
func NewCommand(source Source) *Command {
	return &Command{source: source, compiler: NewCompiler()}
}

// Run executes theme:compile and returns its rendered output. A non-nil error
// means the command failed and the caller must surface a non-zero exit code —
// never treat it as a silent skip. On a compile failure the error carries the
// full v11-style output (failure lines + summary) so the schedule worker
// records the complete detail in run.output.
func (c *Command) Run(ctx context.Context) (string, error) {
	if c == nil || c.source == nil {
		return "", ErrNotWired
	}
	if c.compiler == nil {
		c.compiler = NewCompiler()
	}
	files, err := c.source.Files(ctx)
	if err != nil {
		return "", fmt.Errorf("theme:compile: 枚举主题模板失败: %w", err)
	}
	res := c.compiler.Compile(files)
	output := renderOutput(res)
	if len(res.Failed) > 0 {
		return "", fmt.Errorf("theme:compile: 有 %d 个模板编译失败\n%s", len(res.Failed), output)
	}
	return output, nil
}

// renderOutput renders the v11 command output (ThemeCompile::execute's lines,
// console markup stripped): one failure line per failed template, then the
// summary. The v11 "输出目录" term is dropped because the Go compile has no
// persistent compiled-path directory (see the package doc).
func renderOutput(res Result) string {
	var b strings.Builder
	for _, f := range res.Failed {
		fmt.Fprintf(&b, "编译失败 %s：%s\n", f.Name, f.Message)
	}
	fmt.Fprintf(&b, "已编译 %d 个模板，失败 %d 个", res.Compiled, len(res.Failed))
	return b.String()
}
