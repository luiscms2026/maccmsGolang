import io
import json
from types import SimpleNamespace
from unittest import TestCase

from modules import turn
from pilot import ready


class WorkerTest(TestCase):
    def test_no_per_task_or_stale_review(self):
        head = 'a' * 40
        evidence = 'EVIDENCE: docker run ... go test: 12 passed'
        self.assertFalse(ready('HANDOFF\n' + evidence, head))
        report = 'MODULE_READY ' + head
        self.assertFalse(ready(report, head))
        report += '\n' + evidence
        self.assertTrue(ready(report, head))
        self.assertTrue(ready('**## MODULE_READY ' + head + '**\nEVIDENCE: docker run outcome ok', head))
        self.assertTrue(ready('## MODULE_READY ' + head + '\nEVIDENCE（`golang:1.26.12` passed）', head))
        self.assertFalse(ready(report, 'b' * 40))
        self.assertFalse(ready(report + '\nBLOCKED', head))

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
