import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch,Mock

import advance
import pool
import run


class Early(unittest.TestCase):
    def test_no_integration_before_signoff(self):
        jobs={k:pool.task('A','server/service/catalog/'+k,'fixture',10,[]) for k in ['T21','T22']}
        jobs['T23']=pool.task('A','server/service/catalog/block','other',10,[])
        state=dict(run=1,jobs=jobs,head='',holds={})
        with tempfile.TemporaryDirectory() as tmp:
            root=Path(tmp)
            d=SimpleNamespace(memory=lambda:16000,log=print)
            with patch.multiple(run,create=True,state=state,jobs=jobs,root=root,out=root,d=d,checkpoint=Mock(),
                                develop=Mock(return_value=('review','abc')),review=Mock(return_value=('accepted','abc')),
                                integrate=Mock(side_effect=AssertionError('unexpected merge'))),patch.object(advance.shutil,'disk_usage',return_value=SimpleNamespace(free=100*2**30)):
                advance.dispatch({k:jobs[k] for k in ['T21','T22']})
                self.assertEqual([x['status'] for x in jobs.values()],['staged','staged','queued'])
                self.assertFalse(pool.ready(jobs,'T21','dev'))
                self.assertEqual(state['head'],'')
                with self.assertRaises(RuntimeError):advance.revalidate('T21',jobs['T21'],'')
                run.integrate.assert_not_called()
                self.assertEqual(run.review.call_count,2)

    def test_reservations(self):
        j=pool.task('A','server/service/jobs/schedule/test','fixture',10,[])
        with self.assertRaisesRegex(RuntimeError,'conflict'):advance.select({'T21':j},[])
        j['path']='server/service/vod/episode'
        with self.assertRaisesRegex(RuntimeError,'conflict'):advance.select({'T21':j},['server/service/vod/episode/foo.go'])

    def test_recovery_is_once_and_waits_for_accepted_dependency(self):
        state=pool.seed({10:[('T21','A','server/service/vod/playerconfig','players'),('T37','G','server/service/builder/themedesign','theme')]})
        jobs=state['jobs']
        jobs['T21'].update(status='hold',attempt=2,note='early-12-dev-T21-2-1: RuntimeError index changed')
        jobs['T37'].update(status='hold',attempt=3,note='early-12-dev-T37-3-1.log')
        advance.resume_holds(state)
        self.assertNotIn('PB37',jobs)
        state['head']='signed';advance.resume_holds(state)
        self.assertEqual(jobs['T21']['attempt'],2)
        self.assertFalse(pool.ready(jobs,'T37','dev'))
        jobs['PB37']['status']='integrated'
        self.assertTrue(pool.ready(jobs,'T37','dev'))
        jobs['T21']['status']='hold';advance.resume_holds(state)
        self.assertEqual(jobs['T21']['status'],'hold')

    def test_replay_must_reenter_review(self):
        with tempfile.TemporaryDirectory() as tmp:
            out=Path(tmp)
            d=Mock()
            d.clean.return_value=True
            d.git.side_effect=[None,'old','old','','','','new']
            job=dict(worker='writer',reviewer='reviewer',status='staged',base=advance.BASE,sha='old',path='web/src/view/foo')
            (out/'writer.log').write_bytes(b'\x8f\nIMPLEMENTED')
            (out/'reviewer.log').write_bytes(b'\xff\nREVIEW_PASS')
            with patch.multiple(run,create=True,state={'run':1},d=d,out=out):
                advance.revalidate('C1',job,'approved')
            self.assertEqual((job['status'],job['sha'],job['base']),('review','new','approved'))
            self.assertEqual(job['early_sha'],'old')
            self.assertTrue((out/'replay-1-C1.log').read_bytes().endswith(b'\x8f\nIMPLEMENTED'))
