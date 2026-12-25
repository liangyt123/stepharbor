import tempfile
import unittest
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

from stepharbor_cache import Cache, intact, manifest


class MiddlewareTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.base = Path(tmp.name)
        self.cache = Cache(self.base)

    def test_single_flight_and_claim(self):
        calls = []

        def run(i):
            cache = Cache(self.base)
            job, _ = cache.claim("batch", lambda old: old, lambda: str(i))
            data = cache.through("measure", [1], lambda: calls.append(i) or i)
            return job, data

        with ThreadPoolExecutor(6) as pool:
            self.assertEqual(len(set(pool.map(run, range(12)))), 1)
        self.assertEqual(len(calls), 1)
        self.assertEqual(self.cache.claim("batch", str, lambda: "new", force=True), ("new", None))

    def test_revalidation(self):
        def positive(value):
            if value <= 0:
                raise ValueError()
            return value

        with self.assertRaises(ValueError):
            self.cache.through("n", [], lambda: -1, validate=positive)
        self.assertEqual(self.cache.through("n", [], lambda: 0), 0)
        self.assertEqual(self.cache.through("n", [], lambda: 1, validate=positive), 1)
        with self.cache._db() as db:
            db.execute("update nodes set data=?", (b"2",))
        self.assertEqual(self.cache.through("n", [], lambda: 3), 3)
        self.assertEqual(Cache(self.base, {"n": 2}).through("n", [], lambda: 4), 4)

    def test_manifest(self):
        product = self.base / "file"
        product.write_bytes(b"abc")
        pins = manifest(self.base, [product])
        self.assertTrue(intact(self.base, pins))
        product.unlink()
        self.assertFalse(intact(self.base, pins))
        self.assertFalse(intact(self.base, {"../escape": "abc"}))

    def test_verified_blob_repair(self):
        dst=self.base/"layer"
        writes=[]
        def render():
            writes.append(1)
            dst.write_bytes(b"fresh")
        self.cache.artifact("layer",[1],dst,render)
        self.cache.artifact("layer",[1],dst,render)
        self.assertEqual(len(writes),1)
        pin=self.cache._get(self.cache.key("layer",[1]))
        (self.cache.root/pin).write_bytes(b"damaged")
        self.cache.artifact("layer",[1],dst,render)
        self.assertEqual(len(writes),2)
        self.assertEqual(dst.read_bytes(),b"fresh")
        self.cache.artifact("layer",[2],dst,render)
        self.assertEqual(len(writes),3)
