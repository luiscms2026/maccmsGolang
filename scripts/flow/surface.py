"""Feature-surface-oriented dispatch.

The v11 backlog (docs/reference/backlog.tsv) is grouped by coverage surface and
each surface owns a dedicated worktree, so a theme-page task, a command task, a
table task and a component task never share a workspace and can run in parallel
without interfering. This replaces the old "survey finds service slices" model.
"""
from pathlib import Path
import re

_EVIDENCE = None


def load_evidence(docs_root):
    """Load command/table -> v11 reference (file:line) from the raw TSVs, so task
    specs carry the exact PHP/twig/migration source to mirror."""
    global _EVIDENCE
    if _EVIDENCE is not None:
        return _EVIDENCE
    ev = {'command': {}, 'table': {}}
    p = Path(docs_root) / 'reference' / 'raw' / 'commands.tsv'
    if p.exists():
        for line in p.read_text().splitlines()[1:]:
            parts = line.split('\t')
            if len(parts) >= 3:
                ev['command'][parts[1]] = parts[2]
    p = Path(docs_root) / 'reference' / 'raw' / 'tables.tsv'
    if p.exists():
        for line in p.read_text().splitlines()[1:]:
            parts = line.split('\t')
            if len(parts) >= 2:
                ev['table'][parts[0]] = parts[1]
    _EVIDENCE = ev
    return ev

# surface -> (worktree subdir, priority). Lower priority dispatches first.
SURFACES = [
    ("page", "worktrees-page", 0),
    ("command", "worktrees-command", 1),
    ("table", "worktrees-table", 1),
    ("component", "worktrees-component", 2),
]


def read_backlog(path):
    """Parse backlog.tsv -> list of dicts. Each dict has a 'kind' key plus the
    tab-separated fields that follow it."""
    out = []
    for line in Path(path).read_text().splitlines():
        if not line or line.startswith("#"):
            continue
        fields = line.split("\t")
        kind = fields[0]
        if kind == "PAGE":
            _, theme, method, route, action, page_type = fields
            out.append(dict(kind="PAGE", theme=theme, method=method,
                            route=route, action=action, page_type=page_type))
        elif kind == "TEMPLATE":
            _, theme, tpath = fields
            out.append(dict(kind="TEMPLATE", theme=theme, path=tpath))
        elif kind == "COMPONENT":
            _, cpath = fields
            out.append(dict(kind="COMPONENT", path=cpath))
        elif kind == "COMMAND":
            _, name, domain = fields
            out.append(dict(kind="COMMAND", name=name, domain=domain))
        elif kind == "TABLE":
            _, name = fields
            out.append(dict(kind="TABLE", name=name))
    return out


def slug(s):
    """Sanitize a name/path to a directory-safe, unique slug so each task in a
    surface gets its own write scope (no overlap, surfaces parallelize)."""
    s = re.sub(r'[^a-zA-Z0-9_-]+', '-', s).strip('-')
    return s or 'item'


def task_for(item, ev=None):
    """Map a backlog item to (surface, path, goal). The path is the write scope;
    the goal carries the v11 reference (file:line) from ev when available.
    Returns None when the item cannot be mapped."""
    ev = ev or {}
    kind = item["kind"]
    if kind == "PAGE":
        theme, action, page_type = item["theme"], item["action"], item["page_type"]
        return ("page",
                f"ssr/internal/render/templates/{theme}/{page_type}",
                f"渲染 {theme} 主题 {action} 页（v11 对应 twig，页面矩阵行）为 Go html/template + Alpine.js：无 JS 首屏、标题/描述/canonical 元数据、转义、空态与错误态；反例实测（XSS 转义、缺数据空态）。末行 IMPLEMENTED。")
    if kind == "TEMPLATE":
        theme, tpath = item["theme"], item["path"]
        return ("page",
                f"ssr/internal/render/templates/{theme}/{slug(tpath)}",
                f"实现 {theme} 主题模板 {tpath}（v11 对应 twig），对齐标签/属性/转义。末行 IMPLEMENTED。")
    if kind == "COMMAND":
        name, domain = item["name"], item["domain"]
        ref = ev.get('command', {}).get(name, '')
        refs = f"，v11 参考 {ref}" if ref else ""
        return ("command",
                f"server/service/jobs/{slug(name)}",
                f"实现命令 {name}（域 {domain}{refs}）：真实处理器，fail-closed 不伪报成功；注册进 schedule 由整合人串行接线。末行 IMPLEMENTED。")
    if kind == "TABLE":
        name = item["name"]
        ref = ev.get('table', {}).get(name, '')
        refs = f"（v11 迁移 {ref}）" if ref else "（v11 对应迁移）"
        return ("table",
                f"server/service/schema/{slug(name)}",
                f"建表 {name}{refs}：版本化 DDL，结构对齐 v11；注册进 businessMigrations 由整合人串行接线。末行 IMPLEMENTED。")
    if kind == "COMPONENT":
        cpath = item["path"]
        return ("component",
                f"server/service/builder/{slug(cpath)}",
                f"实现搭建器组件 {cpath}（v11 对应组件）：模板 + props schema，正反例实测。末行 IMPLEMENTED。")
    return None


def group_by_surface(items):
    """Group backlog items by surface, preserving priority order."""
    groups = {s: [] for s, _, _ in SURFACES}
    for item in items:
        mapped = task_for(item)
        if mapped is None:
            continue
        surface, _, _ = mapped
        groups[surface].append((item, mapped))
    return groups


def count(items):
    from collections import Counter
    return Counter(item["kind"] for item in items)


# surface -> group (the pool.DEV/REV concurrency group). Theme pages split by
# theme so each theme keeps its own slots; command/table/component map to the
# Go-business / persistence / builder groups.
_SURFACE_GROUP = {"page": "D", "command": "A", "table": "B", "component": "G"}


def group_for(item):
    """Return the pool group for a backlog item. Theme pages use the theme's
    letter (default=D, kanju=E, lulu=F)."""
    if item["kind"] in ("PAGE", "TEMPLATE"):
        return {"default": "D", "kanju": "E", "lulu": "F"}.get(item["theme"], "D")
    return _SURFACE_GROUP.get(task_for(item)[0] if task_for(item) else "", "A")


def seed(items, docs_root=None):
    """Map backlog items to a jobs dict keyed by a stable surface-scoped id,
    each with a 'surface' field so the dispatcher can pick the worktree."""
    ev = load_evidence(docs_root) if docs_root else {}
    jobs = {}
    for i, item in enumerate(items):
        mapped = task_for(item, ev)
        if mapped is None:
            continue
        surface, path, goal = mapped
        key = "F%04d" % i
        jobs[key] = dict(
            group=group_for(item), path=path, goal=goal, wave=13, needs=[],
            status="queued", attempt=0, note="", reviews=0, surface=surface,
        )
    return jobs


def seed_into(state, items, docs_root=None):
    """Seed the surface backlog into state['jobs'] under the F-prefix keys, and
    mark surface mode so the legacy service-slice survey never runs. Idempotent:
    a second call returns 0 and never resets already-integrated F-tasks."""
    if state.get('surface_mode'):
        return 0
    ev = load_evidence(docs_root) if docs_root else {}
    jobs = state.setdefault('jobs', {})
    added = 0
    for i, item in enumerate(items):
        mapped = task_for(item, ev)
        if mapped is None:
            continue
        surface_name, path, goal = mapped
        key = "F%05d" % i
        jobs[key] = dict(
            group=group_for(item), path=path, goal=goal, wave=13, needs=[],
            status="queued", attempt=0, note="", reviews=0, surface=surface_name,
        )
        added += 1
    state['surveys'] = dict.fromkeys(survey_cards(), 'surface')
    state['surface_mode'] = True
    return added


def survey_cards():
    """The 20 acceptance cards, mirrored from survey.py so surface mode can mark
    them all surveyed without importing the survey module (which loads cards)."""
    return ['F00'] + ['D%02d' % i for i in range(1, 19)] + ['Q99']


def surface_worktree(surface):
    """Return the dedicated worktree subdirectory for a surface."""
    for s, subdir, _ in SURFACES:
        if s == surface:
            return subdir
    return "worktrees-flow"
