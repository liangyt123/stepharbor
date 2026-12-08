#!/usr/bin/env python3
"""Independent website checks used by the local Self-CI matrix and CI."""
import argparse
import os
import runpy
import subprocess
import threading
from http.server import ThreadingHTTPServer
from urllib.request import urlopen
from html.parser import HTMLParser
from pathlib import Path
from urllib.parse import urlparse

ROOT = Path(__file__).resolve().parents[2]
PROFILES = ("desktop", "mobile390", "mobile320")


def static():
    subprocess.run(["node", "--check", "website/playground.js"], check=True, timeout=30)
    class Page(HTMLParser):
        def __init__(self):
            super().__init__()
            self.ids = set()
            self.links = []
        def handle_starttag(self, tag, attrs):
            attrs = dict(attrs)
            if 'id' in attrs:
                assert attrs['id'] not in self.ids, attrs['id']
                self.ids.add(attrs['id'])
            for attr in ('href', 'src'):
                if attr in attrs:
                    self.links.append(attrs[attr])
    root = Path('website')
    pages = {}
    for file in root.glob('*.html'):
        page = Page()
        page.feed(file.read_text(encoding='utf-8'))
        pages[file.name] = page
    assert {'index.html', 'zh.html', 'docs.html', 'docs-zh.html', 'performance.html', 'performance-zh.html'} <= set(pages)
    prefix = 'https://github.com/liangyt123/stepharbor/blob/main/'
    for name, page in pages.items():
        for link in page.links:
            if link.startswith(prefix):
                assert Path(link[len(prefix):]).is_file(), (name, link)
            elif not urlparse(link).scheme:
                target = urlparse(link)
                dest = target.path or name
                assert (root / dest).is_file(), (name, link)
                if target.fragment:
                    assert target.fragment in pages[dest].ids, (name, link)
    for name in ('index.html', 'zh.html', 'docs.html', 'docs-zh.html'):
        content = (root / name).read_text(encoding='utf-8')
        assert 'preset.Memory()' in content, name
        assert 'Storage: stepharbor.Memory()' not in content, name
        for factory in ('memory.Storage()', 'sqlite.Storage(path)', 'sqljoin.Storage(adapter, prefix)', 'redisqueue.Storage(adapter)'):
            assert factory in content, (name, factory)
        assert 'in-memory SQLite' not in content and '独立的内存 SQLite' not in content, name
    for name in ('docs.html', 'docs-zh.html'):
        content = (root / name).read_text(encoding='utf-8')
        for command in ('stepharbor init', 'stepharbor doctor', 'stepharbor audit'):
            assert command in content, (name, command)
    print(f'{len(pages)} HTML pages, assets and repository links validated.')


def browser(profile):
    # Serve the same preview handler as the developer preview, on a distinct
    # ephemeral loopback port per worker. No generated files or shared ports.
    handler = runpy.run_path(str(ROOT / "scripts/preview-website.py"))["PreviewHandler"]
    with ThreadingHTTPServer(("127.0.0.1", 0), handler) as server:
        url = f"http://127.0.0.1:{server.server_port}"
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            with urlopen(url + "/plugin-catalog.json", timeout=5) as response:
                if response.read() != (ROOT / "plugins/catalog.json").read_bytes():
                    raise RuntimeError("preview catalog differs from authoritative catalog")
            env = dict(os.environ, STEPHARBOR_WEBSITE_URL=url)
            subprocess.run(
                ["node", "tests/website/mobile.cjs", profile],
                env=env, check=True, timeout=145,
            )
        finally:
            server.shutdown()
            thread.join()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("check", choices=("static", *PROFILES))
    args = parser.parse_args()
    os.chdir(ROOT)
    if args.check == "static":
        static()
    else:
        browser(args.check)


if __name__ == "__main__":
    main()
