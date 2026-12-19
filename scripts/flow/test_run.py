import json
from concurrent.futures import Future
from pathlib import Path
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

import run
import pool


class Queue(unittest.TestCase):
    def setUp(self):
        self.state=pool.seed({10:[('A1','A','server/service/vod/a','a'),('B1','B','server/service/vod/b','b')]})
        self.jobs=self.state['jobs']
        stub=SimpleNamespace(log=lambda *args:None)
        self.patch=patch.multiple(run,create=True,state=self.state,jobs=self.jobs,d=stub)
        self.patch.start();self.addCleanup(self.patch.stop)

    def test_no_pass_before_snapshot(self):
        self.jobs['A1'].update(status='reviewing',attempt=1)
        result=Future();result.set_result(('retry','bad-review'))
        run.finish('review',['A1'],'bad-review',result)
        self.assertEqual(self.jobs['A1']['status'],'queued')
        self.jobs['A1'].update(status='reviewing',attempt=2)
        result=Future();result.set_result(('accepted','sha'))
        run.finish('review',['A1'],'good-review',result)
        self.assertEqual(self.jobs['A1']['status'],'accepted')
        self.assertEqual(self.state['head'],'')
        self.jobs['B1'].update(status='checking')
        result=Future();result.set_exception(ValueError('injected'))
        run.finish('snapshot',['A1','B1'],'rejected',result)
        self.assertEqual(self.state['head'],'')
        self.assertTrue(all(j['solo'] for j in self.jobs.values()))
        result=Future();result.set_result(('verified','worktree'))
        run.finish('snapshot',['B1'],'solo',result)
        self.assertEqual(self.state['head'],'verified')
        self.assertEqual(pool.progress(self.state)['integrated_slices'],1)

    def test_exclusive(self):
        with tempfile.TemporaryDirectory() as tmp:
            path=Path(tmp)/'mutex'
            with run.acquire(path):
                with self.assertRaises(BlockingIOError):run.acquire(path)
            with run.acquire(path):pass

    def test_resume_holds_retries_fixable_only(self):
        jobs = self.jobs
        self.jobs['T17'] = pool.task('A', 'server/service/objectstore', 'duplicate-object-store', 10, [])
        jobs['A1'].update(status='hold', note='上次失败 /x/r17-1-review-A1.log，核实原因再返工。')
        jobs['B1'].update(status='hold', note='r17-2-snapshot-B1: RuntimeError final review not passed')
        jobs['T17'].update(status='hold', note='上次失败 /x/r17-3-review-T17.log')
        self.assertEqual(run.resume_holds(self.state), 2)  # A1 re-queued + T17 covered
        self.assertEqual(jobs['A1']['status'], 'queued')
        self.assertEqual(jobs['A1']['attempt'], 0)
        self.assertEqual(jobs['A1']['resumed'], 1)
        self.assertIn('复跑', jobs['A1']['note'])
        self.assertEqual(jobs['B1']['status'], 'hold')   # unwired stays held
        self.assertEqual(jobs['T17']['status'], 'integrated')  # duplicate resolved as covered
        jobs['A1'].update(status='hold')
        self.assertEqual(run.resume_holds(self.state), 0)  # one fresh attempt per task

    def test_recycle_worktrees_removes_only_merged_clean(self):
        from types import SimpleNamespace
        import tempfile
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            flow = root / 'worktrees-flow'; flow.mkdir()
            (flow / 'r1-1-dev-A').mkdir()
            (flow / 'r1-2-review-B').mkdir()
            (flow / 'r1-3-snapshot-C').mkdir()  # snapshot: kept
            (flow / 'r1-4-dev-D').mkdir()       # dirty: kept
            (flow / 'r1-5-dev-E').mkdir()       # unmerged: kept
            state = {'head': 'HEAD', 'tree': str(flow / 'r1-3-snapshot-C')}
            heads = {'r1-1-dev-A': 'cA', 'r1-2-review-B': 'cB', 'r1-4-dev-D': 'cD', 'r1-5-dev-E': 'cE'}
            removed_paths = []
            def fake_git(w, *args):
                if args and args[0] == 'rev-parse':
                    return heads[Path(w).name]
                if args and args[0] == 'merge-base':
                    if args[2] == 'cE':
                        raise RuntimeError('not ancestor')
                    return ''
                if args and args[0] == 'status':
                    return ' M ' if 'D' in Path(w).name else ''
                if args and args[0] == 'worktree':
                    removed_paths.append(args[2])
                return ''
            d = SimpleNamespace(git=fake_git, repo=root / 'repo', log=lambda *a: None)
            with patch.object(run, 'd', d), patch.object(run, 'root', root):
                n = run.recycle_worktrees(state, limit=40)
            self.assertEqual(n, 2)  # dev-A + review-B removed
            self.assertEqual(removed_paths, [str(flow / 'r1-1-dev-A'), str(flow / 'r1-2-review-B')])

    def test_survey_rejects_ambiguous_output(self):
        card=dict(card='D01',coverage='test',blocked=[],tasks=[])
        text='review\n```json\n'+json.dumps(card)+'\n```\n'
        self.assertEqual(pool.survey_output(text,'D01'),card)
        with self.assertRaises(ValueError):pool.survey_output(text+text,'D01')
        with self.assertRaises(ValueError):pool.survey_output(text,'D02')
        with self.assertRaises(ValueError):pool.proposal(dict(group='A',path='server/service/builder/test',goal='ten chars description',needs=[],evidence='a:1'),self.jobs)
