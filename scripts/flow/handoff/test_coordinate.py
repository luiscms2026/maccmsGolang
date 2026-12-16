from concurrent.futures import ThreadPoolExecutor
from unittest import TestCase
from unittest.mock import Mock

import coordinate as c


class TeamChecks(TestCase):
    def test_signed_fixture(self):
        import tempfile
        from pathlib import Path
        d=Mock(); d.git.return_value='a'*40; d.clean.return_value=True
        header='HEAD '+d.git.return_value+'\n'
        ok='All module checks passed. docker/e2e binary requires the separate Compose run.\n'
        warning='mysql: [Warning] Using a password on the command line interface can be insecure.\n'
        with tempfile.TemporaryDirectory() as tmp:
            folder=Path(tmp)
            (folder/'approved-head').write_text(d.git.return_value+'\n')
            (folder/'final-review.log').write_text('REVIEW_PASS\n')
            for prefix in ['',warning*2]:
                (folder/'verify.log').write_text(prefix+header+ok)
                self.assertEqual(c.signed(d,folder,folder),d.git.return_value)
            for bad in ['error\n'+header+ok,warning+'HEAD '+'b'*40+'\n'+ok,header*2+ok,header,header+ok+'FAIL\n']:
                (folder/'verify.log').write_text(bad)
                with self.assertRaises(RuntimeError):c.signed(d,folder,folder)
            (folder/'verify.log').write_text(header+ok)
            (folder/'final-review.log').write_text('HOLD\n')
            with self.assertRaises(RuntimeError):c.signed(d,folder,folder)

    def test_scope(self):
        waves = c.plans()
        self.assertEqual([sum(k.startswith('T') for k, *_ in rows) for rows in waves.values()], [26, 14])
        self.assertEqual(sum(c.caps.values()), 56)

    def test_blocked_group_does_not_cancel_others(self):
        d = Mock()
        d.task.side_effect = lambda stage, folder, key, *a, **kw: None if key=='blocked' else 'sha-'+key
        d.git.return_value = 'ok'
        with ThreadPoolExecutor(2) as pool:
            blocked = pool.submit(c.team,d,'test',None,'base','A',['blocked','one'])
            other = pool.submit(c.team,d,'test',None,'base','D',['two'])
            with self.assertRaisesRegex(RuntimeError,'unresolved'):
                blocked.result()
            self.assertEqual(other.result(),'ok')
        self.assertCountEqual([x.args[-1] for x in d.git.call_args_list if x.args[1]=='merge'], ['sha-one','sha-two'])
