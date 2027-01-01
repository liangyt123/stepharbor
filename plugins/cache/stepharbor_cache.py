"""Workspace-local middleware for content-addressed Python nodes."""
from contextlib import closing, contextmanager
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import sqlite3
import tempfile


def checksum(path):
    with Path(path).open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def digest(data):
    return hashlib.sha256(json.dumps(data,sort_keys=True,separators=(",",":"),
                                     allow_nan=False).encode()).hexdigest()



def manifest(root, paths):
    root = Path(root).resolve()
    files = [Path(path).resolve() for path in paths]
    if any(not path.is_relative_to(root) for path in files):
        return {}
    return {str(path.relative_to(root)): checksum(path) for path in files}


def intact(root, pins):
    if not isinstance(pins, dict) or not pins:
        return False
    try:
        return manifest(root, [Path(root) / name for name in pins]) == pins
    except (ValueError, OSError, RuntimeError, TypeError):
        return False


class Cache:
    def __init__(self,workspace,versions=None):
        self.root=workspace/".content"
        self.root.mkdir(mode=0o700,exist_ok=True)
        if self.root.is_symlink() or (os.name!="nt" and self.root.stat().st_mode & 0o077):
            raise ValueError("private cache required")
        self.versions=versions or {}
        self.hits=[]
        with self._db() as db:
            db.execute("create table if not exists jobs(k text primary key, job text not null)")
            db.execute("create table if not exists nodes(k text primary key, kind text, pin text, data blob)")

    @contextmanager
    def _db(self):
        with closing(sqlite3.connect(self.root/"index.sqlite",timeout=30)) as db,db:
            yield db

    def key(self, node, inputs, *, representation=None):
        """Keep unqualified (e.g. claim) identities stable; separate cached output types."""
        if representation not in (None, "value", "artifact"):
            raise ValueError("unknown cache representation")
        domain = 1 if representation is None else [2, representation]
        return digest([domain, node, self.versions.get("epoch"), self.versions.get(node), inputs])

    def lookup(self,key):
        with self._db() as db:
            return db.execute("select pin,data from nodes where k=?",(key,)).fetchone()

    def _put(self,key,node,data):
        raw=json.dumps(data,allow_nan=False).encode()
        with self._db() as db:
            db.execute("insert or replace into nodes values(?,?,?,?)",
                       (key,node,hashlib.sha256(raw).hexdigest(),raw))

    def _get(self,key):
        row=self.lookup(key)
        if row and isinstance(row[1],bytes) and hashlib.sha256(row[1]).hexdigest()==row[0]:
            try:
                return json.loads(row[1])
            except ValueError:
                return None
        return None

    def publish(self,src,pin):
        if not re.fullmatch("[a-f0-9]{64}",pin):
            raise ValueError("invalid content digest")
        dst=self.root/pin
        if dst.is_file() and not dst.is_symlink() and checksum(dst)==pin:
            return dst
        with tempfile.TemporaryDirectory(dir=self.root) as temp:
            tmp=Path(temp)/"blob"
            shutil.copyfile(src,tmp)
            if checksum(tmp)!=pin:
                raise ValueError("input changed while caching")
            os.replace(tmp,dst)
        return dst


    def claim(self, key, reuse, create, *, force=False):
        """Return (identity, reused response or None). Only initialize inside create."""
        query = "select job from jobs where k=?"
        while True:
            with self._db() as db:
                row = db.execute(query, (key,)).fetchone()
            if row and not force:
                result = reuse(row[0])
                if result is not None:
                    return row[0], result
            with self._db() as db:
                db.execute("begin immediate")
                if db.execute(query, (key,)).fetchone() != row:
                    continue
                identity = create()
                db.execute("insert or replace into jobs values(?,?)", (key, identity))
                return identity, None

    @contextmanager
    def _flight(self, key, namespace="lock"):
        # Bounded lock files, released by the OS even on worker exit.
        with (self.root / (namespace + "-" + key[:3])).open("a+b") as stream:
            if os.name == "nt":
                import msvcrt
                import time
                import errno
                stream.seek(0)
                while True:
                    try:
                        msvcrt.locking(stream.fileno(), msvcrt.LK_NBLCK, 1)
                        break
                    except OSError as exc:
                        if exc.errno != errno.EACCES:
                            raise
                        time.sleep(0.05)
            else:
                import fcntl
                fcntl.flock(stream, fcntl.LOCK_EX)
            yield

    def through(self, node, inputs, load, *, validate=lambda value: value, on_hit=None):
        """Cache non-null JSON. Revalidate hits and never publish failed loads."""
        key = self.key(node, inputs, representation="value")
        with self._flight(key):
            data = self._get(key)
            if data is not None:
                try:
                    result = validate(data)
                except (KeyError, ValueError, IndexError, TypeError):
                    pass
                else:
                    if on_hit:
                        on_hit(data)
                    self.hits.append(node)
                    return result
            data = load()
            result = validate(data)
            if data is not None:
                self._put(key, node, data)
            return result

    def artifact(self, node, inputs, path, create):
        path = Path(path)
        key = self.key(node, inputs, representation="artifact")
        destination = os.path.normcase(os.fspath(path.parent.resolve() / path.name))
        # Always acquire the key before the destination, in distinct namespaces.
        # A hit also writes the destination and can otherwise race a cold callback.
        with self._flight(key), self._flight(digest(destination), "output-lock"):
            if path.is_symlink():
                raise ValueError("cache artifact destination must not be a symlink")
            pin = self._get(key)
            if isinstance(pin, str) and re.fullmatch("[a-f0-9]{64}", pin):
                src = self.root / pin
                if src.is_file() and not src.is_symlink():
                    with tempfile.TemporaryDirectory(dir=path.parent) as tmp:
                        copy = Path(tmp) / "product"
                        shutil.copyfile(src, copy)
                        if checksum(copy) == pin:
                            os.replace(copy, path)
                            self.hits.append(node)
                            return
            create()
            pin = checksum(path)
            self.publish(path, pin)
            self._put(key, node, pin)
