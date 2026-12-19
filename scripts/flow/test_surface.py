import tempfile
import unittest
from pathlib import Path

import surface


class Surface(unittest.TestCase):
    def sample_tsv(self, lines):
        with tempfile.TemporaryDirectory() as tmp:
            p = Path(tmp) / "backlog.tsv"
            p.write_text("\n".join(lines) + "\n")
            return surface.read_backlog(p)

    def test_read_backlog(self):
        items = self.sample_tsv([
            "PAGE\tdefault\tGET\t/vod\tVod/index\tvod_index",
            "TEMPLATE\tkanju\thtml/vod/index.twig",
            "COMMAND\tbuffer:flush-all\t16",
            "TABLE\topen_app",
            "COMPONENT\tpage-builder-kit/components/carousel/template.twig",
        ])
        self.assertEqual(len(items), 5)
        self.assertEqual(items[0]["kind"], "PAGE")
        self.assertEqual(items[0]["page_type"], "vod_index")
        self.assertEqual(items[1]["path"], "html/vod/index.twig")
        self.assertEqual(items[2]["name"], "buffer:flush-all")
        self.assertEqual(items[3]["name"], "open_app")

    def test_task_for_page(self):
        surface_name, path, goal = surface.task_for(dict(
            kind="PAGE", theme="default", method="GET", route="/vod",
            action="Vod/index", page_type="vod_index"))
        self.assertEqual(surface_name, "page")
        self.assertEqual(path, "ssr/internal/render/templates/default/vod_index")
        self.assertIn("Vod/index", goal)
        self.assertIn("IMPLEMENTED", goal)

    def test_task_for_each_surface(self):
        cases = [
            (dict(kind="COMMAND", name="alert:evaluate", domain="15"), "command"),
            (dict(kind="TABLE", name="open_app"), "table"),
            (dict(kind="COMPONENT", path="components/carousel/template.twig"), "component"),
            (dict(kind="TEMPLATE", theme="lulu", path="html/vod/index.twig"), "page"),
        ]
        for item, want in cases:
            got, _, _ = surface.task_for(item)
            self.assertEqual(got, want)

    def test_group_by_surface(self):
        items = [
            dict(kind="PAGE", theme="default", method="GET", route="/vod", action="Vod/index", page_type="vod_index"),
            dict(kind="COMMAND", name="alert:evaluate", domain="15"),
            dict(kind="TABLE", name="open_app"),
            dict(kind="COMPONENT", path="components/carousel/template.twig"),
        ]
        groups = surface.group_by_surface(items)
        self.assertEqual(len(groups["page"]), 1)
        self.assertEqual(len(groups["command"]), 1)
        self.assertEqual(len(groups["table"]), 1)
        self.assertEqual(len(groups["component"]), 1)

    def test_seed_assigns_surface_and_group(self):
        items = [
            dict(kind="PAGE", theme="default", method="GET", route="/vod", action="Vod/index", page_type="vod_index"),
            dict(kind="PAGE", theme="kanju", method="GET", route="/vod", action="Vod/index", page_type="vod_index"),
            dict(kind="COMMAND", name="alert:evaluate", domain="15"),
            dict(kind="TABLE", name="open_app"),
        ]
        jobs = surface.seed(items)
        self.assertEqual(len(jobs), 4)
        self.assertTrue(all(j["surface"] for j in jobs.values()))
        self.assertTrue(all(j["group"] in "ABCDEFGH" for j in jobs.values()))
        self.assertEqual(surface.surface_worktree("page"), "worktrees-page")
        self.assertEqual(surface.surface_worktree("command"), "worktrees-command")

    def test_seed_into_idempotent(self):
        items = [dict(kind="TABLE", name="open_app")]
        state = {'jobs': {}}
        self.assertEqual(surface.seed_into(state, items), 1)
        self.assertTrue(state.get('surface_mode'))
        # mark the task integrated, then re-seed: must not reset it
        state['jobs']['F00000']['status'] = 'integrated'
        self.assertEqual(surface.seed_into(state, items), 0)
        self.assertEqual(state['jobs']['F00000']['status'], 'integrated')


if __name__ == "__main__":
    unittest.main()
