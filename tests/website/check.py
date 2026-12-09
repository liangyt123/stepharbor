#!/usr/bin/env python3
"""Independent website checks used by the local Self-CI matrix and CI."""
import argparse
import html
import json
import os
import runpy
import subprocess
import threading
from http.server import ThreadingHTTPServer
from urllib.request import urlopen
from urllib.error import HTTPError
from html.parser import HTMLParser
from pathlib import Path
from urllib.parse import urlparse

ROOT = Path(__file__).resolve().parents[2]
PROFILES = ("desktop", "mobile390", "mobile320")
BUILDER = runpy.run_path(str(ROOT / "scripts/build-website.py"))
render_site = BUILDER["render_site"]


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
    files = render_site(ROOT)
    assert files == render_site(ROOT), 'website generation is not reproducible'
    assert files['plugin-catalog.json'] == (ROOT / 'plugins/catalog.json').read_bytes()
    assert files['core-capabilities.json'] == (ROOT / 'src/capabilities.json').read_bytes()
    pages = {}
    for name, data in files.items():
        if not name.endswith('.html'):
            continue
        page = Page()
        page.feed(data.decode('utf-8'))
        pages[name] = page
    assert {'index.html', 'zh.html', 'docs.html', 'docs-zh.html', 'performance.html', 'performance-zh.html'} <= set(pages)
    prefix = 'https://github.com/liangyt123/stepharbor/blob/main/'
    for name, page in pages.items():
        for link in page.links:
            if link.startswith(prefix):
                assert Path(link[len(prefix):]).is_file(), (name, link)
            elif not urlparse(link).scheme:
                target = urlparse(link)
                dest = target.path or name
                assert dest in files, (name, link)
                if target.fragment:
                    assert target.fragment in pages[dest].ids, (name, link)
    for name in ('index.html', 'zh.html', 'docs.html', 'docs-zh.html'):
        content = files[name].decode('utf-8')
        assert 'preset.Memory()' in content, name
        assert 'Storage: stepharbor.Memory()' not in content, name
        for factory in ('memory.Storage()', 'sqlite.Storage(path)', 'sqljoin.Storage(adapter, prefix)', 'redisqueue.Storage(adapter)'):
            assert factory in content, (name, factory)
        assert 'in-memory SQLite' not in content and '独立的内存 SQLite' not in content, name
    for name in ('docs.html', 'docs-zh.html'):
        content = files[name].decode('utf-8')
        for command in ('stepharbor init', 'stepharbor doctor', 'stepharbor audit'):
            assert command in content, (name, command)
    for name in ('docs.html', 'docs-zh.html'):
        content = files[name].decode('utf-8')
        for path in BUILDER['EXAMPLES']:
            assert html.escape((ROOT / path).read_text(encoding='utf-8').rstrip('\n')) in content, (name, path)
        assert '<!-- source:' not in content and '<!-- guide:' not in content
    for path in sorted((ROOT / 'docs').glob('*.md')):
        localized = path.name.endswith('.zh-CN.md')
        stem = path.name.removesuffix('.zh-CN.md' if localized else '.md').lower()
        name = 'reference-' + stem + ('-zh' if localized else '') + '.html'
        assert html.escape(path.read_text(encoding='utf-8')) in files[name].decode('utf-8'), name
    for name in ('reference-skill.html', 'reference-skill-zh.html'):
        assert html.escape((ROOT / BUILDER['SKILL']).read_text(encoding='utf-8')) in files[name].decode('utf-8')
    assert 'maintenance-retirements.json' not in files
    assert BUILDER['e']('<script>') == '&lt;script&gt;'
    for path in ('../outside', '/etc/passwd'):
        try:
            BUILDER['source'](ROOT, path)
        except ValueError:
            pass
        else:
            raise AssertionError('unsafe source accepted')
    print(f'{len(pages)} generated HTML pages, assets, source snapshots and repository links validated.')


def browser(profile):
    # Serve the same preview handler as the developer preview, on a distinct
    # ephemeral loopback port per worker. The generator writes no preview files.
    handler = runpy.run_path(str(ROOT / "scripts/preview-website.py"))["PreviewHandler"]
    with ThreadingHTTPServer(("127.0.0.1", 0), handler) as server:
        url = f"http://127.0.0.1:{server.server_port}"
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            for name, data in render_site(ROOT).items():
                with urlopen(url + "/" + name, timeout=5) as response:
                    assert response.read() == data, ("preview differs from build", name)
            try:
                urlopen(url + "/../go.mod", timeout=5)
            except HTTPError as exc:
                assert exc.code == 404
            else:
                raise AssertionError("preview exposed a non-public file")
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
