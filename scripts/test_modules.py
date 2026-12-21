import io
import json
from types import SimpleNamespace
from unittest import TestCase

from modules import turn


class WorkerTest(TestCase):
    def test_wait_for_settled_and_count_retries(self):
        events = [{'type': 'response', 'success': True}]
        for stop in ['error', 'stop']:
            events.extend([{'type': 'message_end', 'message': {'role': 'assistant', 'stopReason': stop,
                            'content': [{'type': 'text', 'text': stop}], 'usage': {'input': 123}}},
                           {'type': 'agent_end'}])
        usage = io.StringIO()
        def run(records):
            proc = SimpleNamespace(stdin=io.BytesIO(), stdout=map(json.dumps, records))
            return turn(proc, 'task', usage)
        self.assertEqual(run(events + [{'type': 'agent_settled'}]), 'stop')
        self.assertEqual([json.loads(line)['usage']['input'] for line in usage.getvalue().splitlines()], [123,123])
        with self.assertRaises(RuntimeError):
            run(events)
        with self.assertRaises(RuntimeError):
            run(events[:3] + [{'type': 'agent_settled'}])
