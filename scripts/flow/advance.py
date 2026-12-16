"""Run only the authorized wave-10 leaves before close9. No snapshot API in this phase."""
from concurrent.futures import ThreadPoolExecutor, wait, FIRST_COMPLETED
import json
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
    run.require((run.out/(j['reviewer']+'.log')).read_text().strip().splitlines()[-1].strip('`*')=='REVIEW_PASS','missing prior review')
    d.git(d.repo,'merge-base','--is-ancestor',BASE,head)
    for label in (j['worker'],j['reviewer']):
        tree=run.root/'worktrees-flow'/label
        run.require(d.clean(tree) and d.git(tree,'rev-parse','HEAD')==j['sha'],'staged tree changed')
    run.require(not d.git(d.repo,'diff','--name-only',BASE,head,'--',j['path']),'changed target')
    label=f"replay-{run.state['run']}-{key}"
    tree=d.tree('flow',label,head)
    d.git(tree,'cherry-pick',j['sha'])
    run.require(d.clean(tree) and not d.git(tree,'diff','--name-only',j['sha'],'HEAD','--',j['path']),'replay drift')
    (run.out/(label+'.log')).write_text(f"Replayed {j['sha']} from {j['worker']}.log on {head}. Mandatory fresh review; previous review {j['reviewer']}.log.\n"+(run.out/(j['worker']+'.log')).read_text())
    j.update(early_sha=j['sha'],early_worker=j['worker'],early_review=j['reviewer'],
             worker=label,sha=d.git(tree,'rev-parse','HEAD'),base=head,status='review')


def main():
    run.root=Path(sys.argv[1]).resolve()
    run.context()
    mutex=run.acquire(run.out/'run.lock')
    state=run.state=json.loads(run.ledger.read_text())
    jobs=run.jobs=state['jobs']
    pool.recover(state);run.checkpoint()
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
        threading.Thread(target=d.monitor,daemon=True).start()
        run.checkpoint();d.log('STAGING ONLY',BASE,sorted(selected))
        dispatch(selected)
        d.log('STAGING DRAINED; WAIT close9 approval',pool.progress(state)['totals'])
    while not state['head'] and not (close/'approved-head').is_file():time.sleep(20)
    audit=run.out/'early-review.log'
    while not audit.is_file() or not audit.read_text().strip().endswith('\nREVIEW_PASS'):
        time.sleep(20)
    run.takeover()
    run.volume=run.web_prepare()
    run.d.common+=f' Vue断网只读挂载 -v {run.volume}:/deps:ro，容器内复制为 node_modules，实测SFC、ESLint、交互 *.test.js。对 replay 变更必须在新HEAD重新容器测试、故障注入及复核实际调用和兼容性，不能沿用旧结论。'
    if (close/'verify.sh').is_file():run.d.old=close
    for k,j in jobs.items():
        if j['status']=='staged':
            try:revalidate(k,j,state['head'])
            except Exception as exc:j.update(status='hold',note='replay blocked: '+type(exc).__name__)
            run.checkpoint()
    run.d.log('SIGNED HANDOFF',state['head'])
    run.schedule()


if __name__=='__main__':main()
