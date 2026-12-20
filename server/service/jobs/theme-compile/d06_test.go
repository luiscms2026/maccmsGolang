package themecompile

import "testing"

// TestD06 is the domain-06 builder entry for the theme:compile command slice.
// It groups the v11 acceptance (app/common/command/ThemeCompile.php:
// fail-closed compile with exit 0 only on zero failures; a malformed or
// sandbox-violating template is recorded by name and fails the pass) under
// stable sub-test names so `go test -run '^TestD06$'` selects every case below
// instead of silently matching zero tests.
//
// theme:compile is a build-time command (not a UI flow), so it has no trace.tsv
// V entry and no cases.tsv G scenario; the acceptance below is the command's
// observable contract: positive (whitelisted templates compile, exit 0) and
// negative (forbidden Twig construct / unregistered function / syntax error →
// recorded failure, non-zero exit), plus fail-closed wiring.
func TestD06(t *testing.T) {
	t.Run("theme_compile", func(t *testing.T) {
		t.Run("valid_templates_compile_zero_failures", testThemeCompileValid)
		t.Run("forbidden_twig_construct_fails_closed", testThemeCompileForbiddenConstruct)
		t.Run("unregistered_function_fails_closed", testThemeCompileUnregisteredFunction)
		t.Run("syntax_error_fails_closed", testThemeCompileSyntaxError)
		t.Run("missing_source_fails_closed", testThemeCompileMissingSource)
	})
}

func testThemeCompileValid(t *testing.T) {
	c := NewCommand(NewStaticSource([]TemplateFile{
		{Name: "default/html/vod/index", Content: `{{ theme "logo" }}{{ asset "app.css" }}`},
		{Name: "@shared/twig/rss", Content: `{{ url_vod 1 }}`},
	}))
	if _, err := c.Run(t.Context()); err != nil {
		t.Fatalf("Run(valid) = %v, want nil", err)
	}
}

func testThemeCompileForbiddenConstruct(t *testing.T) {
	c := NewCommand(NewStaticSource([]TemplateFile{
		{Name: "default/bad", Content: `{{ x|sort }}`},
	}))
	_, err := c.Run(t.Context())
	if err == nil {
		t.Fatal("Run(forbidden) = nil, want fail-closed error")
	}
}

func testThemeCompileUnregisteredFunction(t *testing.T) {
	c := NewCommand(NewStaticSource([]TemplateFile{
		{Name: "default/bad", Content: `{{ evil() }}`},
	}))
	_, err := c.Run(t.Context())
	if err == nil {
		t.Fatal("Run(unregistered fn) = nil, want fail-closed error")
	}
}

func testThemeCompileSyntaxError(t *testing.T) {
	c := NewCommand(NewStaticSource([]TemplateFile{
		{Name: "default/bad", Content: `{{ unclosed`},
	}))
	_, err := c.Run(t.Context())
	if err == nil {
		t.Fatal("Run(syntax error) = nil, want fail-closed error")
	}
}

func testThemeCompileMissingSource(t *testing.T) {
	_, err := NewCommand(nil).Run(t.Context())
	if err == nil {
		t.Fatal("Run(nil source) = nil, want fail-closed error")
	}
}
