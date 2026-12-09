#!/usr/bin/env python3
"""Build the public static site from one checked-out source tree."""
import argparse
import html
import json
import re
from pathlib import Path, PurePosixPath
from urllib.parse import quote

ROOT = Path(__file__).resolve().parents[1]
REPO = "https://github.com/liangyt123/stepharbor/blob/main/"
ASSETS = (".nojekyll", "index.html", "zh.html", "docs.html", "docs-zh.html",
          "performance.html", "performance-zh.html", "style.css", "playground.js")
GUIDES = ("APPLICATION", "CONSUMER", "EXTENSIONS", "AI-INTEGRATION",
          "DEVELOPMENT-WORKSPACE", "PERSISTENCE", "TREE-LIFECYCLE")
EXAMPLES = ("examples/quickstart/task/main.go", "examples/quickstart/pipeline/main.go")
SKILL = ".agents/skills/stepharbor/SKILL.md"


def source(root, name):
    rel = PurePosixPath(name)
    if rel.is_absolute() or ".." in rel.parts or "\\" in name or not rel.parts:
        raise ValueError(f"unsafe public source path: {name!r}")
    path = root
    for part in rel.parts:
        path = path / part
        if path.is_symlink():
            raise ValueError(f"symlink in public source path: {name!r}")
    if not path.is_file():
        raise ValueError(f"missing public source: {name}")
    return path.read_bytes()


def text(root, name):
    return source(root, name).decode("utf-8")


def e(value):
    return html.escape(str(value), quote=True)


def link(path, label=None):
    return f'<a href="{e(REPO + quote(path, safe="/"))}">{e(label or path)}</a>'


def page(title, body, zh=False):
    lang = "zh-CN" if zh else "en"
    home = "zh.html" if zh else "index.html"
    docs = "docs-zh.html" if zh else "docs.html"
    other = "reference.html" if zh else "reference-zh.html"
    other_label = "English" if zh else "中文"
    docs_label = "文档中心" if zh else "Documentation"
    ref_label = "权威参考" if zh else "Reference"
    current = "reference-zh.html" if zh else "reference.html"
    return (f'<!doctype html><html lang="{lang}"><head><meta charset="utf-8">'
            '<meta name="viewport" content="width=device-width,initial-scale=1">'
            f'<title>{e(title)} · StepHarbor</title><link rel="stylesheet" href="style.css">'
            f'</head><body><header><nav aria-label="Navigation"><a class="brand" href="{home}">'
            f'<span>Step</span>Harbor</a><div class="links"><a href="{docs}">{docs_label}</a>'
            f'<a href="{current}">{ref_label}</a><a href="{other}">{other_label}</a>'
            f'</div></nav></header><main class="portal"><div class="portal-hero"><h1>{e(title)}</h1>'
            f'</div>{body}</main><footer>StepHarbor · {ref_label}</footer></body></html>\n').encode("utf-8")


def guide_page(root, path, title, zh):
    raw = text(root, path)
    # Preserve exact Markdown as readable text; do not interpret untrusted HTML,
    # JS, links or fenced code. GitHub provides the formatted Markdown view.
    note = "以下为本次构建使用的原始 Markdown；查看排版版本请打开源码。" if zh else "Exact Markdown from this build. Open the source for the formatted GitHub view."
    return page(title, f'<p>{e(note)} {link(path)}</p><div class="terminal"><pre class="reference-source" tabindex="0"><code>{e(raw)}</code></pre></div>', zh)


def reference(root, core, zh, guide_links):
    title = "核心能力与使用指南" if zh else "Core capabilities and guides"
    intro = ("以下内容由当前构建的权威索引生成。API 名称是导航提示，不是完整签名或行为保证。"
             if zh else "Generated from the authoritative index in this build. API names are navigation hints, not full signatures or behavior guarantees.")
    docs_label = "使用指南与 Skill" if zh else "Guides and Skill"
    capability_label = "核心能力" if zh else "Core capabilities"
    apis_label = "公开 API 导航" if zh else "Public API hints"
    boundary_label = "职责边界" if zh else "Not for"
    cards = []
    for entry in core:
        package = entry["package"]
        name = "stepharbor" if package == "." else package
        paths = entry["documentation"] or entry["sources"]
        for path in paths:
            source(root, path)  # no missing or symlinked destinations
        hints = ", ".join(entry["apis"])
        cards.append(f'<article class="card reference-card"><h3>{e(name)}</h3>'
                     f'<p>{e(entry["description"])}</p><p>{boundary_label}: {e(entry["not_for"])}</p>'
                     f'<p>{apis_label}: <code>{e(hints or "—")}</code></p>'
                     f'<p>{" · ".join(link(path) for path in paths)}</p></article>')
    links = "".join(f'<li><a href="{e(name)}">{e(label)}</a></li>' for name, label in guide_links)
    plugin_page = "zh.html#plugins" if zh else "index.html#plugins"
    plugin_label = "插件能力目录" if zh else "Plugin catalog"
    body = (f'<p>{e(intro)}</p><section><h2>{docs_label}</h2><ul>{links}</ul>'
            f'<p><a href="{plugin_page}">{plugin_label}</a> · '
            '<a href="core-capabilities.json">Core JSON</a> · '
            '<a href="plugin-catalog.json">Plugin JSON</a></p></section>'
            f'<section id="core-capabilities"><h2>{capability_label} ({len(core)})</h2>'
            f'<div class="grid">{"".join(cards)}</div></section>')
    return page(title, body, zh)


def render_site(root=ROOT):
    root = Path(root).resolve()
    files = {name: source(root, "website/" + name) for name in ASSETS}
    files["plugin-catalog.json"] = source(root, "plugins/catalog.json")
    files["core-capabilities.json"] = source(root, "src/capabilities.json")
    index = json.loads(files["core-capabilities.json"])
    plugins = json.loads(files["plugin-catalog.json"])
    if index.get("version") != 1 or not isinstance(index.get("core"), list) or not index["core"]:
        raise ValueError("invalid core capability index")
    if plugins.get("version") != 1 or not isinstance(plugins.get("plugins"), list):
        raise ValueError("invalid plugin catalog")
    # Every top-level Markdown guide in docs/ is public; no recursive copy of
    # maintenance data, credentials or arbitrary repository files.
    guides = {}
    for path in sorted((root / "docs").glob("*.md")):
        match = re.fullmatch(r"([A-Za-z0-9][A-Za-z0-9_-]*)(\.zh-CN)?\.md", path.name)
        if not match:
            raise ValueError(f"unsupported public guide filename: {path.name}")
        stem, localized = match.groups()
        guides.setdefault(stem, {})[bool(localized)] = "docs/" + path.name
    for stem in GUIDES:
        if set(guides.get(stem, {})) != {False, True}:
            raise ValueError(f"missing bilingual guide: {stem}")
    # The site templates contain explicit source slots, not copied Go code.
    for lang, template in ((False, "docs.html"), (True, "docs-zh.html")):
        raw = files[template].decode("utf-8")
        for path in EXAMPLES:
            slot = f"<!-- source:{path} -->"
            if raw.count(slot) != 1:
                raise ValueError(f"{template}: expected exactly one {slot}")
            raw = raw.replace(slot, e(text(root, path).rstrip("\n")))
        guide = text(root, "docs/APPLICATION" + (".zh-CN" if lang else "") + ".md")
        dag = [block for block in re.findall(r"^```go\n(.*?)^```", guide, re.M | re.S)
               if "stepharbor.BindDAG(" in block]
        slot = "<!-- guide:dag -->"
        if len(dag) != 1 or raw.count(slot) != 1:
            raise ValueError(f"{template}: missing or ambiguous DAG example")
        raw = raw.replace(slot, e(dag[0].rstrip("\n")))
        files[template] = raw.encode("utf-8")
        links = []
        for stem, translations in sorted(guides.items()):
            path = translations.get(lang) or translations[not lang]
            doc = text(root, path)
            title = next((line[2:] for line in doc.splitlines() if line.startswith("# ")), stem)
            if lang not in translations:
                title += " (English)" if lang else " (中文)"
            name = "reference-" + stem.lower() + ("-zh" if lang else "") + ".html"
            if name in files or stem.lower() == "skill":
                raise ValueError(f"duplicate guide output: {name}")
            files[name] = guide_page(root, path, title, lang)
            links.append((name, title))
        name = "reference-skill" + ("-zh" if lang else "") + ".html"
        files[name] = guide_page(root, SKILL, "StepHarbor Skill", lang)
        links.append((name, "StepHarbor Skill"))
        files["reference-zh.html" if lang else "reference.html"] = reference(root, index["core"], lang, links)
    # Publish only generated reports from the indexed examples; local preview
    # may omit reports until the developer runs the generator.
    example_index = text(root, "examples/README.md")
    names = sorted(re.findall(r"^\| \[[^\]]+\]\(([a-z0-9-]+)/README\.md\) \|", example_index, re.M))
    architecture_links = []
    for name in names:
        path = "examples/" + name + "/architecture/architecture.html"
        if not (root / path).is_file():
            continue
        dest = "architecture-" + name + ".html"
        files[dest] = source(root, path)
        files["architecture-" + name + ".json"] = source(root, "examples/" + name + "/architecture/architecture.json")
        # The report is self-contained. Its JSON evidence is published separately.
        architecture_links.append((dest, name))
    for lang in (False, True):
        title = "示例源码架构" if lang else "Example source architecture"
        dest = "architectures-zh.html" if lang else "architectures.html"
        links = "".join(f'<li><a href="{e(path)}">{e(name)}</a> · <a href="architecture-{e(name)}.json">JSON</a></li>' for path, name in architecture_links)
        note = "本地预览未生成的报告不会出现；执行 python3 scripts/generate-example-architecture.py。" if lang else "Local preview lists generated reports only; run python3 scripts/generate-example-architecture.py to generate them."
        files[dest] = page(title, f'<p>{e(note)}</p><ul>{links}</ul>', lang)
        home = "zh.html" if lang else "index.html"
        anchor = '<section id="examples">'
        raw = files[home].decode("utf-8")
        if raw.count(anchor) != 1:
            raise ValueError("missing example section in " + home)
        raw = raw.replace(anchor, f'<section><p><a href="{dest}">{e(title)}</a></p></section>' + anchor)
        files[home] = raw.encode("utf-8")
    files["style.css"] += b'\n.reference-card{min-width:0;overflow-wrap:anywhere}.portal{min-width:0;max-width:100%;overflow-wrap:anywhere}.portal .terminal{width:100%;min-width:0;max-width:100%}.portal .terminal pre.reference-source{display:block;box-sizing:border-box;width:100%;min-width:0;max-width:100%;white-space:pre-wrap;overflow-wrap:anywhere;word-break:break-word;font-size:14px;max-height:none;overflow-x:hidden}.portal .terminal pre.reference-source code{white-space:inherit;overflow-wrap:inherit;word-break:inherit}\n'
    return files


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path, required=True, help="new output directory outside the checkout")
    args = parser.parse_args()
    out = args.output.resolve()
    if out == ROOT or ROOT in out.parents or out.exists():
        parser.error("output must be a new directory outside the checkout")
    files = render_site()
    out.mkdir(parents=True)
    for name, data in sorted(files.items()):
        (out / name).write_bytes(data)
    print(f"Generated {len(files)} public files in {out}")


if __name__ == "__main__":
    main()
