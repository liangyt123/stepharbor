import multiprocessing
import os
import tempfile
import unittest
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

from stepharbor_cache import Cache, digest, intact, manifest


def _artifact_worker(base, key, output, entered, finished, *, release=None, warm=False):
    cache = Cache(base)

    def create():
        if warm:
            raise AssertionError("expected the already cached artifact")
        output.write_bytes(key.encode())
        if release is not None:
            entered.set()
            if not release.wait(15):
                raise AssertionError("timed out waiting to finish the artifact")

    if release is None:
        entered.set()
    cache.artifact("export", [key], output, create)
    finished.set()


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

    def _check_concurrent_artifacts(self, base, *, shared, warm=False):
        base.mkdir()
        cache = Cache(base)
        path_a = base / "product"
        if shared:
            # Different lexical paths to the same destination.
            (base / "alias").mkdir()
            path_b = base / "alias" / ".." / "product"
        else:
            # The contract allows distinct paths to share a bounded stripe.
            stripe_a = digest(os.path.normcase(str(path_a.resolve())))[:3]
            path_b = next(p for p in (base / f"other-{i}" for i in range(32))
                          if digest(os.path.normcase(str(p.resolve())))[:3] != stripe_a)

        if warm:
            source = base / "warm-b"
            cache.artifact("export", ["B"], source, lambda: source.write_bytes(b"B"))

        ctx = multiprocessing.get_context("spawn")
        written, release, started_b = ctx.Event(), ctx.Event(), ctx.Event()
        finished_a, finished_b = ctx.Event(), ctx.Event()
        workers = (
            ctx.Process(target=_artifact_worker, args=(base, "A", path_a, written, finished_a),
                        kwargs={"release": release}),
            ctx.Process(target=_artifact_worker, args=(base, "B", path_b, started_b, finished_b),
                        kwargs={"warm": warm}),
        )
        try:
            workers[0].start()
            self.assertTrue(written.wait(8), "A did not write to the target")
            workers[1].start()
            self.assertTrue(started_b.wait(8), "B did not reach the artifact call")
            if shared:
                # Give B a chance to complete and overwrite A if unprotected.
                finished_b.wait(0.5)
            else:
                self.assertTrue(finished_b.wait(5), "separate output was blocked by A")
        finally:
            release.set()
            for worker in workers:
                if worker.pid is not None:
                    worker.join(8)
                    if worker.is_alive():
                        worker.terminate()
                        worker.join(5)
        self.assertEqual([worker.exitcode for worker in workers], [0, 0])

        def missing():
            self.fail("expected a cache hit")

        for key in ("A", "B"):
            replay = base / f"replay-{key}"
            cache.artifact("export", [key], replay, missing)
            self.assertEqual(replay.read_bytes(), key.encode())

    def test_artifact_different_keys_share_destination_across_processes(self):
        for warm in (False, True):
            with self.subTest(warm=warm):
                self._check_concurrent_artifacts(
                    self.base / f"shared-{warm}", shared=True, warm=warm)

    def test_artifact_different_destinations_can_proceed_concurrently(self):
        self._check_concurrent_artifacts(self.base / "independent", shared=False)

    def test_artifact_rejects_symlink_destination(self):
        output = self.base / "link"
        target = self.base / "target"
        target.write_bytes(b"untouched")
        try:
            output.symlink_to(target)
        except OSError as exc:
            self.skipTest(f"symlinks unavailable: {exc}")
        with self.assertRaisesRegex(ValueError, "must not be a symlink"):
            self.cache.artifact("export", [], output, lambda: self.fail("unsafe write"))
        self.assertEqual(target.read_bytes(), b"untouched")
