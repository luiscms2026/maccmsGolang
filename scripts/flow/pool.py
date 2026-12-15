"""Persistent single-writer queue. No shell commands or credentials in the state file."""
from collections import Counter
import json
import os
from pathlib import Path
import re

DEV = dict(zip('ABCDEFGH', (12, 8, 12, 5, 5, 5, 5, 4)))
REV = dict(zip('ABCDEFGH', (3, 2, 3, 1, 1, 1, 2, 3)))
NEEDS = {'Q1101':['T22','T27'], 'Q1102':['T25','T26','T27'],
         'Q1103':['T45','T55'], 'Q1104':['T29','T30','T31']}
ACTIVE = {'developing','reviewing','checking'}


def save(file, value):
    tmp = file.with_suffix('.new')
    with tmp.open('w') as f:
        json.dump(value, f, ensure_ascii=False, indent=2)
        f.flush()
        os.fsync(f.fileno())
    os.replace(tmp, file)


def overlaps(a, b):
    return Path(a).is_relative_to(b) or Path(b).is_relative_to(a)


def task(group, path, goal, wave, needs):
    return dict(group=group, path=path, goal=goal, wave=wave, needs=needs,
                status='queued', attempt=0, note='', reviews=0)


def seed(plans):
    jobs = {k:task(g,p,goal,n,NEEDS.get(k,[])) for n,rows in plans.items() for k,g,p,goal in rows}
    if any(dep not in jobs for job in jobs.values() for dep in job['needs']):
        raise ValueError('missing prerequisite')
    return dict(jobs=jobs, head='', snapshots=[], holds={}, surveys={}, run=0)


def survey_output(text, card):
    # Accept one fenced JSON object with narrative, never multiple conflicting plans.
    blocks = re.findall(r'(?ms)^```json\s*\n(.*?)^```\s*$', text)
    data = json.loads(blocks[0] if len(blocks)==1 else text)
    if (not isinstance(data,dict) or data.get('card')!=card or not data.get('coverage')
            or not isinstance(data.get('tasks'),list) or len(data['tasks'])>12
            or not isinstance(data.get('blocked'),list)):
        raise ValueError('invalid card')
    return data


def proposal(raw, jobs):
    g, path, goal, evidence, needs = (raw[k] for k in ('group','path','goal','evidence','needs'))
    prefixes = {'A':'server/service/', 'B':'server/(service|api/v1)/', 'C':'web/src/view/cmsadmin/',
                'G':'server/service/(builder|cmsplugin)/', 'H':'server/integration/'}
    for group, theme in zip('DEF',('default','kanju','lulu')):
        prefixes[group]='ssr/internal/render/templates/'+theme+'/'
    if not re.fullmatch(prefixes[g]+r'[a-zA-Z0-9_-]+(?:/[a-zA-Z0-9_-]+){0,3}',path):
        raise ValueError('path')
    if g in 'AB' and path.startswith(('server/service/builder/','server/service/cmsplugin/')):
        raise ValueError('wrong owner')
    if g in 'AB' and len(path.split('/')) < (5 if path.startswith('server/api/') else 4):
        raise ValueError('shared parent')
    if any(overlaps(path,t['path']) for t in jobs.values()):
        raise ValueError('overlap')
    if not isinstance(needs,list) or any(k not in jobs for k in needs):
        raise ValueError('unknown dependency')
    if not isinstance(evidence,str) or not isinstance(goal,str) or not re.search(r':\d+',evidence) or len(goal)<10 or len(goal+evidence)>1800 or '\x00' in goal+evidence:
        raise ValueError('missing or malformed evidence')
    return task(g,path,goal+'；证据：'+evidence,12,needs)


def recover(state):
    # No branch is reused after an unclean stop. Only immutable reviewed commits survive.
    for job in state['jobs'].values():
        status=job['status']
        if status=='developing':
            job['note']='上次工作中断，保留原树。重新核实范围与基线。'
            job['status']='queued' if job['attempt']<3 else 'hold'
        if status=='reviewing':job['status']='review'
        if status=='checking':job['status']='accepted'
    state['run']+=1


def can_wait(jobs, key, dependency):
    if dependency not in jobs or jobs[dependency]['status']=='integrated':return False
    todo=[dependency]; seen=set()
    while todo:
        k=todo.pop()
        if k==key or (jobs[key]['wave']==10 and jobs[k]['wave']==11):return False
        if k not in seen:
            seen.add(k);todo.extend(jobs[k]['needs'])
    return True


def ready(jobs, key, phase):
    job=jobs[key]
    if phase=='review':return job['status']=='review'
    if job['status']!='queued':return False
    if job['wave']==11 and any(x['wave']==10 and x['status']!='integrated' for x in jobs.values()):return False
    if any(jobs[d]['status']!='integrated' for d in job['needs']):return False
    return not any(x is not job and x['status'] in ACTIVE|{'review','accepted'} and overlaps(job['path'],x['path']) for x in jobs.values())


def choose(jobs, phase, max_slots):
    caps=REV if phase=='review' else DEV
    working='reviewing' if phase=='review' else 'developing'
    busy=Counter(t['group'] for t in jobs.values() if t['status']==working)
    if sum(busy.values())>=max_slots:return None
    candidates=(k for k,t in jobs.items() if ready(jobs,k,phase))
    def rank(k):
        j=jobs[k]; g=j['group']
        return (busy[g]>=caps[g], not j['attempt'], j['wave'], busy[g]/caps[g], k)
    return min(candidates,key=rank,default=None)


def progress(state):
    jobs=state['jobs']
    return dict(head=state['head'], totals=dict(Counter(t['status'] for t in jobs.values())),
                groups={g:dict(Counter(t['status'] for t in jobs.values() if t['group']==g)) for g in DEV},
                snapshots=len(state['snapshots']), cards=len(state['surveys']),
                integrated_slices=sum(t['status']=='integrated' for t in jobs.values()),
                blocked_by_wave10=[k for k,t in jobs.items() if t['wave']==10 and t['status']!='integrated'],
                blocked={k:t['note'] for k,t in jobs.items() if t['status']=='hold'},
                dependencies={k:[d for d in t['needs'] if jobs[d]['status']!='integrated']
                              for k,t in jobs.items() if any(jobs[d]['status']!='integrated' for d in t['needs'])},
                holds=state['holds'])
