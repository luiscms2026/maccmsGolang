package cmdtable

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/bufferflush"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/schedule"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/update"
	accesslog "github.com/flipped-aurora/gin-vue-admin/server/service/schema/access_log"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/actor"
	actori18n "github.com/flipped-aurora/gin-vue-admin/server/service/schema/actor_i18n"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/adminbootstrap"
	airesponsefeedback "github.com/flipped-aurora/gin-vue-admin/server/service/schema/ai_response_feedback"
	aithread "github.com/flipped-aurora/gin-vue-admin/server/service/schema/ai_thread"
	alertevent "github.com/flipped-aurora/gin-vue-admin/server/service/schema/alert_event"
	alertrule "github.com/flipped-aurora/gin-vue-admin/server/service/schema/alert_rule"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/annex"
	annextoolexecution "github.com/flipped-aurora/gin-vue-admin/server/service/schema/annex_tool_execution"
	annextooltask "github.com/flipped-aurora/gin-vue-admin/server/service/schema/annex_tool_task"
	annextooltaskrow "github.com/flipped-aurora/gin-vue-admin/server/service/schema/annex_tool_task_row"
	artschema "github.com/flipped-aurora/gin-vue-admin/server/service/schema/art"
	arti18nschema "github.com/flipped-aurora/gin-vue-admin/server/service/schema/art_i18n"
	classschema "github.com/flipped-aurora/gin-vue-admin/server/service/schema/class"
	configschema "github.com/flipped-aurora/gin-vue-admin/server/service/schema/config"
	contentclass "github.com/flipped-aurora/gin-vue-admin/server/service/schema/content_class"
	contentrelation "github.com/flipped-aurora/gin-vue-admin/server/service/schema/content_relation"
	contenttag "github.com/flipped-aurora/gin-vue-admin/server/service/schema/content_tag"
	contentunlock "github.com/flipped-aurora/gin-vue-admin/server/service/schema/content_unlock"
	imagesyncfailure "github.com/flipped-aurora/gin-vue-admin/server/service/schema/image_sync_failure"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/openapp"
	roleschema "github.com/flipped-aurora/gin-vue-admin/server/service/schema/role"
	rolei18n "github.com/flipped-aurora/gin-vue-admin/server/service/schema/role_i18n"
	signschema "github.com/flipped-aurora/gin-vue-admin/server/service/schema/sign"
	tagschema "github.com/flipped-aurora/gin-vue-admin/server/service/schema/tag"
	typeschema "github.com/flipped-aurora/gin-vue-admin/server/service/schema/type"
	typei18n "github.com/flipped-aurora/gin-vue-admin/server/service/schema/type_i18n"
	userschema "github.com/flipped-aurora/gin-vue-admin/server/service/schema/user"
	usergroupschema "github.com/flipped-aurora/gin-vue-admin/server/service/schema/user_group"
	usergroupmapschema "github.com/flipped-aurora/gin-vue-admin/server/service/schema/user_group_map"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
	vodschema "github.com/flipped-aurora/gin-vue-admin/server/service/schema/vod"
	vodi18n "github.com/flipped-aurora/gin-vue-admin/server/service/schema/vod_i18n"
	vodperson "github.com/flipped-aurora/gin-vue-admin/server/service/schema/vod_person"
)

// serverRoot returns the absolute path of the server module root (the directory
// containing server/go.mod), derived from this file's own location so it also
// works when the module is copied into a container workdir. This file sits at
// <root>/server/integration/q99/cmdtable/state.go, so the module root is three
// levels up.
func serverRoot() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return "."
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
}

// worktreeRoot returns the worktree root (one level above server/), used to
// resolve new-N target package paths such as "server/service/catalog/publicapi".
func worktreeRoot() string {
	return filepath.Dir(serverRoot())
}

// ExtractServerState builds the real ServerState from the actual code: the
// schedule registry (registered commands), the schedule_worker.go dispatch
// (implemented commands), the versionledger business migrations (DDL tables)
// and the filesystem (implemented new-N packages).
func ExtractServerState(news []NewItem) (ServerState, error) {
	st := ServerState{
		RegisteredCommands:  map[string]bool{},
		ImplementedCommands: map[string]bool{},
		DDLTables:           map[string]bool{},
		ImplementedNews:     map[string]bool{},
	}

	for _, name := range RegisteredCommandNames() {
		st.RegisteredCommands[name] = true
	}
	impl, err := ImplementedCommandNames()
	if err != nil {
		return st, err
	}
	for _, name := range impl {
		st.ImplementedCommands[name] = true
	}
	for _, name := range DDLTableNames() {
		st.DDLTables[name] = true
	}
	for _, id := range ImplementedNews(news) {
		st.ImplementedNews[id] = true
	}
	return st, nil
}

// RegisteredCommandNames returns the command names (Entry.Command) registered in
// the production schedule registry, in registration order.
func RegisteredCommandNames() []string {
	entries := schedule.DefaultRegistry().All()
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Command)
	}
	return names
}

// ImplementedCommandKeys parses initialize/schedule_worker.go and returns the
// registry keys that scheduleCommandRunner's dispatch switches on — i.e. the
// commands with a real handler. The default branch (everything else, including
// the 12 fail-closed entries) is deliberately ignored: those are not
// "implemented". Parsing the real source keeps this honest instead of
// hard-coding the answer.
func ImplementedCommandKeys() ([]string, error) {
	path := filepath.Join(serverRoot(), "initialize", "schedule_worker.go")
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		return nil, err
	}
	var keys []string
	ast.Inspect(f, func(n ast.Node) bool {
		fn, ok := n.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "scheduleCommandRunner" {
			return true
		}
		ast.Inspect(fn, func(m ast.Node) bool {
			sw, ok := m.(*ast.SwitchStmt)
			if !ok {
				return true
			}
			for _, stmt := range sw.Body.List {
				cc, ok := stmt.(*ast.CaseClause)
				if !ok || cc.List == nil {
					continue // nil List is the default (fail-closed) clause
				}
				for _, e := range cc.List {
					if bl, ok := e.(*ast.BasicLit); ok && bl.Kind == token.STRING {
						if s, err := strconv.Unquote(bl.Value); err == nil {
							keys = append(keys, s)
						}
					}
				}
			}
			return false
		})
		return false
	})
	return keys, nil
}

// ImplementedCommandNames maps the dispatch's implemented keys to their command
// names via the registry.
func ImplementedCommandNames() ([]string, error) {
	keys, err := ImplementedCommandKeys()
	if err != nil {
		return nil, err
	}
	reg := schedule.DefaultRegistry()
	names := make([]string, 0, len(keys))
	for _, k := range keys {
		if e, ok := reg.Get(k); ok {
			names = append(names, e.Command)
		}
	}
	return names, nil
}

// DDLTableNames returns the v11 table names created by the real versioned DDL,
// from the four business migration packages wired into businessMigrations()
// (initialize/schema_migration.go). It scans the actual Up statements, so the
// result reflects the DDL that startup really applies.
func DDLTableNames() []string {
	seen := map[string]bool{}
	var names []string
	for _, m := range businessMigrationPackages() {
		for _, stmt := range m.Up {
			for _, t := range createTableNames(stmt) {
				if !seen[t] {
					seen[t] = true
					names = append(names, t)
				}
			}
		}
	}
	return names
}

// businessMigrationPackages concatenates the seventeen migration slices exactly as
// initialize/schema_migration.go's businessMigrations does (actor → openapp →
// adminbootstrap → alert_event → access_log → schedule → bufferflush → sign →
// update → annex → actor_i18n → annex_tool_* → alert_rule → ai_thread →
// ai_response_feedback).
func businessMigrationPackages() []versionledger.Migration {
	ms := make([]versionledger.Migration, 0, 20)
	ms = append(ms, actor.Migrations()...)
	ms = append(ms, openapp.Migrations()...)
	ms = append(ms, adminbootstrap.Migrations()...)
	ms = append(ms, alertevent.Migrations()...)
	ms = append(ms, accesslog.Migrations()...)
	ms = append(ms, schedule.Migrations()...)
	ms = append(ms, bufferflush.Migrations()...)
	ms = append(ms, signschema.Migrations()...)
	ms = append(ms, update.Migrations()...)
	ms = append(ms, annex.Migrations()...)
	ms = append(ms, actori18n.Migrations()...)
	ms = append(ms, annextooltask.Migrations()...)
	ms = append(ms, annextooltaskrow.Migrations()...)
	ms = append(ms, annextoolexecution.Migrations()...)
	ms = append(ms, classschema.Migrations()...)
	ms = append(ms, configschema.Migrations()...)
	ms = append(ms, contenttag.Migrations()...)
	ms = append(ms, typeschema.Migrations()...)
	ms = append(ms, typei18n.Migrations()...)
	ms = append(ms, tagschema.Migrations()...)
	ms = append(ms, contentclass.Migrations()...)
	ms = append(ms, alertrule.Migrations()...)
	ms = append(ms, aithread.Migrations()...)
	ms = append(ms, airesponsefeedback.Migrations()...)
	ms = append(ms, usergroupschema.Migrations()...)
	ms = append(ms, vodschema.Migrations()...)
	ms = append(ms, vodi18n.Migrations()...)
	ms = append(ms, roleschema.Migrations()...)
	ms = append(ms, rolei18n.Migrations()...)
	ms = append(ms, vodperson.Migrations()...)
	ms = append(ms, userschema.Migrations()...)
	ms = append(ms, usergroupmapschema.Migrations()...)
	ms = append(ms, imagesyncfailure.Migrations()...)
	ms = append(ms, artschema.Migrations()...)
	ms = append(ms, arti18nschema.Migrations()...)
	ms = append(ms, contentrelation.Migrations()...)
	ms = append(ms, contentunlock.Migrations()...)
	return ms
}

// createTableRe matches "CREATE TABLE [IF NOT EXISTS] <name>" and captures the
// table name (optionally back-quoted).
var createTableRe = regexp.MustCompile(`(?i)CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?` + "`?" + `([a-zA-Z0-9_]+)` + "`?")

func createTableNames(stmt string) []string {
	m := createTableRe.FindStringSubmatch(stmt)
	if m == nil {
		return nil
	}
	return []string{m[1]}
}

// ImplementedNews returns the new-N identifiers whose target package directory
// exists under the worktree with at least one non-test Go file. A package that
// is absent (or only has _test.go files) is not implemented.
func ImplementedNews(items []NewItem) []string {
	root := worktreeRoot()
	var impl []string
	for _, n := range items {
		dir := filepath.Join(root, filepath.FromSlash(n.Package))
		if hasGoCode(dir) {
			impl = append(impl, n.ID)
		}
	}
	return impl
}

func hasGoCode(dir string) bool {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
			return true
		}
	}
	return false
}

// AutoMigrateModelPackages parses the GVA AutoMigrate table-creation paths —
// initialize/ensure_tables.go (InitDB flow) and initialize/gorm.go
// (RegisterTables, startup flow) — and returns the set of package identifiers
// used to name the migrated models (e.g. sysModel, system, example, model,
// adapter). They are all GVA infrastructure (server/model/{system,example},
// the announcement plugin model, the casbin adapter), never a v11 business
// model: this is the "server/model 仅 common/example/system" evidence and the
// reason the AutoMigrate paths contribute no table to the 190-item v11
// inventory. The versionledger business migrations are the only table-creation
// path that overlaps the v11 inventory.
func AutoMigrateModelPackages() ([]string, error) {
	files := []string{
		filepath.Join(serverRoot(), "initialize", "ensure_tables.go"),
		filepath.Join(serverRoot(), "initialize", "gorm.go"),
	}
	seen := map[string]bool{}
	var pkgs []string
	for _, path := range files {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return nil, err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			cl, ok := n.(*ast.CompositeLit)
			if !ok {
				return true
			}
			sel, ok := cl.Type.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !ok {
				return true
			}
			if !seen[pkg.Name] {
				seen[pkg.Name] = true
				pkgs = append(pkgs, pkg.Name)
			}
			return true
		})
	}
	sort.Strings(pkgs)
	return pkgs, nil
}
