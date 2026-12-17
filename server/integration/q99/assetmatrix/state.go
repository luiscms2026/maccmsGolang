package assetmatrix

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// serverRoot returns the absolute path of the server module root (the directory
// containing server/go.mod), derived from this file's own location so it also
// works when the module is copied into a container workdir. This file sits at
// <root>/server/integration/q99/assetmatrix/state.go, so the module root is
// four levels up (assetmatrix → q99 → integration → server).
func serverRoot() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return "."
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
}

// worktreeRoot returns the worktree root (one level above server/), used to
// resolve the ssr module at ssr/internal/render/templates.
func worktreeRoot() string {
	return filepath.Dir(serverRoot())
}

// ssrTemplatesRoot returns the absolute path of the three-theme SSR template
// tree under the sibling ssr module.
func ssrTemplatesRoot() string {
	return filepath.Join(worktreeRoot(), "ssr", "internal", "render", "templates")
}

// themes is the fixed three-theme set the checker walks.
var themes = []string{"default", "kanju", "lulu"}

// ExtractServerState builds the real ServerState from the actual SSR template
// tree: for each theme it records, per page-type, whether an .html template
// exists and whether a real Go render entry exists. A render entry is a non-test
// .go file that declares a Render* function AND embeds a template via a
// //go:embed directive — a mere helper .go file in the directory is not a render
// entry. A page-type with .html but no render entry is Uncovered (待联调), never
// Implemented — an .html file alone is not a render entry.
func ExtractServerState() (ServerState, error) {
	st := ServerState{
		RenderEntries: map[string]map[string]bool{},
		HTMLPages:     map[string]map[string]bool{},
	}
	root := ssrTemplatesRoot()
	for _, theme := range themes {
		themeDir := filepath.Join(root, theme)
		st.RenderEntries[theme] = map[string]bool{}
		st.HTMLPages[theme] = map[string]bool{}

		entries, err := os.ReadDir(themeDir)
		if err != nil {
			return st, err
		}
		for _, e := range entries {
			name := e.Name()
			switch {
			case e.IsDir():
				// A page subdirectory such as vod_index/ or type_index/.
				dir := filepath.Join(themeDir, name)
				if hasHTMLFile(dir) {
					st.HTMLPages[theme][name] = true
				}
				if hasRenderEntryDir(dir) {
					st.RenderEntries[theme][name] = true
				}
			case strings.HasSuffix(name, ".html"):
				// A theme-root template such as home.html: page-type is the base
				// name (home), and its render entry is the sibling home.go.
				pageType := strings.TrimSuffix(name, ".html")
				st.HTMLPages[theme][pageType] = true
				if isRenderEntryFile(filepath.Join(themeDir, pageType+".go")) {
					st.RenderEntries[theme][pageType] = true
				}
			}
		}
	}
	return st, nil
}

// hasHTMLFile reports whether the directory contains at least one .html file.
func hasHTMLFile(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".html") {
			return true
		}
	}
	return false
}

// hasRenderEntryDir reports whether the directory contains at least one real
// render entry .go file (non-test, declaring a Render* function + //go:embed).
func hasRenderEntryDir(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.IsDir() || strings.HasSuffix(e.Name(), "_test.go") || !strings.HasSuffix(e.Name(), ".go") {
			continue
		}
		if isRenderEntryFile(filepath.Join(dir, e.Name())) {
			return true
		}
	}
	return false
}

// isRenderEntryFile reports whether a single .go file is a real render entry: it
// declares at least one top-level function whose name starts with "Render" AND
// carries a //go:embed directive. This is verified by parsing the actual source
// (go/ast), so a file that merely sits in the directory but does not render a
// template is never counted as implemented.
func isRenderEntryFile(path string) bool {
	src, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, src, parser.ParseComments)
	if err != nil {
		return false
	}
	hasRender := false
	hasEmbed := false
	for _, decl := range f.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok {
			if strings.HasPrefix(fn.Name.Name, "Render") {
				hasRender = true
			}
		}
	}
	for _, cg := range f.Comments {
		for _, c := range cg.List {
			text := strings.TrimSpace(strings.TrimPrefix(c.Text, "//"))
			if strings.HasPrefix(text, "go:embed") {
				hasEmbed = true
			}
		}
	}
	return hasRender && hasEmbed
}
