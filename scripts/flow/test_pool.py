import json
from pathlib import Path
import tempfile
import unittest

import pool


def job(path='server/service/media/episode',g='A',wave=10):
    return pool.task(g,path,'positive and negative examples',wave,[])


class Flow(unittest.TestCase):
    def test_dependency_and_gate(self):
        j={'A1':job(), 'B1':job('server/service/vod/source','B'), 'H1':job('server/integration/vod','H',11)}
        j['B1']['needs']=['A1']
        self.assertFalse(pool.can_wait(j,'A1','B1'))
        self.assertFalse(pool.can_wait(j,'A1','H1'))
        self.assertFalse(pool.can_wait(j,'A1','X'))
        self.assertTrue(pool.can_wait(j,'B1','A1'))
        self.assertEqual(pool.choose(j,'dev',56),'A1')
        j['A1']['status']='accepted'
        self.assertIsNone(pool.choose(j,'dev',56))
        j['A1']['status']='integrated'
        self.assertEqual(pool.choose(j,'dev',56),'B1')
        j['B1']['status']='integrated'
        self.assertEqual(pool.choose(j,'dev',56),'H1')

    def test_refill_caps_and_conflict(self):
        j={'a':job(), 'b':job('server/service/media/episode/item'), 'c':job('web/src/view/cmsadmin/players','C')}
        j['a']['status']='developing'
        self.assertIsNone(pool.choose(j,'dev',1))
        self.assertEqual(pool.choose(j,'dev',2),'c')
        j['a']['status']='review';j['c']['status']='hold'
        self.assertEqual(pool.choose(j,'review',1),'a')
        j['a']['status']='reviewing'
        self.assertIsNone(pool.choose(j,'dev',56))
        j['a']['status']='integrated'
        self.assertEqual(pool.choose(j,'dev',56),'b')

    def test_recover(self):
        state=pool.seed({}); j=state['jobs']
        for s in ('integrated','checking','reviewing','developing','hold'):
            j[s]=job();j[s]['status']=s
        with tempfile.TemporaryDirectory() as tmp:
            path=Path(tmp)/'state.json'; pool.save(path,state)
            recovered=json.loads(path.read_text());pool.recover(recovered)
            self.assertEqual([t['status'] for t in recovered['jobs'].values()],['integrated','accepted','review','queued','hold'])
            self.assertEqual(pool.progress(recovered)['totals']['integrated'],1)

    def test_untrusted_proposals(self):
        raw=dict(group='A',path='server/service/media/episode',goal='test behavior with rollback',needs=[],evidence='service.go:12')
        self.assertEqual(pool.proposal(raw,{})['status'],'queued')
        for patch in [dict(path='server/service/media/episode/private'),dict(path='server/service/../configs'),dict(path='/etc'),dict(group='C'),dict(needs=['bogus']),dict(evidence='none')]:
            with self.assertRaises(ValueError):pool.proposal({**raw,**patch},{'x':job()})

    def test_borrow_without_starvation(self):
        jobs={str(i):job('server/service/media/p'+str(i)) for i in range(15)}
        for i in range(12):jobs[str(i)]['status']='developing'
        jobs['web']=job('web/src/view/cmsadmin/sites','C')
        self.assertEqual(pool.choose(jobs,'dev',56),'web')
        jobs['web']['status']='hold'
        self.assertIn(pool.choose(jobs,'dev',56),['12','13','14'])


if __name__=='__main__':unittest.main()
