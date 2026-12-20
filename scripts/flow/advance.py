"""Run only the authorized wave-10 leaves before close9. No snapshot API in this phase."""
from concurrent.futures import ThreadPoolExecutor, wait, FIRST_COMPLETED
import json
import os
from pathlib import Path
import shutil
import sys
import threading
import time

import pool
import run

BASE='09f477b4ddc9c845581a7e3b545d969c6a659de6'
CANDIDATE='2191babab740a0084d7216f870bc3b8c084fcba0'
LEAVES={'T21','T22','T24','T25','T27','T28','T29','T30','T36','T37','T38','T40'}
RESERVED=('server/initialize','server/core','server/integration','server/service/jobs',
          'server/service/live/counter','server/service/vod/counter','server/router','server/api')


def select(jobs,changed):
    chosen={}
    for k,j in jobs.items():
        if j['wave']!=10 or (j['group'] not in 'CDEF' and k not in LEAVES):continue
        run.require(not any(pool.overlaps(j['path'],x) for x in (*RESERVED,*changed)), 'conflict '+k)
        run.require(not any(pool.overlaps(j['path'],x['path']) for x in chosen.values()), 'overlap '+k)
        chosen[k]=j
    run.require(len(chosen)==39 and LEAVES<=chosen.keys(),'unexpected selection')
    return chosen


def dispatch(selected):
    state=run.state
    def launch(k,phase,fn):
        j=selected[k]
        if phase=='dev':j.update(status='developing',base=BASE,attempt=j['attempt']+1)
        else:j.update(status='reviewing',reviews=j['reviews']+1)
        label=f"early-{state['run']}-{phase}-{k}-{j['attempt']}-{j['reviews']}"
        run.checkpoint()
        running[workers.submit(fn,k,j.copy(),label)]=(phase,[k],label)
    running={}
    with ThreadPoolExecutor(53) as workers:
        while True:
            for f in wait(running,timeout=3,return_when=FIRST_COMPLETED).done:
                phase,keys,label=running.pop(f)
                run.finish(phase,keys,label,f)
                j=selected[keys[0]]
                if j['status']=='accepted':j['status']='staged'
                run.checkpoint()
            if (run.out/'pause').exists() or run.d.memory()<6500 or shutil.disk_usage(run.root).free<12*2**30:
                time.sleep(15);continue
            for phase,limit,fn in [('review',14,run.review),('dev',39,run.develop)]:
                eligible={k:j for k,j in selected.items() if not j['needs']}
                while (k:=pool.choose(eligible,phase,limit)) is not None:launch(k,phase,fn)
            if not running:break


def revalidate(key,j,head):
    d=run.d
    run.require(head and j['status']=='staged' and j['base']==BASE,'not staged')
    verdict=(run.out/(j['reviewer']+'.log')).read_bytes().strip().splitlines()
    run.require(verdict and verdict[-1].strip(b'`*')==b'REVIEW_PASS','missing prior review')
    d.git(d.repo,'merge-base','--is-ancestor',BASE,head)
    for label in (j['worker'],j['reviewer']):
        tree=run.root/'worktrees-flow'/label
        run.require(d.clean(tree) and d.git(tree,'rev-parse','HEAD')==j['sha'],'staged tree changed')
    run.require(not d.git(d.repo,'diff','--name-only',BASE,head,'--',j['path']),'changed target')
    label=f"replay-{run.state['run']}-{key}"
    tree=d.tree('flow',label,head)
    d.git(tree,'cherry-pick',j['sha'])
    run.require(d.clean(tree) and not d.git(tree,'diff','--name-only',j['sha'],'HEAD','--',j['path']),'replay drift')
    prefix=f"Replayed {j['sha']} from {j['worker']}.log on {head}. Mandatory fresh review; previous review {j['reviewer']}.log.\n"
    (run.out/(label+'.log')).write_bytes(prefix.encode()+(run.out/(j['worker']+'.log')).read_bytes())
    j.update(early_sha=j['sha'],early_worker=j['worker'],early_review=j['reviewer'],
             worker=label,sha=d.git(tree,'rev-parse','HEAD'),base=head,status='review')


def resume_holds(state):
    # Only the two known pre-signoff holds get a new attempt on the signed baseline.
    jobs=state['jobs']
    if not state['head'] or state.get('early_recovery'):return
    player=jobs['T21']; theme=jobs['T37']
    if player['status']=='hold' and player['note']=='early-12-dev-T21-2-1: RuntimeError index changed':
        player.update(status='queued',note='从已签核基线新树重做；只读参考 worktrees-flow/early-12-dev-T21-2-1 的实现与审核。只保留 v11 契约，不恢复 v10 入口。严禁 git add、暂存、提交。')
    if theme['status']=='hold' and 'early-12-dev-T37-3-1.log' in theme['note']:
        path='server/service/builder/pagebuilder'
        run.require('PB37' not in jobs and not any(pool.overlaps(path,t['path']) for t in jobs.values()),'builder path overlap')
        jobs['PB37']=pool.task('G',path,'D06 T37 前置：参照 v11 PageBuilderHomepageSanitizer、ThemePreset、PageScaffolder、PageBuilderPresetApplier 和早期 T37 日志，补可供 SaveStep 调用的页面树种子、页面清洗与预设应用。按现有模型验证 page/preset/preset_reset/homepage 的正反例，测试非法输入不污染原草稿。禁止动 themedesign 和共享注册。',10,[])
        theme.update(status='queued',needs=['PB37'],early_attempts=theme['attempt'],attempt=0,
                     note='仅在PB37签核整合后重做；只读参考 worktrees-flow/early-12-dev-T37-3-1、early-12-review-T37-1-1.log，补齐缺失的页面/预设处理和五项回归，禁止伪接线。')
    state['early_recovery']=True


def main():
    run.root=Path(sys.argv[1]).resolve()
    run.context()
    mutex=run.acquire(run.out/'run.lock')
    state=run.state=json.loads(run.ledger.read_text())
    jobs=run.jobs=state['jobs']
    pool.recover(state);run.checkpoint()
    if os.environ.get('FLOW_SURFACE') == '1':
        # Feature-surface mode: seed the v11 backlog (pages/commands/tables/
        # components) instead of the legacy service-slice survey. Each surface
        # owns its own worktree (see run.develop), so surfaces never interfere.
        import surface as surface_mod
        items = surface_mod.read_backlog(run.root/'docs/reference/backlog.tsv')
        added = surface_mod.seed_into(state, items, run.root/'docs')
        run.checkpoint()
        print('FLOW_SURFACE: seeded %d backlog jobs (surfaces isolated)' % added, flush=True)
    close=run.old.close
    if not state['head'] and not (close/'approved-head').exists():
        sys.path.insert(0,str(close.parent/'early'))
        import stage_worker as d
        run.d=d
        d.out=run.out
        seed=pool.seed(run.old.plans())['jobs']
        run.require(all(all(jobs[k][a]==t[a] for a in ('path','goal','group','wave')) for k,t in seed.items()),'seed mismatch')
        base=run.root/'worktrees-advance/base'
        run.require(d.clean(base) and d.git(base,'rev-parse','HEAD')==BASE,'dirty preview baseline')
        d.git(base,'merge-base','--is-ancestor',BASE,CANDIDATE)
        selected=select(jobs,d.git(base,'diff','--name-only',BASE,CANDIDATE).splitlines())
        state.update(preview_base=BASE,preview_keys=sorted(selected),tree=str(base))
        if not state.get('volume') and (run.out/'early-install.log').read_text().strip().endswith('PREPARED'):
            state['volume']=(run.out/'early-volume').read_text().strip()
        volume=run.web_prepare()
        d.common+=f''' 第九轮尚未签核，本次仅作者允许的独立开发，不整合。禁止写公共路由、注册、菜单、迁移、锁文件、公共模型和共享组件，不依赖未合入任务或读取其工作树。只按v11，不恢复v10。缺前置明确 NEEDS 任务号或 BLOCKED，禁止假接线。Vue 用 node:22-bookworm --network none 只读 -v {volume}:/deps:ro，复制为容器内 node_modules，禁读 .env，实测 SFC 编译、ESLint 和 *.test.js 交互逻辑，不碰共享请求层。主题按原Twig、页面矩阵核对真实渲染、转义、无JS首屏。接口见 {run.root}/docs/reference/internal-page-contract.md。审核须容器复跑及可逆故障注入。'''
        threading.Thread(target=d.monitor,name='flow-monitor',daemon=True).start()
        run.checkpoint();d.log('STAGING ONLY',BASE,sorted(selected))
        dispatch(selected)
        d.log('STAGING DRAINED; WAIT close9 approval',pool.progress(state)['totals'])
    while not state['head'] and not (close/'approved-head').is_file():time.sleep(20)
    audit=run.out/'early-review.log'
    while not audit.is_file() or not audit.read_text().strip().endswith('\nREVIEW_PASS'):
        time.sleep(20)
    run.takeover()
    resume_holds(state);run.checkpoint()
    if not any(t.name=='flow-monitor' for t in threading.enumerate()):
        threading.Thread(target=run.d.monitor,name='flow-monitor',daemon=True).start()
    run.volume=run.web_prepare()
    run.d.common+=f' Vue断网只读挂载 -v {run.volume}:/deps:ro，容器内复制为 node_modules，实测SFC、ESLint、交互 *.test.js。对 replay 变更必须在新HEAD重新容器测试、故障注入及复核实际调用和兼容性，不能沿用旧结论。'
    run.d.common+=' Go 构建/测试容器统一挂载共享编译缓存 -v cmsgo-gocache:/gocache -e GOCACHE=/gocache（读写），并只读挂载本地模块缓存，GOPROXY=off。'
    if (close/'verify.sh').is_file():run.d.old=close
    for k,j in jobs.items():
        if j['status']=='staged':
            try:revalidate(k,j,state['head'])
            except Exception as exc:j.update(status='hold',note='replay blocked: '+type(exc).__name__)
            run.checkpoint()
    run.d.log('SIGNED HANDOFF',state['head'])
    run.schedule()


if __name__=='__main__':main()
