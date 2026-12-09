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
    if os.environ.get('STEPHARBOR_REQUIRE_ARCHITECTURE') == '1':
        import re
        names = re.findall(r'^\| \[[^\]]+\]\(([a-z0-9-]+)/README\.md\) \|', (ROOT / 'examples/README.md').read_text(), re.M)
        assert names, 'empty example index'
        for name in names:
            folder = ROOT / 'examples' / name / 'architecture'
            assert files[f'architecture-{name}.html'] == (folder / 'architecture.html').read_bytes()
            assert files[f'architecture-{name}.json'] == (folder / 'architecture.json').read_bytes()
            assert b'<svg' in files[f'architecture-{name}.html']
            assert (folder / 'architecture.construction.dot').is_file()
            evidence = json.loads(files[f'architecture-{name}.json'])
            assert evidence['example'] == name and evidence['functions']
            for kind in ('calls', 'candidates', 'findings', 'review', 'imports', 'unresolved'):
                assert all(row['File'].startswith(f'examples/{name}/') for row in evidence[kind]), (name, kind)
            if name == 'auto-optimizer':
                sites = evidence['semantics']
                plans = {next(f['Constant'] for f in s['Fields'] if f['Name'] == 'Name' and f['Known']): s
                         for s in sites if s['Kind'] == 'workflow' and any(f['Name'] == 'Name' and f['Known'] for f in s['Fields'])}
                assert {'measure', 'trial'} <= set(plans), plans.keys()
                assert {n['Name'] for n in plans['measure']['Nodes']} == {'run'}
                trial = {n['Name']: n for n in plans['trial']['Nodes']}
                assert trial['first']['Next'] == ['second'] and trial['first']['NextKnown']
                assert {'first', 'second'} == set(trial)
                assert any(s['Kind'] == 'search-binding' and any(f['Name'] == 'Name' and f['Constant'] == 'optimize' for f in s['Fields']) for s in sites)
                assert any(s['Kind'] == 'configuration' and any(f['Name'] == 'MaxCandidates' and f['Constant'] == '5' for f in s['Fields']) for s in sites)
                assert any(s['Kind'] == 'rank' for s in sites)
                binding = next(s for s in sites if s['Kind'] == 'search-binding' and any(
                    f['Name'] == 'Name' and f['Constant'] == 'optimize' for f in s['Fields']))
                links = {(link['Role'], link['Target']) for link in binding['Links']}
                assert ('Child', plans['measure']['ID']) in links, binding
                assert any(role == 'Strategy' for role, _ in links), binding
                assert any(role == 'Limits' for role, _ in links), binding
                assert any(s['Kind'] == 'search-strategy' and any(
                    n['Name'] == 'Update' and n['Callback'] for n in s['Nodes'] or []) for s in sites)
                assert any(s['Kind'] == 'storage' and s['Identity'] == 'github.com/libtnb/sqlite.Open' for s in sites)
            if name == 'quickstart':
                sites = evidence['semantics']
                plan = next(s for s in sites if s['Kind'] == 'workflow' and any(
                    f['Name'] == 'Name' and f['Constant'] == 'greeting' for f in s['Fields']))
                nodes = {n['Name']: n for n in plan['Nodes']}
                assert set(nodes['normalize']['Next']) == {'greet', 'default'}
                assert any(s['Kind'] == 'workflow-binding' and any(
                    link['Role'] == 'Plan' and link['Target'] == plan['ID'] for link in s['Links'] or []) for s in sites)
            if name == 'deep-research':
                sites = evidence['semantics']
                assert any(s['Kind'] == 'dag-batch' and any(n['Name'] == 'context' for n in s['Nodes'] or []) for s in sites)
                assert any(s['Kind'] == 'dag-node' and any(f['Name'] == 'ID' and not f['Known'] for f in s['Fields']) for s in sites)
            if name in ('quickstart', 'math-discovery'):
                assert evidence['construction'], f'missing typed construction evidence: {name}'
            for site in evidence['construction']:
                assert site['call'] in evidence['calls'] and site['source']
            for readme in ('README.md', 'README.zh-CN.md'):
                raw = (folder.parent / readme).read_text(encoding='utf-8')
                assert 'generate-example-architecture.py' in raw
                online = f'https://liangyt123.github.io/stepharbor/architecture-{name}.html'
                assert re.search(r'\[[^\]\n]+\]\(' + re.escape(online) + r'\)', raw), (name, readme, 'missing clickable online architecture preview')
                index = (ROOT / 'examples' / readme).read_text(encoding='utf-8')
                assert re.search(r'\[[^\]\n]+\]\(' + re.escape(online) + r'\)', index), (name, readme, 'missing index preview link')
                assert f'architecture-{name}.html' in files, (name, 'online preview target missing from site')
                assert not re.search(r'^\s*```mermaid\b', raw, re.M), (name, readme)
            assert f'architecture-{name}.html'.encode() in files['architectures.html']
            assert f'architecture-{name}.html'.encode() in files['architectures-zh.html']
    assert files['plugin-catalog.json'] == (ROOT / 'plugins/catalog.json').read_bytes()
    assert files['core-capabilities.json'] == (ROOT / 'src/capabilities.json').read_bytes()
    css = files['style.css'].decode('utf-8')
    for rule in ('.portal .terminal pre.reference-source', 'white-space:pre-wrap', 'overflow-wrap:anywhere', '.portal .terminal pre.reference-source code'):
        assert rule in css, ('missing responsive reference CSS', rule)
    pages = {}
    for name, data in files.items():
        if not name.endswith('.html'):
            continue
        page = Page()
        page.feed(data.decode('utf-8'))
        pages[name] = page
    assert {'index.html', 'zh.html', 'docs.html', 'docs-zh.html', 'performance.html', 'performance-zh.html'} <= set(pages)
    for name, docs in (('index.html', 'docs.html'), ('zh.html', 'docs-zh.html')):
        content = files[name].decode('utf-8')
        assert 'class="hero product-hero"' in content
        assert f'class="button primary" href="{docs}#consumer"' in content
        assert content.index('id="understand"') < content.index('id="maintainability"') < content.index('id="reuse-cycle"') < content.index('id="examples"') < content.index('id="api-entry"')
        assert content.count('class="maintain-card"') == 4
        assert 'class="maintenance-example"' in content
        assert 'class="reuse-board"' in content
        assert 'class="reuse-cycle"' in content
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
                    if name == "style.css":
                        assert response.headers.get_content_type() == "text/css", response.headers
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
