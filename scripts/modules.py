"""One persistent pi RPC worker per fixed tree. Only coordinator-authored orders run."""
import fcntl
import json
import os
from pathlib import Path
import subprocess as sp
import sys
import time

BASE = '2ecd873650d2e4d01cdb3038fe7575b949553e99'
REF = '5dea46f1ea4f853dd345f4df6004ff7335fd13e7'
MAX_TASK_ATTEMPTS = 3
THEMES = ('default', 'kanju', 'lulu')
SCOPES = {f'frontend-{t}': (f'ssr/internal/render/templates/{t}/actor/',
                           f'ssr/internal/render/templates/{t}/actor_index/',
                           f'ssr/internal/render/templates/{t}/actor_detail/',
                           f'ssr/internal/render/templates/{t}/art/',
                           f'ssr/internal/render/templates/{t}/art_index/',
                           f'ssr/internal/render/templates/{t}/art_detail/',
                           f'ssr/internal/render/templates/{t}/art_read/',
                           f'ssr/internal/render/templates/{t}/role/',
                           f'ssr/internal/render/templates/{t}/topic/',
                           f'ssr/internal/render/templates/{t}/topic_index/',
                           f'ssr/internal/render/templates/{t}/topic_detail/',
                           f'ssr/internal/render/templates/{t}/website/',
                           f'ssr/internal/render/templates/{t}/website_index/',
                           f'ssr/internal/render/templates/{t}/website_detail/',
                           f'ssr/internal/render/templates/{t}/live/',
                           f'ssr/internal/render/templates/{t}/live_index/',
                           f'ssr/internal/render/templates/{t}/live_detail/',
                           f'ssr/internal/render/templates/{t}/manga/',
                           f'ssr/internal/render/templates/{t}/manga_index/',
                           f'ssr/internal/render/templates/{t}/manga_detail/',
                           f'ssr/internal/render/templates/{t}/manga_read/',
                           f'ssr/internal/render/templates/{t}/plot/',
                           f'ssr/internal/render/templates/{t}/plot_index/',
                           f'ssr/internal/render/templates/{t}/plot_detail/') for t in THEMES}
SCOPES.update({
    'backend': ('server/service/ssr/actorpage/', 'server/service/ssr/pagewire/actor',
                'server/service/ssr/artpage/', 'server/service/ssr/pagewire/art',
                'server/service/ssr/rolepage/', 'server/service/ssr/pagewire/role',
                'server/service/ssr/topicpage/', 'server/service/ssr/pagewire/topic',
                'server/service/ssr/websitepage/', 'server/service/ssr/pagewire/website',
                'server/service/ssr/livepage/', 'server/service/ssr/pagewire/live',
                'server/service/ssr/mangapage/', 'server/service/ssr/pagewire/manga',
                'server/service/ssr/plotpage/', 'server/service/ssr/pagewire/plot'),
    'admin': ('web/src/view/cmsadmin/actors/', 'web/src/view/cmsadmin/arts/', 'web/src/view/cmsadmin/roles/',
              'web/src/view/cmsadmin/topics/', 'web/src/view/cmsadmin/websites/',
              'web/src/view/cmsadmin/live/', 'web/src/view/cmsadmin/live-categories/',
              'web/src/view/cmsadmin/mangas/', 'web/src/view/cmsadmin/plots/',
              'server/api/v1/cmsadmin/actors/', 'server/api/v1/cmsadmin/arts/', 'server/api/v1/cmsadmin/roles/',
              'server/api/v1/cmsadmin/topics/', 'server/api/v1/cmsadmin/websites/', 'server/api/v1/cmsadmin/live/',
              'server/api/v1/cmsadmin/mangas/', 'server/api/v1/cmsadmin/plots/',
              'server/service/catalog/actor/', 'server/service/catalog/art/', 'server/service/catalog/roles/',
              'server/service/catalog/topic/', 'server/service/catalog/topicrecommend/',
              'server/service/catalog/website/', 'server/service/catalog/websiterepeat/',
              'server/service/catalog/links/', 'server/service/catalog/live/',
              'server/service/catalog/manga/', 'server/service/catalog/mangachapter/',
              'server/service/catalog/plot/',
              'server/service/catalog/article/', 'server/service/catalog/content/'),
    'pagebuilder': ('server/service/builder/pagebuilder/',
                    'server/service/builder/page-builder-kit-components-chrome-channel_strip-',
                    'server/service/builder/page-builder-kit-components-chrome-notify_bell-',
                    'server/service/builder/page-builder-kit-components-chrome-site_footer-',
                    'server/service/builder/page-builder-kit-components-chrome-bottom_nav-',
                    'server/service/builder/page-builder-kit-components-chrome-site_nav-',
                    'server/service/builder/page-builder-kit-components-chrome-header_decor-'),
    'integration': ('server/', 'ssr/', 'web/src/'),
})


def git(*args):
    return sp.check_output(['git', *args], text=True).strip()


def turn(proc, prompt, usage):
    proc.stdin.write(json.dumps(dict(type='prompt', id='task', message=prompt)).encode() + b'\n')
    proc.stdin.flush()
    final = None
    for line in proc.stdout:
        event = json.loads(line)
        kind = event['type']
        if kind == 'response' and (not event['success'] or event.get('data', {}).get('disposition') == 'handled'):
            raise RuntimeError(event.get('error', 'prompt not started'))
        if kind == 'message_end' and event['message']['role'] == 'assistant':
            final = event['message']
            print(json.dumps(dict(at=time.time(), model=final.get('model'), stop=final.get('stopReason'),
                                  usage=final.get('usage'))), file=usage, flush=True)
        if kind == 'agent_settled':
            if not final or final.get('stopReason') != 'stop':
                raise RuntimeError((final or {}).get('errorMessage', 'no complete response'))
            return '\n'.join(c['text'] for c in final['content'] if c['type'] == 'text')
    raise RuntimeError('pi exited before agent_settled')


def environment(root):
    docs = root/'docs'
    graph = Path.home()/'.cache/maccmsgo/codegraph'/BASE
    os.environ.update(ROOT=str(root), DOCS=str(docs), V11=str(root.parent/'maccms11'), REF=REF,
                      GRAPH=str(graph), GRAPH_SHA=BASE, CODEGRAPH_NO_DAEMON='1', CODEGRAPH_TELEMETRY='0', DO_NOT_TRACK='1')
    return docs


def record_module_head(role, order, head):
    """Snapshot a completed worker handoff so later work on the branch cannot contaminate staging."""
    token = order.splitlines()[0].split()[0]
    if '-' not in token:
        return
    module = token.split('-', 1)[1]
    if not module:
        return
    path = Path.home()/'.local/state/maccmsgo/module-heads'/f'{module}.json'
    path.parent.mkdir(parents=True, exist_ok=True)
    data = json.loads(path.read_text()) if path.exists() else {}
    data[role] = head
    tmp = path.with_suffix('.tmp')
    tmp.write_text(json.dumps(data, indent=2) + '\n')
    tmp.rename(path)


def run(root, role, *, once=False):
    os.umask(0o077)
    tree = root/'worktrees'/role
    docs = environment(root)
    state = Path.home()/'.local/state/maccmsgo'/role
    sessions = state/'sessions'
    sessions.mkdir(parents=True, exist_ok=True)
    lock = (state/'lock').open('a')
    fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
    os.chdir(tree)
    branch = 'integration/modules' if role == 'integration' else 'develop/'+role
    args = ['pi', '--offline', '--no-extensions', '--no-skills', '--mode', 'rpc', '--model',
            'packyapi/deepseek-v4-pro', '--tools', 'read,bash,edit,write', '--session-dir', str(sessions)]
    if any(sessions.glob('*.jsonl')):
        args.append('--continue')
    if (state/'active').exists():
        raise RuntimeError('interrupted order: inspect branch and active before resuming')
    proc = sp.Popen(args, stdin=sp.PIPE, stdout=sp.PIPE)
    max_attempts = MAX_TASK_ATTEMPTS if not once else 1
    try:
        while proc.poll() is None:
            if not once and not (state/'next').exists() and not (state.parent/'pause').exists():
                qdir = state/'queue'
                qdir.mkdir(exist_ok=True)
                queued = sorted(qdir.glob('*.order'))
                if queued:
                    queued[0].rename(state/'next')
            if not (state/'next').is_file() or (state.parent/'pause').exists():
                time.sleep(3)
                continue
            if git('branch', '--show-current') != branch or git('status', '--porcelain', '-uall'):
                raise RuntimeError('wrong branch or dirty workspace')
            (state/'next').rename(state/'active')
            start = git('rev-parse', 'HEAD')
            sp.run(['git', 'merge-base', '--is-ancestor', BASE, start], check=True)
            order = (state/'active').read_text()
            prompt = '\n'.join([(docs/'reference/prompts/modules.md').read_text(),
                                (docs/'reference/memory/shared/index.md').read_text(),
                                f'{role} {branch} HEAD={start}。可写路径前缀仅 {SCOPES[role]}。', order])
            print('START', start, order.splitlines()[0], flush=True)
            result = None
            for attempt in range(1, max_attempts + 1):
                try:
                    with (state/'usage.jsonl').open('a') as usage:
                        text = turn(proc, prompt, usage)
                    head = git('rev-parse', 'HEAD')
                    result = state/str(time.time_ns())
                    result.with_suffix('.out').write_text(f'{start}..{head}\n{text}\n')
                    sp.run(['git','merge-base','--is-ancestor',start,head], check=True)
                    changed = git('diff','--no-renames','--name-only','-z',start,head).split('\0')
                    if (git('branch','--show-current') != branch or git('status','--porcelain','-uall') or
                            any(p and not p.startswith(SCOPES[role]) for p in changed)):
                        raise RuntimeError('branch, scope or dirty handoff; coordinator must inspect')
                    if not once:
                        record_module_head(role, order, head)
                    (state/'active').rename(result.with_suffix('.order'))
                    print('RETURN', head, result.name, 'not an approval', flush=True)
                    break
                except Exception as exc:
                    fail_base = state/('failed-'+str(time.time_ns()))
                    fail_base.with_suffix('.log').write_text(
                        f'order={order.splitlines()[0]} attempt={attempt}/{max_attempts}\n{exc}\n')
                    print('TASK_FAILED', order.splitlines()[0], attempt, max_attempts, flush=True)
                    if attempt >= max_attempts or proc.poll() is not None:
                        (state/'active').rename(fail_base.with_suffix('.order'))
                        print('TASK_ABANDONED', order.splitlines()[0], flush=True)
                        raise
                    if git('branch', '--show-current') != branch or git('status', '--porcelain', '-uall'):
                        (state/'active').rename(fail_base.with_suffix('.order'))
                        print('TASK_ABANDONED_DIRTY', order.splitlines()[0], flush=True)
                        raise
            if result is None:
                raise RuntimeError('order finished without result')
            if once:
                return result.with_suffix('.out')
        raise RuntimeError('pi exited')
    finally:
        proc.stdin.close()
        proc.wait(timeout=30)


if __name__ == '__main__':
    if len(sys.argv) != 3 or sys.argv[2] not in SCOPES:
        sys.exit('usage: modules.py project-root workspace')
    run(Path(sys.argv[1]).resolve(), sys.argv[2])
