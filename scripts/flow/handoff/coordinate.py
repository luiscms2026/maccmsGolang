"""Wave 10/11 handoff. Single coordinator, independent implementation, review and integration trees."""
from pathlib import Path
from concurrent.futures import ThreadPoolExecutor, as_completed
from collections import Counter
import csv
import fcntl
import os
import re
import shutil
import subprocess as sp
import sys
import threading
import time

here = Path(__file__).resolve().parent
logs = here.parent
close = logs/'wave9/closeout'
docs = logs.parents[1]
root = docs.parent
caps = dict(zip('ABCDEFGH', (12,8,12,5,5,5,5,4)))
reviews = dict(zip('ABCDEFGH', (3,2,3,1,1,1,2,3)))


def require(ok, message):
    if not ok:
        raise RuntimeError(message)


def plans():
    waves = {}
    paths, keys = set(), set()
    for n in (10,11):
        with (docs/f'plans/wave{n}-teams.tsv').open() as f:
            rows = list(csv.reader(f,delimiter='\t'))[1:]
        require(Counter(r[1] for r in rows)==caps, 'group quotas')
        for k,g,path,goal in rows:
            require(k not in keys and re.fullmatch('[A-Z][0-9]+',k) and goal, 'invalid task')
            require(re.fullmatch(r'(server/(service|integration|api/v1)|web/src/view/cmsadmin|ssr/internal/render/templates)(/[\w-]+)+',path),path)
            require(not any(Path(path).is_relative_to(a) or Path(a).is_relative_to(path) for a in paths), 'overlap '+path)
            keys.add(k); paths.add(path)
        waves[n]=rows
    require({k for k in keys if k.startswith('T')}=={f'T{i}' for i in range(17,57)},'missing legacy task')
    require(sum(reviews.values())==16,'review limits')
    return waves


def signed(d, folder, tree):
    head=d.git(tree,'rev-parse','HEAD')
    audit=(folder/'final-review.log').read_text(errors='replace').strip().splitlines()
    lines=(folder/'verify.log').read_text().splitlines()
    # Fixture startup can emit this exact MySQL warning before the single HEAD line.
    warning='mysql: [Warning] Using a password on the command line interface can be insecure.'
    while lines and lines[0]==warning:
        lines.pop(0)
    require(d.clean(tree) and (folder/'approved-head').read_text().strip()==head
            and audit and audit[-1].strip('`*')=='REVIEW_PASS'
            and lines and lines[0]=='HEAD '+head and sum(s.startswith('HEAD ') for s in lines)==1
            and lines[-1].startswith('All module checks passed.'), 'approval mismatch '+str(folder))
    return head


def finish_previous(d):
    w=root/'worktrees-close9/integration'
    if (close/'approved-head').exists():
        return signed(d,close,w)
    # Take over only a stopped, known H04 scope failure. Preserve the worker's original checkout.
    oldlog=(close/'scheduler.log').read_text()
    require("HOLD unresolved ['H04']" in oldlog and 'wave10 launched' not in oldlog, 'unrecognised previous stop')
    start=d.git(w,'rev-parse','HEAD')
    require(start=='09f477b4ddc9c845581a7e3b545d969c6a659de6' and d.clean(w),'close9 baseline changed')
    prior=w.parent/'H04'
    require(d.git(prior,'branch','--show-current')=='close9/H04','unexpected H04 tree')
    files=set(d.git(prior,'diff','--name-only',start).splitlines()+d.git(prior,'ls-files','--others','--exclude-standard').splitlines())
    require(files and all(re.fullmatch(r'server/initialize/[\w-]+\.go',f) and (prior/f).is_file() and not (prior/f).is_symlink() for f in files),'unexpected H04 changes')
    key='H04-recovery'
    d.plan[key]=('server/initialize',d.plan['H04'][1]+f' 旧任务日志 {close}/H04-2.log、H04-3.log。首轮在独占新树从 {prior} 逐一复核并延续仅以下文件的改动，勿覆盖返工：{sorted(files)}。补齐原写域外的受控首管初始化前置（独立版本迁移、审计表、用户名唯一、默认建号路径），保留原有业务行为；严禁真实数据、默认密码或销毁数据，冲突只报错。独立MySQL实测空库重放和并发失败回滚。不改生产环境。')
    allowed=('server/initialize','server/source/system/user.go','server/source/system/user_test.go','server/service/schema/adminbootstrap')
    result=d.task('close9',close,key,start,allowed=allowed)
    require(result,'H04 still blocked')
    require(d.clean(w) and d.git(w,'rev-parse','HEAD')==start,'concurrent closeout change')
    d.git(w,'merge','--no-ff','-q','-m','Integrate reviewed H04 recovery',result)
    d.log('integrated H04',result)
    d.verify('close9',close,w,d.base)
    return signed(d,close,w)


def team(d,stage,folder,start,g,rows):
    group=d.tree(stage,'group-'+g,start)
    limit=threading.BoundedSemaphore(reviews[g]);accepted={}
    with ThreadPoolExecutor(caps[g]) as pool:
        jobs={pool.submit(d.task,stage,folder,k,start,review_limit=limit):k for k in rows}
        for job in as_completed(jobs):
            key=jobs[job]
            if job.exception():
                d.log(stage,'blocked',key,type(job.exception()).__name__)
            elif job.result():
                accepted[key]=job.result()
    for k in rows:
        if k not in accepted:continue
        require(d.clean(group),'group dirty '+g)
        d.git(group,'merge','-q','--no-ff','-m',stage+' '+g+' '+k,accepted[k])
    missing=sorted(set(rows)-accepted.keys())
    d.log(stage,'team',g,'integrated',len(accepted),'blocked',missing)
    require(not missing,'unresolved '+str(missing))
    return d.git(group,'rev-parse','HEAD')


def wave(d,n,base,rows):
    stage=f'wave{n}';folder=logs/stage;folder.mkdir(exist_ok=True)
    require(not (root/('worktrees-'+stage)).exists() and not d.git(d.repo,'branch','--list',stage+'/*'),'already dispatched')
    d.out=folder
    d.plan={k:(path,goal) for k,g,path,goal in rows}
    d.common=common+f' 本轮 {stage}，基线 {base}。必须先核实该提交上未实现且前置就绪，重复实现或缺依赖需报明阻塞，不能编造生产接线。不得写入其他组、公共注册、路由、依赖或菜单。前端仅用合成数据和本地测试，Vue 使用 node:22-bookworm --network none，单测须真执行，独立组件不等于整页已上线；三主题核原 Twig 及页面矩阵，镜像 golang:1.26.12 测试 html/template。'
    shutil.copyfile(docs/f'plans/wave{n}-teams.tsv',folder/'tasks.tsv')
    integration=d.tree(stage,'integration',base)
    volume=f'cmsgo-{stage}-{base[:12]}'
    with (folder/'install.log').open('w') as f:
        sp.run(['bash',str(here/'verify-web.sh'),'prepare',volume],cwd=integration,stdout=f,stderr=sp.STDOUT,timeout=600,check=True)
    d.common+=f' Vue依赖已由整合人按锁文件安装。只读挂载 -v {volume}:/deps:ro，临时容器内复制 /deps 为 node_modules；禁联网和读取 .env。新Vue页面需在分配目录含 *.test.js，并验证真实SFC编译与交互逻辑。'
    d.log(stage,'launched',base)
    results={}
    with ThreadPoolExecutor(8) as pool:
        jobs={pool.submit(team,d,stage,folder,base,g,[k for k,a,_,_ in rows if a==g]):g for g in caps}
        for job in as_completed(jobs):
            g=jobs[job]
            if job.exception():d.log(stage,'HOLD team',g,str(job.exception())[:160])
            else:results[g]=job.result()
    require(len(results)==8,'incomplete teams: '+str(sorted(set(caps)-results.keys())))
    for g,h in sorted(results.items()):
        require(d.clean(integration),'dirty integration')
        d.git(integration,'merge','--no-ff','-q','-m',stage+' integrate '+g,h)
    # Validate the frozen frontend alongside the standard five-module gate.
    with (folder/'web.log').open('w') as f:
        sp.run(['bash',str(here/'verify-web.sh'),'verify',volume],cwd=integration,stdout=f,stderr=sp.STDOUT,timeout=900,check=True)
    d.verify(stage,folder,integration,base,scope=f'核对 {folder}/tasks.tsv、8组最终变更、web.log、Go各模块、跨组调用与未覆盖点；检查菜单和页面是否确实可达，不把独立组件当整站通过。')
    sha=signed(d,folder,integration)
    sp.run(['docker','volume','rm',volume],check=True)
    return sha


def start():
    global common
    guard=(here/'teams.lock').open('a');fcntl.flock(guard,fcntl.LOCK_EX|fcntl.LOCK_NB)
    waves=plans()
    print('WAIT close9; quotas verified; no wave10/11 workers launched',flush=True)
    # Existing coordinator holds this lock through the final H04 review and gate.
    with (close/'run.lock').open('a') as prior:
        fcntl.flock(prior,fcntl.LOCK_EX)
    sys.path.insert(0,str(close))
    import dispatch as d
    common=d.common+f' 内部页面遵循 {docs}/reference/internal-page-contract.md。'
    d.common=common
    threading.Thread(target=d.monitor,daemon=True).start()
    require(not (root/'worktrees-wave10').exists(),'legacy wave10 already started')
    approved=finish_previous(d)
    for n,rows in waves.items():
        require(plans()[n]==rows,'plan changed while waiting')
        approved=wave(d,n,approved,rows)
    d.log('wave11 completed',approved)

if __name__=='__main__':
    try:start()
    except Exception as e:
        print('HOLD',str(e)[:200],flush=True);raise
