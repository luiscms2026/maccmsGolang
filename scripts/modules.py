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
THEMES = ('default', 'kanju', 'lulu')
SCOPES = {f'frontend-{t}': (f'ssr/internal/render/templates/{t}/actor/',
                           f'ssr/internal/render/templates/{t}/actor_index/',
                           f'ssr/internal/render/templates/{t}/actor_detail/',
                           f'ssr/internal/render/templates/{t}/art/',
                           f'ssr/internal/render/templates/{t}/art_index/',
                           f'ssr/internal/render/templates/{t}/art_detail/',
                           f'ssr/internal/render/templates/{t}/art_read/',
                           f'ssr/internal/render/templates/{t}/role/') for t in THEMES}
SCOPES.update({
    'backend': ('server/service/ssr/actorpage/', 'server/service/ssr/pagewire/actor',
                'server/service/ssr/artpage/', 'server/service/ssr/pagewire/art',
                'server/service/ssr/rolepage/', 'server/service/ssr/pagewire/role'),
    'admin': ('web/src/view/cmsadmin/actors/', 'web/src/view/cmsadmin/arts/', 'web/src/view/cmsadmin/roles/',
              'server/api/v1/cmsadmin/actors/', 'server/api/v1/cmsadmin/arts/', 'server/api/v1/cmsadmin/roles/',
              'server/service/catalog/actor/', 'server/service/catalog/art/', 'server/service/catalog/roles/',
              'server/service/catalog/article/', 'server/service/catalog/content/'),
    'pagebuilder': ('server/service/builder/pagebuilder/',
                    'server/service/builder/page-builder-kit-components-chrome-channel_strip-',
                    'server/service/builder/page-builder-kit-components-chrome-notify_bell-'),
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
    try:
        while proc.poll() is None:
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
            (state/'active').rename(result.with_suffix('.order'))
            print('RETURN', head, result.name, 'not an approval', flush=True)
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
