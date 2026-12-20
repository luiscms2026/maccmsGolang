package themecompile

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// failingSource returns a fixed error (fault injection for the enumeration
// failure path).
type failingSource struct{ err error }

func (f failingSource) Files(context.Context) ([]TemplateFile, error) { return nil, f.err }

// TestCommandRun verifies the command layer: fail-closed on a missing source,
// enumeration-failure propagation, successful compile output, and the
// fail-closed compile-failure output carrying the per-template detail.
func TestCommandRun(t *testing.T) {
	ctx := context.Background()

	t.Run("nil_source_fail_closed", func(t *testing.T) {
		_, err := NewCommand(nil).Run(ctx)
		if !errors.Is(err, ErrNotWired) {
			t.Fatalf("Run(nil source) error = %v, want ErrNotWired", err)
		}
	})

	t.Run("nil_command_fail_closed", func(t *testing.T) {
		var c *Command
		_, err := c.Run(ctx)
		if !errors.Is(err, ErrNotWired) {
			t.Fatalf("nil Command.Run error = %v, want ErrNotWired", err)
		}
	})

	t.Run("enumeration_failure_propagates", func(t *testing.T) {
		c := NewCommand(failingSource{err: errors.New("boom")})
		_, err := c.Run(ctx)
		if err == nil {
			t.Fatal("Run = nil, want enumeration error")
		}
		if !strings.Contains(err.Error(), "boom") {
			t.Fatalf("error = %q, want contains boom", err.Error())
		}
	})

	t.Run("success_output", func(t *testing.T) {
		c := NewCommand(NewStaticSource([]TemplateFile{
			{Name: "default/home", Content: `{{ theme "logo" }}`},
			{Name: "default/vod/index", Content: `{{ asset "app.css" }}`},
		}))
		out, err := c.Run(ctx)
		if err != nil {
			t.Fatalf("Run = %v, want nil", err)
		}
		if !strings.Contains(out, "已编译 2 个模板，失败 0 个") {
			t.Fatalf("output = %q, want contains 已编译 2 个模板，失败 0 个", out)
		}
	})

	t.Run("empty_source_is_success_not_fake_failure", func(t *testing.T) {
		c := NewCommand(NewStaticSource(nil))
		out, err := c.Run(ctx)
		if err != nil {
			t.Fatalf("Run(empty) = %v, want nil (v11 exit-0 for no jobs)", err)
		}
		if !strings.Contains(out, "已编译 0 个模板，失败 0 个") {
			t.Fatalf("output = %q, want contains 已编译 0 个模板，失败 0 个", out)
		}
	})

	t.Run("compile_failure_fail_closed_with_detail", func(t *testing.T) {
		c := NewCommand(NewStaticSource([]TemplateFile{
			{Name: "default/ok", Content: `{{ theme "logo" }}`},
			{Name: "default/bad", Content: `{{ evil() }}`},
		}))
		out, err := c.Run(ctx)
		if err == nil {
			t.Fatal("Run = nil, want compile-failure error")
		}
		// The failure detail must land in the error so run.output shows it.
		if !strings.Contains(err.Error(), "default/bad") {
			t.Fatalf("error = %q, want contains default/bad", err.Error())
		}
		if !strings.Contains(err.Error(), "已编译 1 个模板，失败 1 个") {
			t.Fatalf("error = %q, want contains 已编译 1 个模板，失败 1 个", err.Error())
		}
		// The successful half must not be reported as failed.
		if strings.Contains(err.Error(), "default/ok") {
			t.Fatalf("error = %q, must not list the passing template", err.Error())
		}
		_ = out
	})
}

// TestRenderOutput verifies the v11-style output shape: one failure line per
// template plus the summary, deterministic order, no trailing directory term.
func TestRenderOutput(t *testing.T) {
	res := Result{
		Compiled: 1,
		Failed: []Failure{
			{Name: "a", Message: "compile_error: x"},
			{Name: "b", Message: "sandbox_violation: y"},
		},
	}
	out := renderOutput(res)
	want := "编译失败 a：compile_error: x\n编译失败 b：sandbox_violation: y\n已编译 1 个模板，失败 2 个"
	if out != want {
		t.Fatalf("renderOutput = %q, want %q", out, want)
	}
}
