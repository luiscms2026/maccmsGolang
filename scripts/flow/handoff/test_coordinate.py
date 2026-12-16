from concurrent.futures import ThreadPoolExecutor
from unittest import TestCase
from unittest.mock import Mock

import coordinate as c


class TeamChecks(TestCase):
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
