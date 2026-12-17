package routediff

import (
	"bufio"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// Entry is one expected route parsed from the v11 route inventory
// (docs/reference/raw/routes.tsv). Columns are tab-separated:
//
//	域  应用  方法  路径  表面处理器  显式权限  局部中间件  路由证据  实现线索  判定
type Entry struct {
	Domain      string // 域 (01–18)
	App         string // 应用 (admin/api/web/openapi/kanjutheme/lulutheme)
	Method      string // 方法 (GET/POST/PUT/DELETE/PATCH/ANY/RULE)
	Path        string // 路径 (e.g. /admin/admins/:id)
	Handler     string // 表面处理器 (e.g. Admin/index)
	Permission  string // 显式权限 (e.g. admin.read)
	Middleware  string // 局部中间件 (e.g. AdminAuth,AdminPermission)
	Evidence    string // 路由证据 (e.g. app/admin/route/route.php:12)
	Clue        string // 实现线索 (e.g. app/admin/controller/Admin.php:29)
	Disposition string // 判定 (核对 / 排除旧入口 / 仅支付边界)
}

// Registered is one actually-registered Go route (a gin RouteInfo), reduced to
// the two dimensions the diff compares: method and path.
type Registered struct {
	Method string
	Path   string
}

// RouteKey returns the canonical "METHOD /path" key used to identify a route
// across the expected set, the actual registration and the negative-example
// set. The method is upper-cased and the path is normalized, so "get",
// "/x/" and "/x//y" collapse to their canonical form, and a ThinkPHP greedy
// parameter "<relpath>" maps to the gin catch-all "*relpath".
func RouteKey(method, path string) string {
	return normalizeMethod(method) + " " + normalizePath(path)
}

// ParseRoutesTSV parses the routes.tsv inventory. The first non-empty line is
// the header (its first column is "域") and is skipped; every following line
// must carry at least the four mandatory columns (域/应用/方法/路径). The
// remaining columns are optional and preserved verbatim when present.
func ParseRoutesTSV(r io.Reader) ([]Entry, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	var out []Entry
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := sc.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}
		cols := strings.Split(line, "\t")
		if len(cols) == 0 {
			continue
		}
		// Skip the header row (first column is the literal "域").
		if cols[0] == "域" {
			continue
		}
		if len(cols) < 4 {
			return nil, fmt.Errorf("routediff: routes.tsv line %d: want >=4 columns (域/应用/方法/路径), got %d", lineNo, len(cols))
		}
		e := Entry{
			Domain: cols[0],
			App:    cols[1],
			Method: cols[2],
			Path:   cols[3],
		}
		if len(cols) > 4 {
			e.Handler = cols[4]
		}
		if len(cols) > 5 {
			e.Permission = cols[5]
		}
		if len(cols) > 6 {
			e.Middleware = cols[6]
		}
		if len(cols) > 7 {
			e.Evidence = cols[7]
		}
		if len(cols) > 8 {
			e.Clue = cols[8]
		}
		if len(cols) > 9 {
			e.Disposition = cols[9]
		}
		out = append(out, e)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("routediff: reading routes.tsv: %w", err)
	}
	return out, nil
}

// normalizeMethod upper-cases and trims a method token.
func normalizeMethod(m string) string {
	return strings.ToUpper(strings.TrimSpace(m))
}

// greedyParamRe matches a ThinkPHP greedy parameter "<name>" (a regex-constrained
// capture that may contain "/"), which the Go registration expresses as the gin
// catch-all "*name". The route inventory uses this for the template-file
// online-edit endpoints ("<relpath>"): /admin/templates/:dir/files/<relpath> and
// /td-pkg-asset/:dir/<relpath>, while the gin registration uses "*relpath".
var greedyParamRe = regexp.MustCompile(`<([a-zA-Z_][a-zA-Z0-9_]*)>`)

// normalizePath canonicalizes a route path: it collapses duplicate slashes and
// trims a trailing slash from any non-root path, so "/admin/admins/" and
// "//admin/admins" both compare equal to "/admin/admins". The root "/" is
// preserved. A ThinkPHP greedy parameter "<name>" is mapped to the gin
// catch-all "*name", so the inventory's "<relpath>" matches the actual
// "templates/:dir/files/*relpath" registration instead of being misreported as
// missing+extra.
func normalizePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return "/"
	}
	for strings.Contains(p, "//") {
		p = strings.ReplaceAll(p, "//", "/")
	}
	for len(p) > 1 && strings.HasSuffix(p, "/") {
		p = strings.TrimSuffix(p, "/")
	}
	return greedyParamRe.ReplaceAllString(p, "*$1")
}

// isAnyMethod reports whether a method token matches every HTTP method. Both
// ANY (ThinkPHP Route::any()) and RULE (ThinkPHP Route::rule()'s default '*',
// e.g. the /api/update/wake trigger that accepts all methods and 405s non-POST
// in its handler) are method-agnostic for the diff: such a route is mounted if
// its path has any registered method, and no actually-registered method on that
// path is "extra".
func isAnyMethod(m string) bool {
	mm := normalizeMethod(m)
	return mm == "ANY" || mm == "RULE"
}
