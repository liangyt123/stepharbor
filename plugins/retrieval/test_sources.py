import unittest
from stepharbor_sources import retrieve


class Portfolio(unittest.TestCase):
    def test_rank_exclude_interleave(self):
        log = []
        def secondary():
            return [{"source": "a"}, {"source": "c"}, {"source": "x"}], ["visited"]
        rows = retrieve([lambda: [{"source":"a"}, {"source":"b"}]], [secondary],
                        score=lambda row: row["source"], excluded=["x"], events=log)
        self.assertEqual([x["source"] for x in rows], ["b", "a", "c"])
        self.assertIn(["excluded_source", "x"], log)

    def test_unique_budget(self):
        def fail():
            self.fail("query after target")
        queries = [lambda: [{"source":"a"}]*5, lambda: [{"source":"b"}], fail]
        self.assertEqual(len(list(retrieve(queries, [], target=2, events=[]))), 2)

    def test_missing_identity(self):
        with self.assertRaises(ValueError):
            list(retrieve([lambda: [{"source":""}]], [], events=[]))
