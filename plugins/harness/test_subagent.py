import json
from pathlib import Path
import re
import sys
import tempfile
import unittest
from unittest.mock import patch

import stepharbor_subagent as plugin


class Transport(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.base = Path(tmp.name)
        self.child = plugin.OpenCode(sys.executable, self.base)

    def test_events(self):
        for event in ({"part":{"type":"tool","tool":"task"}}, {"toolName":"subagent"}):
            self.assertTrue(plugin._child_event(event))
        for event in ({"type":"text","text":"task"}, {"name":"task"}, {"input":{"tool":"task"}}):
            self.assertFalse(plugin._child_event(event))

    def test_process(self):
        with self.assertRaisesRegex(plugin.DelegationError, "No OpenCode"):
            plugin._run([sys.executable, "-c", "print('{}')"], self.base, 5)
        with self.assertRaisesRegex(plugin.DelegationError, "timed out"):
            plugin._run([sys.executable, "-c", "import time; time.sleep(10)"], self.base, 1)
        with self.assertRaisesRegex(plugin.DelegationError, "exit 3"):
            plugin._run([sys.executable, "-c", "exit(3)"], self.base, 5)

    def test_lifecycle(self):
        tickets = set()
        def simulate(command, directory, timeout, progress):
            self.assertEqual(command[1:4], ["run", "--format", "json"])
            ticket = re.search(r'"ticket":"([a-f0-9]+)"', command[-1])[1]
            tickets.add(ticket)
            (directory/"reply.json").write_text(json.dumps(dict(ticket=ticket, result={"answer":42})))
        with patch.object(plugin, "_run", simulate):
            for _ in range(2):
                self.assertEqual(self.child.run("compute"), {"answer":42})
        self.assertEqual(len(tickets), 2)
        self.assertEqual(list(self.base.iterdir()), [])

    def test_stale(self):
        def old(command, directory, timeout, progress):
            (directory/"reply.json").write_text('{"ticket":"old","result":{}}')
        with patch.object(plugin, "_run", old), self.assertRaisesRegex(plugin.DelegationError, "Unbound"):
            self.child.run("compute")
        self.assertFalse(list(self.base.iterdir()))

    def test_progress_before_exit(self):
        import time
        from concurrent.futures import ThreadPoolExecutor
        folder = self.base / "progress"
        code = """
import pathlib, time
print('{"tool":"subagent","text":"PRIVATE"}', flush=True)
pathlib.Path("reply.json").write_text("PRIVATE")
while not pathlib.Path("release").exists():
    time.sleep(.03)
"""
        with ThreadPoolExecutor(1) as pool, plugin._Progress(folder, 8) as progress:
            path = folder / (progress.id + ".json")
            future = pool.submit(plugin._run, [sys.executable, "-c", code], self.base, 8, progress)
            try:
                deadline = time.monotonic() + 5
                while time.monotonic() < deadline:
                    data = json.loads(path.read_bytes())
                    if data["phase"] == "reply_present_waiting_exit" and data["last_event_age_s"] >= 1:
                        break
                    time.sleep(.04)
                self.assertFalse(future.done())
                self.assertEqual(data["phase"], "reply_present_waiting_exit")
                self.assertTrue(data["child_event_seen"])
                self.assertEqual(data["event_count"], 1)
                self.assertGreaterEqual(data["last_event_age_s"], 1)
                self.assertNotIn("PRIVATE", path.read_text())
            finally:
                (self.base / "release").touch()
            future.result()
        self.assertEqual(json.loads(path.read_bytes())["phase"], "completed")

    def test_distinct_timeouts_and_failures(self):
        folder = self.base / "progress"
        for command in ("import time;time.sleep(5)", "exit(1)"):
            with self.assertRaises(plugin.DelegationError), plugin._Progress(folder, 1) as progress:
                plugin._run([sys.executable, "-c", command], self.base, 1, progress)
        statuses = [json.loads(p.read_bytes())["phase"] for p in folder.glob("*.json")]
        self.assertCountEqual(statuses, ["timed_out", "failed"])

    def test_bad_observer_does_not_mask_result(self):
        path = self.base / "file"
        path.touch()
        with plugin._Progress(path, 2) as progress:
            plugin._run([sys.executable, "-c", """print('{"tool":"subagent"}')"""],
                        self.base, 2, progress)
        self.assertEqual(path.read_bytes(), b"")
