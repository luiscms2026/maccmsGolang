package themecompile

import (
	"strings"
	"testing"
)

// TestCompilerCompile verifies the Compiler's per-file gate integration: valid
// whitelisted templates pass, while forbidden Twig constructs, unregistered
// functions and syntax errors each fail with the gate's rejection reasons, and
// the failure list is sorted by name for deterministic output.
func TestCompilerCompile(t *testing.T) {
	t.Run("all_valid", func(t *testing.T) {
		res := NewCompiler().Compile([]TemplateFile{
			{Name: "default/html/vod/index", Content: `{{ theme "logo" }}`},
			{Name: "@shared/twig/rss", Content: `{{ asset "app.css" }}`},
		})
		if res.Compiled != 2 {
			t.Fatalf("Compiled = %d, want 2", res.Compiled)
		}
		if len(res.Failed) != 0 {
			t.Fatalf("Failed = %v, want empty", res.Failed)
		}
	})

	t.Run("forbidden_twig_construct_fails", func(t *testing.T) {
		res := NewCompiler().Compile([]TemplateFile{
			{Name: "default/index", Content: `{{ x|sort }}`},
		})
		if res.Compiled != 0 {
			t.Fatalf("Compiled = %d, want 0", res.Compiled)
		}
		if len(res.Failed) != 1 {
			t.Fatalf("len(Failed) = %d, want 1", len(res.Failed))
		}
		if res.Failed[0].Name != "default/index" {
			t.Fatalf("Failed[0].Name = %q, want default/index", res.Failed[0].Name)
		}
		if !strings.Contains(res.Failed[0].Message, "sort") {
			t.Fatalf("Failed[0].Message = %q, want contains sort", res.Failed[0].Message)
		}
	})

	t.Run("twig_tag_fails", func(t *testing.T) {
		res := NewCompiler().Compile([]TemplateFile{
			{Name: "kanju/x", Content: `{% extends 'base.twig' %}`},
		})
		if len(res.Failed) != 1 {
			t.Fatalf("len(Failed) = %d, want 1", len(res.Failed))
		}
		if !strings.Contains(res.Failed[0].Message, "{%") {
			t.Fatalf("Message = %q, want contains {%%", res.Failed[0].Message)
		}
	})

	t.Run("unregistered_function_fails", func(t *testing.T) {
		res := NewCompiler().Compile([]TemplateFile{
			{Name: "lulu/x", Content: `{{ evil() }}`},
		})
		if len(res.Failed) != 1 {
			t.Fatalf("len(Failed) = %d, want 1", len(res.Failed))
		}
		if !strings.Contains(res.Failed[0].Message, "not defined") {
			t.Fatalf("Message = %q, want contains not defined", res.Failed[0].Message)
		}
	})

	t.Run("syntax_error_fails", func(t *testing.T) {
		res := NewCompiler().Compile([]TemplateFile{
			{Name: "default/x", Content: `{{ unclosed`},
		})
		if len(res.Failed) != 1 {
			t.Fatalf("len(Failed) = %d, want 1", len(res.Failed))
		}
	})

	t.Run("mixed_sorted_failures", func(t *testing.T) {
		res := NewCompiler().Compile([]TemplateFile{
			{Name: "z-pack/bad", Content: `{{ unclosed`},
			{Name: "a-pack/bad", Content: `{{ evil() }}`},
			{Name: "m-pack/ok", Content: `{{ theme "logo" }}`},
		})
		if res.Compiled != 1 {
			t.Fatalf("Compiled = %d, want 1", res.Compiled)
		}
		if len(res.Failed) != 2 {
			t.Fatalf("len(Failed) = %d, want 2", len(res.Failed))
		}
		if res.Failed[0].Name != "a-pack/bad" || res.Failed[1].Name != "z-pack/bad" {
			t.Fatalf("Failed order = %q, %q; want a-pack/bad, z-pack/bad", res.Failed[0].Name, res.Failed[1].Name)
		}
	})

	t.Run("empty_files", func(t *testing.T) {
		res := NewCompiler().Compile(nil)
		if res.Compiled != 0 || len(res.Failed) != 0 {
			t.Fatalf("Compile(nil) = %+v, want zero result", res)
		}
	})
}
