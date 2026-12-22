"""Bounded module pilot: complete one module at a time, then independent review."""
import fcntl
import json
import os
from pathlib import Path
import subprocess as sp
import sys
import time

from modules import environment, git, run, turn, SCOPES

START = '0635508b9b55b3bcd8e9b2761e59955f9950b321'
GUARD = '17eddb88204d15afd126770464c743c5ce74a3cc'
STATE = Path.home()/'.local/state/maccmsgo'
MODULES = ['PB01', 'MOD01', 'ART01', 'ROLE01', 'PB02', 'TOPIC01', 'WEBSITE01', 'LIVE01', 'PB03', 'PB04', 'MANGA01', 'PLOT01', 'PB05', 'PB06']
GROUPS = {
    'PB01': ['pagebuilder'],
    'MOD01': ['frontend-default', 'frontend-kanju', 'frontend-lulu', 'admin', 'backend'],
    'ART01': ['frontend-default', 'frontend-kanju', 'frontend-lulu', 'admin', 'backend'],
    'ROLE01': ['frontend-default', 'frontend-kanju', 'frontend-lulu', 'admin', 'backend'],
    'TOPIC01': ['frontend-default', 'frontend-kanju', 'frontend-lulu', 'admin', 'backend'],
    'WEBSITE01': ['frontend-default', 'frontend-kanju', 'frontend-lulu', 'admin', 'backend'],
    'LIVE01': ['frontend-default', 'frontend-kanju', 'frontend-lulu', 'admin', 'backend'],
    'PB02': ['pagebuilder'],
    'PB03': ['pagebuilder'],
    'MANGA01': ['frontend-default', 'frontend-kanju', 'frontend-lulu', 'admin', 'backend'],
    'PLOT01': ['frontend-default', 'frontend-kanju', 'frontend-lulu', 'admin', 'backend'],
    'PB04': ['pagebuilder'],
    'PB05': ['pagebuilder'],
    'PB06': ['pagebuilder'],
}
GOALS = {
    'PB01': '频道导航组件族：真实预设/页面树经运行注册、属性校验、默认值、图标和安全链接到最终 HTML，编辑与发布路径不能丢配置；包含实际 SSR 首屏消费和图标静态资源。仅处理该组件及必要接线。',
    'MOD01': '演员列表/详情三主题与管理：真实路由、站点主题、公开数据、权限/验证墙前置、语言/URL/SEO、关联内容、缓存隔离和失效；管理菜单权限与七操作到 DB。旧内部接口不得回退。未接好任一必需生产依赖绝不标完成。',
    'ART01': '文章/资讯频道三主题与管理：/art、/:lang/art 列表首页，/art/:id、/:lang/art/:id 详情（含密码墙），/art/:id/:page、/:lang/art/:id/:page 分页阅读，三主题完整首屏与 v11 数据/SEO/语言/URL/权限/缓存；后台文章管理完整 CRUD、回收恢复、标签分类 i18n、菜单权限与写后缓存失效。未接好生产链路绝不标完成。',
    'ROLE01': '角色列表/详情三主题与管理：/role、/:lang/role 列表，/role/:id、/:lang/role/:id 详情，三主题完整首屏与 v11 数据/SEO/语言/URL/权限/缓存；后台角色管理完整 CRUD、回收恢复、标签/关联与写后缓存失效。未接好生产链路绝不标完成。',
    'PB02': 'notify_bell 通知铃铛组件族：v11 组件定义、fixture、模板、图标、属性与默认值、运行注册表/渲染、发布/页面树与 SSR 首屏消费；仅处理该组件及必要接线。',
    'TOPIC01': '专题频道三主题与管理：/topic、/:lang/topic 列表，/topic/:id、/:lang/topic/:id 详情；三主题首屏与 SEO/语言/URL/权限/缓存；后台专题管理完整 CRUD/回收恢复/关联写入与写后失效。未接好生产链路绝不标完成。',
    'WEBSITE01': '网址导航三主题与管理：/website、/:lang/website 列表，/website/:id、/:lang/website/:id 详情；三主题首屏与 SEO/语言/URL/权限/缓存；后台网址管理完整 CRUD/回收恢复/关联写入与写后失效。未接好生产链路绝不标完成。',
    'LIVE01': '直播频道三主题与管理：/live、/:lang/live 列表，/live/:id、/:lang/live/:id 详情；三主题首屏与 SEO/语言/URL/权限/缓存；后台直播与直播分类管理完整 CRUD/回收恢复/关联写入与写后失效。未接好生产链路绝不标完成。',
    'PB03': 'site_footer 站点页脚组件族：v11 定义、fixture、模板、属性/默认值、运行注册/渲染、发布与 SSR 首屏消费。仅处理该组件及必要接线。',
    'PB04': 'bottom_nav 底部导航组件族：v11 定义、fixture、模板、属性/默认值、运行注册/渲染、发布与 SSR 首屏消费。仅处理该组件及必要接线。',
    'MANGA01': '漫画频道三主题与管理：/manga、/:lang/manga 列表，/manga/:id、/:lang/manga/:id 详情和 /manga/:id/:sid/:nid 章节阅读；三主题首屏与 SEO/语言/URL/权限/缓存；后台漫画/章节管理完整 CRUD/回收恢复/写后失效。未接好生产链路绝不标完成。',
    'PLOT01': '剧情频道三主题与管理：/plot、/:lang/plot 列表与 /plot/:id、/:lang/plot/:id 详情等 v11 路由；三主题首屏与 SEO/语言/URL/权限/缓存；后台剧情管理完整 CRUD/回收恢复/写后失效。未接好生产链路绝不标完成。',
    'PB05': 'site_nav 站点导航组件族：v11 定义、fixture、模板、属性/默认值、运行注册/渲染、发布与 SSR 首屏消费。仅处理该组件及必要接线。',
    'PB06': 'header_decor 头部装饰组件族：v11 定义、fixture、模板、属性/默认值、运行注册/渲染、发布与 SSR 首屏消费。仅处理该组件及必要接线。',
}


def save_state(state):
    (STATE/'pilot-state.json').write_text(json.dumps(state, ensure_ascii=False, indent=2))


def load_state():
    return json.loads((STATE/'pilot-state.json').read_text())


def worker_idle(role):
    d = STATE/role
    if (d/'active').exists() or (d/'next').exists():
        return False
    tree = Path.cwd().parent/role
    changed = sp.check_output(['git', 'status', '--porcelain', '-uall'], cwd=tree, text=True).strip()
    return not changed


def is_ancestor(ancestor, descendant):
    return sp.run(['git', 'merge-base', '--is-ancestor', ancestor, descendant]).returncode == 0


def check_tree(expected):
    if (git('branch', '--show-current') != 'integration/modules' or git('rev-parse', 'HEAD') != expected or
            git('status', '--porcelain', '-uall')):
        raise RuntimeError('integration tree changed')


def marker_lines(report):
    out = []
    for raw in report.splitlines():
        line = raw.strip().strip('*_` ')
        while line.startswith('#'):
            line = line[1:].strip()
        out.append(line.strip().strip('*_` '))
    return out


def ready(report, head):
    lines = marker_lines(report)
    return ('MODULE_READY '+head in lines and
            not any(line == 'BLOCKED' or line.startswith('BLOCKED:') for line in lines) and
            any(line.startswith(('EVIDENCE:', 'EVIDENCE（', 'EVIDENCE(')) and len(line) > 20 for line in lines))


def stage_module(module, state):
    """Merge recorded or idle, clean worker heads once the whole module group has handed off."""
    info = state['modules'][module]
    if info.get('staged'):
        return True
    recorded_path = STATE/'module-heads'/f'{module}.json'
    recorded = json.loads(recorded_path.read_text()) if recorded_path.exists() else {}
    heads = {}
    for role in GROUPS[module]:
        if role in recorded:
            head = recorded[role]
        else:
            if not worker_idle(role):
                return False
            head = git('rev-parse', 'refs/heads/develop/'+role)
        if is_ancestor(head, 'HEAD'):
            continue
        if not is_ancestor(head, 'refs/heads/develop/'+role):
            raise RuntimeError(f'{role}: recorded handoff not on branch')
        mb = git('merge-base', 'HEAD', head)
        paths = [p for p in git('diff', '--name-only', '--no-renames', '-z', mb, head).split('\0') if p]
        if not all(p.startswith(SCOPES[role]) for p in paths):
            raise RuntimeError(f'{role}: scope drift in staged handoff')
        heads[head] = role
    if not heads:
        return False
    info['base'] = git('rev-parse', 'HEAD')
    for head, role in heads.items():
        print('STAGE', module, role, head, flush=True)
        sp.run(['git', 'merge', '--no-ff', '--no-edit', '-m',
                f'stage {module} {role} for wiring (unreviewed)', head], check=True)
    info['staged'] = True
    save_state(state)
    return True


def module_reports(module):
    found = []
    for role in GROUPS[module]:
        d = STATE/role
        for order in sorted(d.glob('*.order')):
            if order.read_text().splitlines()[0].startswith(f'20261221-{module}'):
                report = order.with_suffix('.out')
                if report.exists():
                    found.append(role+'\n'+report.read_text()[:3500])
    return '\n'.join(found)


def review(module, base, head, docs, folder, attempt):
    check_tree(head)
    prompt = (docs/'reference/memory/shared/index.md').read_text()+f'''
独立终审 {module}，最终候选 {head}、对比 {base}。只读，严禁改动、提交、推送、访问外网、真实数据、凭据或其他会话。先核实 HEAD，读 $DOCS/AGENTS.md 和开发规范、相关域、v11 原证、完整模块与实际调用链，不采信开发者结论。目标：{GOALS[module]}
按项目 PR 模板逐项检查，必须在无外网的隔离容器内亲自复跑真实用例、至少一次仅在容器临时副本实施可逆故障注入并证明能检出，记录命令、退出码、用例数、复原和最终 SHA；需要 MySQL/Valkey 的用例必须使用隔离合成实例实跑，不得把 skip 当通过。源码只读挂载，合成数据，只用已有镜像。容器范例见 $DOCS/reference/prompts/modules.md 的容器段，其开发指令不适用于审核。输出 P0/P1/P2 与文件:行号，任何缺证、漏接、必需用例未跑须阻塞。不得自行启动其他 Agent。只在无未解决 P0/P1 且复跑和注入全部完成时单独一行输出 REVIEW_CLEAR {head}，否则单独一行输出 BLOCKED。'''
    proc = sp.Popen(['pi','--offline','--no-extensions','--no-skills','--no-session','--mode','rpc',
                     '--model','packyapi/deepseek-flash','--tools','read,bash'],stdin=sp.PIPE,stdout=sp.PIPE)
    try:
        usage_path = folder/f'review-{attempt}-usage.jsonl'
        with usage_path.open('x') as usage:
            text = turn(proc, prompt, usage)
        check_tree(head)
        path = folder/f'review-{attempt}.txt'
        path.write_text(text)
        lines = marker_lines(text)
        return ('REVIEW_CLEAR '+head in lines and
                not any(line == 'BLOCKED' or line.startswith('BLOCKED:') for line in lines)), path
    finally:
        proc.stdin.close()
        proc.wait(timeout=30)


def pilot(root):
    os.umask(0o077)
    docs = environment(root)
    os.chdir(root/'worktrees/integration')
    lock = (STATE/'pilot.lock').open('a')
    fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
    logs = docs/'reference/logs/modules'
    d = STATE/'integration'
    d.mkdir(exist_ok=True)
    state = load_state()
    for module in MODULES:
        info = state['modules'].setdefault(module, {'status': 'pending'})
        if 'max_attempts' not in info:
            info['max_attempts'] = 3 if info.get('attempts', 0) < 3 else info.get('attempts', 0) + 3
            save_state(state)
        if info['status'] == 'accepted':
            continue
        folder = logs/('20261221-'+module)
        folder.mkdir(exist_ok=True)
        if info['status'] == 'pending':
            while (STATE/'pause').exists() or not stage_module(module, state):
                time.sleep(10)
            info['status'] = 'wiring'
            info['attempts'] = 0
            info.pop('last_report', None)
            save_state(state)
        base = info['base']
        guard = logs/'guard-r59/result'
        if guard.exists() and (guard.read_text().strip() != 'Go=0' or
                               f'HEAD {GUARD}' not in (guard.parent/'go.log').read_text().splitlines()):
            raise RuntimeError('baseline verification failed')
        while True:
            if (STATE/'pause').exists():
                time.sleep(10)
                continue
            current = git('rev-parse', 'HEAD')
            check_tree(current)
            prev_head = info.get('last_head')
            prev_report = Path(info['last_report']).read_text() if info.get('last_report') else ''
            prev_review = Path(info['last_review']).read_text() if info.get('last_review') else ''
            reuse = (not prev_review and prev_report and current == prev_head and
                     ready(prev_report, current))
            if reuse:
                report, expected, report_path = prev_report, current, Path(info['last_report'])
                print('REUSE_READY_HANDOFF', module, expected, flush=True)
            else:
                attempt = info.get('attempts', 0) + 1
                if attempt > info.get('max_attempts', 3):
                    print('ESCALATE', module, 'too many integration/review attempts', flush=True)
                    return 1
                if prev_review:
                    context = f'''独立审核发现未解决问题，请在同一模块内修复全部 P0/P1，重新容器验证并提交，重新输出 READY；不要辩解或跳过。审核报告：\n{prev_review[:8000]}\n你上一轮集成交接：\n{prev_report[:3500]}'''
                elif prev_report:
                    context = f'''你上一轮没有达到 MODULE_READY。请在同一模块内继续补齐所有缺口；你是 W07 唯一整合人，明确拥有公共迁移装配、菜单/权限目录/种子、公共路由、搜索与缓存等生产装配权限，允许新增缺失的版本化迁移包（不改旧迁移号）、补齐管理员菜单和 Casbin 权限点、接入已有生产服务；不要以“跨域”为由停下。遇到缺表先查 v11 DDL 并补迁移与测试，同时同步 F00/H04/Q99/账本断言；搜索同步按既有配置使用真实 meilisync/meilihttp 客户端，未启用时明确不请求，禁止假成功。只有完整模块可用并通过真实依赖容器验证后才输出 READY。上一轮交接：\n{prev_report[:8000]}'''
                else:
                    context = f'''你是 W07 唯一整合人，当前是未验收候选。以下是各负责人交接，仅为线索。目标：{GOALS[module]}
只写本模块必要的生产接线和复用已有实现；不放松测试、不改旧台账/迁移号/锁文件/无关模块。不要中途停下；把整个模块完成到真实可运行。只有整模块可用且隔离容器验证通过，另起两行输出 `MODULE_READY <当前完整SHA>` 和 `EVIDENCE: <可复跑命令和结果>`；否则只输出完整缺口说明且不要写 MODULE_READY。
{module_reports(module)}'''
                order = f'20261221-{module} / integration\n{context}\n'
                if (d/'active').exists() or (d/'next').exists():
                    raise RuntimeError('integration already assigned')
                (d/'next').write_text(order)
                print('START_INTEGRATION', module, attempt, current[:8], flush=True)
                report = run(root, 'integration', once=True).read_text()
                report_path = folder/f'handoff-{attempt}.txt'
                report_path.write_text(report)
                expected = git('rev-parse', 'HEAD')
                check_tree(expected)
                info['attempts'] = attempt
                info['last_report'] = str(report_path)
                info['last_head'] = expected
                info.pop('last_review', None)
                save_state(state)
            if ready(report, expected):
                sp.run(['git', 'diff', '--check', base, expected], check=True)
                review_seq = info.get('review_seq', 0) + 1
                print('REVIEW_START', module, expected, flush=True)
                clear, review_path = review(module, base, expected, docs, folder, review_seq)
                info['review_seq'] = review_seq
                info['last_review'] = str(review_path)
                save_state(state)
                if clear:
                    (folder/'accepted.txt').write_text(expected+'\n'+str(review_path)+'\n')
                    info['status'] = 'accepted'
                    info['accepted'] = expected
                    save_state(state)
                    print('MODULE_ACCEPTED', module, expected, flush=True)
                    break
                print('REVIEW_BLOCKED', module, expected, str(review_path), flush=True)
            else:
                print('NEEDS_WORK', module, expected, flush=True)
                if not reuse and prev_head == expected and prev_report:
                    print('ESCALATE', module, 'no new integration commit; inspect', report_path, flush=True)
                    return 1
    print('PILOT_COMPLETE', flush=True)
    return 0


if __name__ == '__main__':
    sys.exit(pilot(Path(sys.argv[1]).resolve()))
