"""Read-only survey. Output is a proposal, never a command or an approval."""
import concurrent.futures as cf
import json
from pathlib import Path
import subprocess as sp
import sys
import threading

root = Path(sys.argv[1]).resolve()
docs = root/'docs'
out = docs/'reference/logs/continuous/survey'
sha = (out/'base').read_text().strip()
lock = threading.Lock()


def inspect(card):
    tree = root/'worktrees-automation'/('survey-'+card)
    with lock:
        if not tree.exists():
            sp.run(['git','-C',root/'maccmsGolang','worktree','add','-q','--detach',tree,sha],check=True)
    def git(*args):
        return sp.check_output(['git',*args],cwd=tree,text=True).strip()
    def check():
        if git('rev-parse','HEAD') != sha or git('status','--porcelain','-uall'):
            raise RuntimeError(card+' changed')
    check()
    prompt=f'''只读盘点 {card}，Go 基线 {sha}。不开发、不改文件、不联网、不运行应用、不读真实配置、.env、凭据、用户数据，不操作Git状态。只读代码和规格。读 {docs}/AGENTS.md、decisions/confirmed.md、issues.md、对应 reference/domains、raw/trace.tsv、cases.tsv，旧清单 reference/logs/wave9/inventory.json 的 {card}，已计划的 plans/wave10-teams.tsv 和 wave11-teams.tsv。PHP只读 /home/ubuntu/devel/maccms11。按当前代码实际实现/路由/测试对照，不能据生成文件判断验收。盘清该卡所有剩余缺口及证据（含尚无接线、待联调、阻塞和未覆盖 V/G 范围），不可重派112项或已实现项。Q99 只盘全站测试，不重复业务。优先缺口拆为独立可执行最小任务，最多12个；不能独立开发的列入blocked。仅输出一个 JSON 对象，格式 {{"card":"{card}","coverage":"剩余范围与依据、未覆盖编号，不是验收结论","blocked":["阻塞原因、接线/外部/人工前置"],"tasks":[{{"group":"A","path":"server/service/domain/feature","goal":"明确行为与正反验收，范围内可单独完成","evidence":"相对路径:行号及实际缺口","needs":[]}}]}}。组 A 业务/B持久化或API/C后台Vue/D E F default kanju lulu主题/G插件搭建器/H集成测试。单任务仅一个独占目录 server/service/域/子包、server/api/v1/域/子包、server/integration/域/子包、web/src/view/cmsadmin/页面、ssr/internal/render/templates/主题/页面，不动共享路由、注册、锁文件、迁移、依赖，不含命令。needs仅用明确依赖的已排期任务编号，无法判断或缺少其它前置则列blocked。禁计划真实第三方、支付入账、线上或敏感数据操作。'''
    for attempt in (1,2):
        file=out/f'{card}-{attempt}.log'
        if not file.exists():
            print('SURVEY',card,attempt,flush=True)
            with file.open('x') as stream:
                result=sp.run(['timeout','-k','20','1500','pi','--offline','--no-session','--no-extensions','--no-skills','--model','packyapi/deepseek-v4-pro','--tools','read,bash','-p',prompt],cwd=tree,stdout=stream,stderr=sp.STDOUT,stdin=sp.DEVNULL)
            check()
            if result.returncode:continue
        try:
            data=json.loads(file.read_text().strip().removeprefix('```json').removesuffix('```'))
            if data['card']==card and isinstance(data['tasks'],list) and isinstance(data['blocked'],list) and data['coverage']:
                (out/f'{card}.json').write_text(json.dumps(data,ensure_ascii=False,indent=2)+'\n')
                print('PARSED',card,len(data['tasks']),flush=True)
                return True
        except (ValueError,KeyError,TypeError):pass
    return False


with cf.ThreadPoolExecutor(6) as pool:
    cards=['F00',*(f'D{n:02}' for n in range(1,19)),'Q99']
    pending=[c for c,ok in zip(cards,pool.map(inspect,cards)) if not ok]
    print('pending',pending,flush=True)
    sys.exit(bool(pending))
