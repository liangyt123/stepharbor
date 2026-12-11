#!/usr/bin/env python3
"""Generate example-local architecture reports from one typed Go source audit."""
import argparse
from collections import Counter
import html
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[1]
MODULE = "github.com/liangyt123/stepharbor"
NODE_LIMIT = 14
EDGE_LIMIT = 24

# Match compiler-resolved identities, not arbitrary method names.
CONSTRUCTION = {
    MODULE + "." + name: desc for name, desc in {
        "Bind": "Register a typed workflow plan.",
        "BindTask": "Register a task.",
        "BindTree": "Register recursive child work.",
        "BindSearch": "Register iterative candidate search.",
        "BindDAG": "Register a graph node executor; this alone does not create a graph.",
        "RunTask": "Run a one-shot task.",
        "RunFlow": "Run a declared workflow.",
        "RunTree": "Run recursive child work.",
        "RunSearch": "Run bounded candidate search.",
        "FanOut": "Submit a bounded parallel batch and collect results.",
        "GraphHandle.Create": "Create an open graph from supplied nodes.",
        "GraphHandle.Append": "Append supplied nodes and their dependencies to an open graph.",
        "GraphHandle.Seal": "Close graph admission; no further append is allowed.",
        "GraphHandle.Submit": "Submit a sealed graph from supplied nodes.",
        "GraphHandle.Run": "Submit a sealed graph and await its result.",
        "GraphHandle.Await": "Wait for the sealed graph to finish.",
        "Handle.Submit": "Submit a registered task or workflow.",
        "Handle.Await": "Wait for a registered execution.",
    }.items()
}
CONSTRUCTION.update({
    MODULE + "/src/workflow." + name: desc for name, desc in {
        "Flow": "Build a declared typed stage plan.",
        "Build": "Validate and build a declared workflow specification.",
        "Do": "Declare a stage callback.",
        "Transform": "Declare a state transformation.",
        "Compute": "Declare a computation stage.",
        "Await": "Declare an asynchronous stage.",
        "Stage.To": "Declare the allowed successors of a stage.",
        "GoTo": "Choose a declared next stage.",
        "Wait": "Return a wait outcome.",
        "Complete": "Return a terminal outcome.",
    }.items()
})

def example_names(root):
    index = (root / "examples/README.md").read_text(encoding="utf-8")
    names = re.findall(r"^\| \[[^\]]+\]\(([a-z0-9-]+)/README\.md\) \|", index, re.M)
    if not names or len(set(names)) != len(names):
        raise ValueError("invalid example index")
    for name in names:
        for filename in ("README.md", "README.zh-CN.md"):
            readme = root / "examples" / name / filename
            if not readme.is_file():
                raise ValueError("missing example guide: " + str(readme))
            if re.search(r"^\s*```mermaid\b", readme.read_text(encoding="utf-8"), re.M):
                raise ValueError("manual Mermaid diagram in example guide: " + str(readme))
    return sorted(names)

def seq(obj, key):
    return obj.get(key) or []

def esc(value):
    return html.escape(str(value), quote=True)

def edge_key(edge):
    return (edge["From"], edge["To"], edge["File"], edge["Line"], edge.get("Column", 0))

def evidence(root, edge):
    path = edge["File"]
    source = (root / path).resolve()
    if ROOT == source or root not in source.parents:
        raise ValueError("source evidence outside checkout: " + path)
    lines = source.read_text(encoding="utf-8").splitlines()
    line = edge["Line"]
    if not 1 <= line <= len(lines):
        raise ValueError("invalid source evidence: " + path)
    return "\n".join(f"{i+1}: {lines[i]}" for i in range(max(0, line-3), min(len(lines), line+2)))

def scoped_report(report, root, name):
    prefix = "examples/" + name + "/"
    package = report["Module"] + "/examples/" + name
    def scope(row):
        return row.get("File", "").startswith(prefix)
    graph = report["FunctionGraph"]
    functions = [n for n in seq(graph, "Functions") if n["Package"] == package or n["Package"].startswith(package + "/")]
    if not functions:
        raise ValueError("no typed source functions for " + name)
    calls = sorted((x for x in seq(graph, "Calls") if scope(x)), key=edge_key)
    candidates = sorted((x for x in seq(graph, "Candidates") if scope(x)), key=edge_key)
    sites = []
    for edge in calls:
        if edge["To"] in CONSTRUCTION:
            sites.append({"call": edge, "meaning": CONSTRUCTION[edge["To"]], "source": evidence(root, edge)})
    # Include statically reached shared example helpers, not the whole framework.
    helper_prefix = report["Module"] + "/examples/internal/"
    reached = {edge["To"] for edge in calls if edge["To"].startswith(helper_prefix)}
    helper_calls = {}
    for edge in seq(graph, "Calls"):
        if edge["From"].startswith(helper_prefix):
            helper_calls.setdefault(edge["From"], []).append(edge["To"])
    pending = sorted(reached)
    while pending:
        for target in helper_calls.get(pending.pop(), []):
            if target.startswith(helper_prefix) and target not in reached:
                reached.add(target)
                pending.append(target)
    semantics = [site for site in seq(report, "Semantics")
                 if scope(site) or site["Owner"] in reached]
    has_workflow = any(site["Kind"] in {"workflow", "search-binding", "search-strategy",
                                        "dag-construction", "dag-batch"} for site in semantics)
    framework_defaults = []
    if has_workflow:
        framework_defaults = [
            site for site in seq(report, "Semantics")
            if site["Kind"] in {"framework-default", "framework-normalization", "recovery"}
            and site["Identity"] in {
                report["Module"] + "/src/worker.applyWorkerDefaults",
                report["Module"] + "/src/worker.normalizePersistenceConfig",
                report["Module"] + "/src/workflow.validateSpecHeader",
                report["Module"] + "/src/recovery.Policy.Normalized",
                report["Module"] + "/src/recovery.Policy.Decide",
            }
        ]
        semantics.extend(framework_defaults)
    return {
        "semantics": semantics,
        "framework_defaults": framework_defaults,
        "semantic_calls": calls + [edge for edge in seq(graph, "Calls") if edge["From"] in reached],
        "example": name, "module": report["Module"], "build": report["Build"],
        "packages": [p for p in seq(report, "Packages") if p["Name"] == package or p["Name"].startswith(package + "/")],
        "imports": [x for x in seq(report, "Edges") if scope(x)],
        "functions": functions, "calls": calls, "candidates": candidates,
        "unresolved": [x for x in seq(graph, "Unresolved") if scope(x)],
        "findings": [x for x in seq(report, "Findings") if scope(x)],
        "review": [x for x in seq(report, "Review") if scope(x)],
        "construction": sites,
    }

def dot_graph(labels, edges):
    # Graphviz receives data as quoted plain text; no HTML labels or URLs.
    ids = {name: "n" + str(i) for i, name in enumerate(sorted(labels))}
    def q(s):
        return json.dumps(str(s), ensure_ascii=False)
    lines = ["digraph G {", 'graph [rankdir=TB, bgcolor="transparent"];',
             'node [shape=box, style="rounded,filled", fillcolor="#eaf2fc", color="#58718e", fontname="sans-serif", fontsize=11];',
             'edge [color="#65758a", fontname="sans-serif", fontsize=9];']
    lines.extend(f"{ids[n]} [label={q(labels[n])}];" for n in sorted(labels))
    for a, b, label, possible in edges:
        style = "dashed" if possible else "solid"
        lines.append(f"{ids[a]} -> {ids[b]} [label={q(label)}, style={style}];")
    return "\n".join(lines + ["}"]) + "\n"

def svg(dot, prefix):
    raw = subprocess.check_output(["dot", "-Tsvg"], input=dot.encode("utf-8"), timeout=30).decode("utf-8")
    raw = raw[raw.index("<svg"):]
    return re.sub(r'\bid="([^"]+)"', lambda m: 'id="' + prefix + "-" + m[1] + '"', raw)

def make_views(data):
    # Example boundary: only directly imported in-repository packages.
    module = data["module"]
    name = data["example"]
    deps = Counter(x["To"] for x in data["imports"] if not x["To"].startswith(module + "/examples/" + name + "/") and x["To"] != module + "/examples/" + name)
    top = sorted(deps, key=lambda key: (-deps[key], key))[:NODE_LIMIT-1]
    labels = {"example": name}
    labels.update({key: key.removeprefix(module + "/") if key != module else "StepHarbor facade" for key in top})
    overview = dot_graph(labels, [("example", key, str(deps[key]) + " imports", False) for key in top])
    # File-level calls: a compact source navigation view, not a business DAG.
    files = {n["ID"]: n["Locations"][0]["File"] for n in data["functions"] if n.get("Locations")}
    counts = Counter(files.values())
    pairs = Counter()
    for key, possible in (("calls", False), ("candidates", True)):
        for e in data[key]:
            a, b = files.get(e["From"]), files.get(e["To"])
            if a and b and a != b:
                pairs[a, b, possible] += 1
    scores = Counter()
    for (a, b, _), count in pairs.items():
        scores[a] += count
        scores[b] += count
    for site in data["construction"]:
        scores[site["call"]["File"]] += 10000
    for f in counts:
        if f.endswith("/main.go"):
            scores[f] += 1000000
    chosen = sorted(counts, key=lambda f: (-scores[f], f))[:NODE_LIMIT]
    selected = set(chosen)
    relevant = sorted((p for p in pairs if p[0] in selected and p[1] in selected), key=lambda p: (-pairs[p], p))
    labels = {f: f.removeprefix("examples/" + name + "/") + "\n" + str(counts[f]) + " functions" for f in chosen}
    flow = dot_graph(labels, [(a, b, str(pairs[a,b,p]) + (" possible" if p else " typed"), p) for a,b,p in relevant[:EDGE_LIMIT]])
    return overview, flow, (len(deps)-len(top), len(counts)-len(chosen), len(pairs)-min(len(relevant), EDGE_LIMIT))

def construction_view(data):
    # Group typed call sites by the real caller file and API identity. This
    # depicts construction responsibilities, not ordering or task dependencies.
    sites = data["construction"]
    if not sites:
        return None, 0, 0
    counts = Counter((s["call"]["File"], s["call"]["To"]) for s in sites)
    file_counts = Counter()
    api_counts = Counter()
    for (file, api), count in counts.items():
        file_counts[file] += count
        api_counts[api] += count
    top_files = sorted(file_counts, key=lambda f: (-file_counts[f], f))[:7]
    top_apis = sorted(api_counts, key=lambda a: (-api_counts[a], a))[:7]
    labels = {"file:" + f: f.removeprefix("examples/" + data["example"] + "/") for f in top_files}
    labels.update({"api:" + a: a.removeprefix(data["module"] + ".").removeprefix(data["module"] + "/src/") for a in top_apis})
    pairs = sorted((p for p in counts if p[0] in top_files and p[1] in top_apis), key=lambda p: (-counts[p], p))
    edges = [("file:" + f, "api:" + a, str(counts[f, a]) + " sites", False) for f,a in pairs[:EDGE_LIMIT]]
    return dot_graph(labels, edges), len(file_counts)+len(api_counts)-len(labels), len(counts)-min(len(pairs), EDGE_LIMIT)

def recommendation(rule):
    if "complexity" in rule or "nesting" in rule or "lines" in rule:
        return "Review whether domain decisions, plan construction and execution can be separated without changing failure semantics."
    if "forward" in rule or "overlap" in rule:
        return "Check whether the wrapper enforces a distinct contract; consolidate only after behavior-equivalence tests."
    if "unreached" in rule or "reference" in rule:
        return "Check external entry points, callbacks and tests before removing anything."
    return "Inspect the cited source and add a scenario test before changing the orchestration contract."

def semantic_field(site, name, default="unknown"):
    for field in site.get("Fields") or []:
        if field["Name"] == name:
            return (field.get("Display") or field["Constant"]) if field["Known"] else field["Expression"] + (" …" if field["Truncated"] else "")
    return default


def semantic_caption(site):
    return f'{site["File"]}:{site["Line"]}:{site["Column"]} — {site["Owner"]}'


def logic_summary_html(fields):
    """Translate source predicates and mutations into a concise, non-executing explanation."""
    rows = []
    for field in fields or []:
        name = field.get("Name", "")
        expression = field.get("Expression", "")
        if not expression:
            continue
        if name == "ControlFlow" or name.endswith(".ControlFlow"):
            if expression.startswith("if "):
                label = "条件分支"
                explanation = "仅在该条件成立时进入分支"
            elif expression.startswith("range "):
                label = "集合遍历"
                explanation = "对集合中的元素逐项执行"
            elif expression.startswith("for "):
                label = "循环条件"
                explanation = "按循环条件重复执行"
            elif expression.startswith("switch "):
                label = "多路分支"
                explanation = "根据表达式选择匹配分支"
            else:
                label = "控制流"
                explanation = "源码中存在该控制结构"
        elif name == "RecursiveClosureCall":
            label = "递归/闭包扩展"
            explanation = "继续调用构图函数；展开规模由参数和运行时输入决定"
        elif name == "StateMutation" or name.endswith(".StateMutation"):
            label = "状态更新"
            explanation = "该语句改变局部状态"
        elif name == "Return" or name.endswith(".Return"):
            label = "返回表达式"
            explanation = "该表达式参与函数返回结果"
        elif name.endswith(".Cleanup"):
            label = "退出清理"
            explanation = "函数退出时执行延迟清理"
        elif name.endswith(".Value"):
            label = "中间值"
            explanation = "该表达式产生后续逻辑使用的值"
        else:
            continue
        rows.append("<li><strong>" + esc(label) + "：</strong>" + esc(explanation) +
                    " <code>" + esc(expression) + "</code></li>")
    if not rows:
        return ""
    return ('<div class="logic-summary"><p><strong>Logic summary / 逻辑摘要</strong></p><ul>' +
            "".join(rows) +
            '</ul><p>These are source-level rules, not claims that a branch ran.</p></div>')


def dynamic_dag_logic_html(site):
    """Explain dynamic node generation without fabricating a concrete runtime graph."""
    fields = site.get("Fields") or []
    params = [field for field in fields if field.get("Name", "").startswith("Parameter[")]
    controls = [field for field in fields if field.get("Name") in
                ("ControlFlow", "RecursiveClosureCall")]
    rows = [
        "<li><strong>构图函数：</strong><code>" + esc(site.get("Identity", "unknown")) + "</code></li>",
    ]
    return_type = next((field for field in fields if field.get("Name") == "ReturnType"), None)
    if return_type:
        rows.append("<li><strong>输出：</strong>返回 <code>" + esc(return_type.get("Expression", "")) +
                    "</code>；节点集合在函数执行时组装。</li>")
    for field in params:
        rows.append("<li><strong>输入参数：</strong><code>" + esc(field.get("Expression", "")) + "</code></li>")
    accumulator = next((field for field in fields if field.get("Name") == "Accumulator"), None)
    if accumulator:
        rows.append("<li><strong>节点集合：</strong>追加到 <code>" +
                    esc(accumulator.get("Expression", "")) + "</code>。</li>")
    for node in site.get("Nodes") or []:
        if node.get("Kind") == "Dynamic DAG node source":
            rows.append("<li><strong>动态节点来源：</strong><code>" + esc(node.get("Name", "")) +
                        "</code>；节点内容由该表达式提供。</li>")
            continue
        node_fields = {field.get("Name"): field for field in node.get("Fields") or []}
        node_id = node_fields.get("ID")
        if node_id:
            if node_id.get("Known"):
                rows.append("<li><strong>节点 ID：</strong>固定为 <code>" +
                            esc(node_id.get("Constant", "")) + "</code>。</li>")
            else:
                rows.append("<li><strong>节点 ID：</strong>由表达式 <code>" +
                            esc(node_id.get("Expression", "")) + "</code> 动态计算。</li>")
        dependency = node_fields.get("DependsOn")
        if node.get("NextKnown"):
            parents = ", ".join(node.get("Next") or []) or "无声明依赖"
            rows.append("<li><strong>依赖关系：</strong>静态可确定为 <code>" + esc(parents) + "</code>。</li>")
        elif dependency:
            rows.append("<li><strong>依赖关系：</strong>由表达式 <code>" +
                        esc(dependency.get("Expression", "")) +
                        "</code> 动态计算；不绘制未经证明的固定边。</li>")
        input_field = node_fields.get("Input")
        if input_field:
            rows.append("<li><strong>节点输入：</strong><code>" +
                        esc(input_field.get("Expression", "")) + "</code>。</li>")
    logic = logic_summary_html(controls)
    if logic:
        rows.append("<li><strong>分支与递归规则：</strong>" + logic + "</li>")
    if not controls and not params and not site.get("Nodes"):
        rows.append("<li>未识别到可解释的构图规则；请根据下方源码位置人工检查。</li>")
    return ('<section class="dynamic-logic"><h4>Dynamic construction logic / 动态构图逻辑</h4>' +
            '<p>动态拓扑不展开成猜测的节点和连线；以下列出源码能确认的输入、条件、递归和节点表达式。</p><ul>' +
            "".join(rows) +
            '</ul><p>Flowchart edges are emitted only when source declarations make them statically explicit.</p></section>')


def semantic_field_table(fields):
    if not fields:
        return ""
    summary = logic_summary_html(fields)
    rows = []
    for field in fields:
        value = esc(field["Expression"]) + (" … [truncated]" if field["Truncated"] else "")
        constant = ("<p>Compiler constant: <code>" + esc(field["Constant"]) + "</code></p>") if field["Known"] else ""
        if field.get("Display"):
            constant = "<p>Duration: <code>" + esc(field["Display"]) + "</code></p>" + constant
        preview = (field.get("Display") or field["Constant"]) if field["Known"] else field["Expression"].split("\n", 1)[0]
        if len(preview) > 96:
            preview = preview[:96] + " …"
        rows.append("<details><summary>" + esc(field["Name"] + ": " + preview) + "</summary>" + constant +
                    "<pre>" + value + "</pre></details>")
    return summary + "".join(rows)


def semantic_targets(site, sites, role):
    by_id = {s.get("ID"): s for s in sites if s.get("ID")}
    return [by_id[link["Target"]] for link in site.get("Links") or []
            if link["Role"] == role and link["Target"] in by_id]


def semantic_plan_title(site):
    return semantic_field(site, "Name") + "@" + semantic_field(site, "Version")


def component_evidence(data, callback):
    if not callback:
        return []
    # Only direct typed calls within the example and its selected helpers.
    sites = data.get("semantics") or []
    owners = {s["Owner"] for s in sites}
    calls = {}
    for edge in data.get("semantic_calls") or data.get("calls") or []:
        calls.setdefault(edge["From"], []).append(edge["To"])
    pending, seen = [callback], set()
    while pending and len(seen) < 256:
        owner = pending.pop()
        if owner in seen:
            continue
        seen.add(owner)
        pending.extend(target for target in calls.get(owner, [])
                       if target in owners or target in calls)
    return [(i, s) for i, s in enumerate(sites)
            if s["Owner"] in seen and s["Kind"] in
            {"cache", "rank", "storage", "worker", "operation", "batch", "configuration"}]


def site_origin_html(site, indices):
    rows = []
    for link in site.get("Links") or []:
        text = esc(link["Role"] + " → " + link["Identity"] + " — " + link["File"] + ":" + str(link["Line"]))
        if link["Target"] in indices:
            text = '<a href="#site-' + str(indices[link["Target"]]) + '">' + text + '</a>'
        rows.append("<li>" + text + "</li>")
    if not rows:
        return ""
    return "<p>Possible source origins (bounded, context-insensitive):</p><ul>" + "".join(rows) + "</ul>"


def structured_flow_graph(rows, title="Entry", prefix=""):
    """Render lexical Go control flow without reconstructing branches from flat fields."""
    labels, edges = {prefix + "entry": title}, []
    serial = 0

    def add(label):
        nonlocal serial
        serial += 1
        key = prefix + "flow-" + str(serial)
        labels[key] = label
        return key

    def connect(tails, target):
        for source, label in tails:
            edges.append((source, target, label, False))

    def block(items, tails):
        for row in items or []:
            if not tails:
                break
            kind, text = row["Kind"], row["Text"]
            text = text if len(text) <= 180 else text[:177] + " …"
            prefix = {"if": "if ", "opaque": "Unresolved: ", "rule": "Dynamic rule: ", "terminate": "Terminate: "}.get(kind, "")
            key = add(prefix + text + ("\nline " + str(row["Line"]) if row.get("Line") else ""))
            connect(tails, key)
            if kind in ("return", "opaque", "terminate"):
                tails = []
            elif kind == "if":
                tails = (block(row.get("Then"), [(key, "true")]) +
                         block(row.get("Else"), [(key, "false")]))
            elif kind == "rule":
                block(row.get("Then"), [(key, "body rule")])
                tails = [(key, "possible continuation")]
            else:
                tails = [(key, "")]
        return tails

    tails = block(rows, [(prefix + "entry", "")])
    if tails:
        connect(tails, add("End of source block"))
    return labels, edges


def structured_flow_dot(rows, title="Entry"):
    return dot_graph(*structured_flow_graph(rows, title))


def business_relationship_view(data):
    """Cross-function and plan relationships are evidence links, not execution edges."""
    sites = data.get("semantics") or []
    by_id = {s["ID"]: s for s in sites if s.get("ID")}
    flows = {s["Identity"]: s for s in sites if s["Kind"] == "function-flow"}
    labels, edges = {}, set()

    def add(site):
        key = site.get("ID") or site["Identity"]
        if site["Kind"] in ("workflow", "search-binding", "dag-binding", "definition-binding"):
            title = semantic_plan_title(site)
        else:
            title = site["Identity"].removeprefix(data["module"] + "/").removeprefix(data["module"] + ".")
            if len(title) > 110:
                title = title[-110:]
        labels[key] = title
        return key

    for site in sites:
        for link in site.get("Links") or []:
            target = by_id.get(link["Target"])
            if not target or target["Kind"] not in ("workflow", "function-flow", "search-strategy", "dag-construction", "definition-binding", "dag-binding"):
                continue
            if link["Role"] not in ("Child", "Plan", "Strategy", "Nodes", "Builder", "Handle", "CallbackArgument"):
                continue
            source = flows.get(site["Owner"], site) if link["Role"] == "CallbackArgument" else site
            edges.add((add(source), add(target), link["Role"] + " origin", True))
    for edge in data.get("semantic_calls") or data.get("calls") or []:
        a, b = flows.get(edge["From"]), flows.get(edge["To"])
        if a and b and a != b:
            edges.add((add(a), add(b), "typed call", True))
    if not edges:
        return ""
    # Deterministic bounded overview; full relationships remain in JSON.
    chosen = sorted(edges)[:48]
    ids = {key for a, b, _, _ in chosen for key in (a, b)}
    return dot_graph({k: labels[k] for k in ids}, chosen)


def semantic_views(data):
    """Render only edges declared in typed Go IR or documented search contracts."""
    graphs = []
    sites = data.get("semantics") or []
    for index, site in enumerate(sites):
        if site["Kind"] == "workflow":
            nodes = site.get("Nodes") or []
            if not nodes:
                continue
            title = semantic_field(site, "Name") + "@" + semantic_field(site, "Version")
            labels = {}
            for i, node in enumerate(nodes):
                components = sorted({s["Kind"] for _, s in component_evidence(data, node.get("Callback"))})
                labels[str(i)] = node["Name"] + "\n" + node["Kind"]
                if components:
                    labels[str(i)] += "\n" + ", ".join(components[:5])
            ids = {node["Name"]: str(i) for i, node in enumerate(nodes)}
            edges = [(str(i), ids[target], "declared Next", False)
                     for i, node in enumerate(nodes) for target in node.get("Next") or [] if target in ids]
            start = semantic_field(site, "Start", "")
            if not start and site["Identity"].endswith(".Flow"):
                start = nodes[0]["Name"]
            if start in ids:
                labels[ids[start]] += "\nentry"
            # Attach callback-local branches to their actual declared stage. A
            # return from a callback is not automatically a workflow transition.
            for i, node in enumerate(nodes):
                stage = str(i)
                for j, callback in enumerate(node.get("Callbacks") or []):
                    name = callback["Name"]
                    if name not in ("Start", "OnEvent", "OnTimeout", "Run"):
                        continue
                    if not callback.get("Flow"):
                        continue
                    prefix = "stage-" + stage + "-callback-" + str(j) + "-"
                    title_cb = name
                    if name == "OnTimeout":
                        title_cb += "\n" + semantic_field(node, "Async.Timeout", "timeout duration unresolved")
                    cb_labels, cb_edges = structured_flow_graph(callback["Flow"], title_cb, prefix)
                    labels.update(cb_labels)
                    edges.extend(cb_edges)
                    edges.append((stage, prefix + "entry", name + " handler", False))
            note = ("Declared workflow stages, permitted transitions and callback-local branches. "
                    "Callback edges denote handler dispatch, not a runtime trace.")
            if site["Partial"]:
                note += " Some stage names or edges are dynamic/unresolved."
            graphs.append((index, title, note, dot_graph(labels, edges)))
        elif site["Kind"] == "dag-batch":
            nodes = site.get("Nodes") or []
            if not nodes:
                continue
            labels = {str(i): n["Name"] for i, n in enumerate(nodes)}
            ids = {n["Name"]: str(i) for i, n in enumerate(nodes)}
            edges = [(ids[parent], str(i), "DependsOn", False)
                     for i, node in enumerate(nodes) for parent in node.get("Next") or [] if parent in ids]
            note = "Declared DAG slice only; other nodes may be appended, returned or generated dynamically. Not a complete submitted graph."
            graphs.append((index, "DAG node declarations", note, dot_graph(labels, edges)))
        elif site["Kind"] == "search-binding":
            title = semantic_plan_title(site)
            children = sorted({semantic_plan_title(s) for s in semantic_targets(site, sites, "Child")
                               if s["Kind"] == "workflow"})
            child_label = ", ".join(children[:3]) or semantic_field(site, "Child")[:96]
            limits = semantic_targets(site, sites, "Limits")
            budget = "; ".join(sorted({", ".join(f["Name"] + "=" + f["Expression"]
                                for f in s.get("Fields") or [] if f["Known"]) for s in limits}))
            labels = {"check": "Stop / limits.Next" + ("\n" + budget[:160] if budget else ""), "generate": "Strategy.Generate",
                      "child": "Child evaluation\n" + child_label,
                      "join": "Join results", "update": "Strategy.Update", "finish": "Finish"}
            edges = [("check", "generate", "budget permits", False), ("check", "finish", "stop / limit", False),
                     ("generate", "child", "nonempty candidates", False), ("generate", "finish", "no candidates", False),
                     ("child", "join", "receipts", False), ("join", "update", "joined", False),
                     ("join", "finish", "timeout", False), ("update", "check", "next round if configured", True),
                     ("update", "finish", "single round if configured", True)]
            note = "Search framework contract (src/search/search.go); linked child and limits are possible typed source origins, not observed runtime instances."
            graphs.append((index, title, note, dot_graph(labels, edges)))
    return graphs


def render_semantics(data):
    sites = data.get("semantics") or []
    graphs = {i: (title, note, dot) for i, title, note, dot in semantic_views(data)}
    indices = {s["ID"]: i for i, s in enumerate(sites) if s.get("ID")}
    if not sites:
        return ('<section><h2>Business declarations / 业务编排声明</h2>'
                '<p>No recognized typed declarations; business topology is unresolved.</p></section>')
    parts = ['<section><h2>Business declarations / 业务编排声明</h2>',
             '<p>Typed source declarations, callbacks, permitted edges and configuration evidence. '
             'Links identify possible source origins, not guaranteed runtime instances. '
             'Symbolic expressions and unresolved dynamic topology remain explicit.</p>']
    for i, site in enumerate(sites):
        if i not in graphs:
            continue
        title, note, dot = graphs[i]
        parts.extend(['<h3>' + esc(title) + '</h3><p>' + esc(note) + '</p><p><code>' +
                      esc(semantic_caption(site)) + '</code></p>', svg(dot, "semantic-" + str(i))])
    relationships = business_relationship_view(data)
    if relationships:
        parts.extend(['<h3>Business relationships / 业务子流程关联</h3>',
                      '<p>Dashed edges are typed source calls or possible value origins, not execution order. Up to 48 relationships; full evidence in JSON.</p>',
                      svg(relationships, "business-relationships")])
    parts.append('<h3>Source-level business flows / 业务控制流</h3>')
    for i, site in enumerate(sites):
        if site["Kind"] == "function-flow":
            if site.get("Flow"):
                parts.append('<details><summary>Function flow — ' + esc(site["Identity"].removeprefix(data["module"] + "/")) +
                             '</summary><p><code>' + esc(semantic_caption(site)) + '</code></p>' +
                             svg(structured_flow_dot(site["Flow"]), "function-" + str(i)) + '</details>')
            continue
        if i in graphs or site["Kind"] in ("search-strategy", "dag-construction"):
            if site["Kind"] == "search-strategy":
                parts.append('<h3>Search strategy callbacks</h3><p><code>' + esc(semantic_caption(site)) + '</code></p>')
            parts.append(site_origin_html(site, indices))
            if site["Kind"] == "dag-construction":
                parts.append(dynamic_dag_logic_html(site))
                parts.append('<h4>Builder source evidence</h4>' + semantic_field_table(site.get("Fields")))
            for node_index, node in enumerate(site.get("Nodes") or []):
                targets = ", ".join(node.get("Next") or []) if node["NextKnown"] else "unknown / dynamic"
                edge_label = "DependsOn expression: " if site["Kind"] == "dag-construction" else ("DependsOn: " if site["Kind"] == "dag-batch" else "Declared Next: ")
                body = "" if site["Kind"] == "search-strategy" else "<p>" + edge_label + esc(targets or "none") + "</p>"
                component_rows = ['<li><a href="#site-' + str(j) + '">' + esc(component["Identity"] + " — " +
                                  component["File"] + ":" + str(component["Line"])) + '</a></li>'
                                  for j, component in component_evidence(data, node.get("Callback"))]
                if component_rows:
                    body += '<p>Component calls/configuration in callback source reachability:</p><ul>' + "".join(component_rows) + '</ul>'
                for callback_index, callback in enumerate(node.get("Callbacks") or []):
                    callback_components = component_evidence(data, callback.get("Identity"))
                    callback_rows = ['<li><a href="#site-' + str(j) + '">' + esc(component["Identity"] + " — " +
                                     component["File"] + ":" + str(component["Line"])) + '</a></li>'
                                     for j, component in callback_components]
                    body += (
                        '<details><summary>' + esc(callback["Name"] + " callback — " +
                        (callback.get("Identity") or "unresolved")) + '</summary>' +
                        '<pre>' + esc(callback.get("Expression") or "") + '</pre>' +
                        semantic_field_table(callback.get("Fields")) +
                        (svg(structured_flow_dot(callback["Flow"], callback["Name"]),
                             "callback-" + str(i) + "-" + str(node_index) + "-" + str(callback_index))
                         if callback.get("Flow") else "") +
                        (('<p>Reachable components:</p><ul>' + "".join(callback_rows) + '</ul>')
                         if callback_rows else '') + '</details>'
                    )
                parts.append('<details><summary>' + esc(node["Name"] + " — " + node["Kind"]) +
                             '</summary>' + body + '<pre>' + esc(node["Handler"]) + '</pre>' +
                             semantic_field_table(node.get("Fields")) + '</details>')
    parts.append('<h3>Components and configuration / 组件与参数</h3>')
    for kind in sorted({site["Kind"] for site in sites}):
        items = [(i, site) for i, site in enumerate(sites) if site["Kind"] == kind]
        parts.append('<details><summary>' + esc(kind) + ' (' + str(len(items)) + ' source observations)</summary>')
        for i, site in items:
            label = site["Identity"].removeprefix(data["module"] + "/").removeprefix(data["module"] + ".")
            parts.append('<details id="site-' + str(i) + '"><summary>' + esc(label + " — " + site["File"] + ":" + str(site["Line"])) +
                         '</summary><p><code>' + esc(semantic_caption(site)) + '</code></p>' +
                         site_origin_html(site, indices) + semantic_field_table(site.get("Fields")) + '</details>')
        parts.append('</details>')
    if not any(site["Kind"] == "cache" for site in sites):
        parts.append('<p>Cache: no explicit typed cache call or configuration observed in this scope. '
                     'Framework defaults, indirect dispatch and external providers are not established.</p>')
    parts.append('</section>')
    return "".join(parts)


def render(data):
    overview, flow, omitted = make_views(data)
    construction, omitted_groups, omitted_links = construction_view(data)
    name = data["example"]
    title = name + " — source architecture / 源码架构"
    intro = ("Generated from the active Go build: package imports and compiler-resolved calls. "
             "This is not an observed runtime trace or a complete business DAG. Model/data-dependent nodes, "
             "branch feasibility, join conditions and execution order are not inferred.")
    limits = f"Overview: {omitted[0]} dependencies omitted. Call view: {omitted[1]} files and {omitted[2]} edges omitted. Full scoped evidence is in architecture.json."
    sites = data["construction"]
    groups = {}
    for site in sites:
        e = site["call"]
        groups.setdefault(e["To"], []).append(site)
    rows = []
    for api, entries in sorted(groups.items()):
        label = api.removeprefix(data["module"] + ".").removeprefix(data["module"] + "/src/")
        details = []
        for site in entries:
            e = site["call"]
            details.append("<details><summary>" + esc(e["File"] + ":" + str(e["Line"])) +
                           "</summary><p>Caller: <code>" + esc(e["From"]) + "</code></p><pre>" + esc(site["source"]) + "</pre></details>")
        rows.append("<details><summary>" + esc(label) + " (" + str(len(entries)) + " sites)</summary><p>" +
                    esc(entries[0]["meaning"]) + "</p>" + "".join(details) + "</details>")
    primary = ("<p>Arrows identify which source files call construction APIs, not execution order. " +
               f"{omitted_groups} groups and {omitted_links} relationships omitted from the compact view.</p>" +
               svg(construction, "construction")) if construction else (
               "<p>No recognized typed construction calls. The fallback view shows imports, not a business workflow.</p>" +
               svg(overview, "overview"))
    review = []
    for row in data["findings"] + data["review"]:
        review.append("<li>" + esc(f'{row["Rule"]}: {row["File"]}:{row["Line"]} — {row["Symbol"]}: {row["Evidence"]}') +
                      "<p>" + esc(recommendation(row["Rule"])) + "</p></li>")
    doc = (
        '<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">'
        '<title>' + esc(title) + '</title><style>body{font:16px/1.5 system-ui,sans-serif;max-width:1100px;margin:auto;padding:20px;color:#182437}'
        'section{border-top:1px solid #cbd5e1;padding:16px 0}svg{max-width:100%;height:auto}pre,code{white-space:pre-wrap;overflow-wrap:anywhere}'
        'summary{cursor:pointer;overflow-wrap:anywhere}li{overflow-wrap:anywhere}details{margin:8px 0}'
        'section,details,pre{min-width:0;max-width:100%;box-sizing:border-box}svg{display:block}'
        '.architecture-mobile-note{display:none}@media(max-width:767px){.architecture-report{display:none}.architecture-mobile-note{display:block}}'
        '</style></head><body><p class="architecture-mobile-note">Architecture diagrams are desktop-only. 请使用桌面浏览器查看架构图。</p><main class="architecture-report">'
        '<h1>' + esc(title) + '</h1><p>' + esc(intro) + '</p><p>Build: <code>' + esc(json.dumps(data["build"], sort_keys=True)) + '</code></p>' +
        render_semantics(data) +
        '<section><h2>Construction API sites / 构建 API 调用位置</h2>' + primary +
        '<p>Typed API call sites below identify how code declares, submits or extends work. Expand a group for caller and source evidence. '
        'The actual generated nodes and dependencies require inspecting planner inputs and results; no runtime data is collected.</p>' +
        ("".join(rows) or "<p>No recognized typed construction calls; inspect the source and unresolved calls.</p>") + '</section>' +
        ('<section><details><summary>Example dependencies / 示例依赖</summary><p>Arrows mean imports, not execution order.</p>' + svg(overview, "overview") + '</details></section>' if construction else '') +
        '<section><details><summary>Source call graph / 源码调用图</summary><p>' + esc(limits) + '</p><p>Dashed edges are possible interface dispatch.</p>' + svg(flow, "callflow") + '</details></section>'
        '<section><h2>Review candidates / 优化审查</h2><p>Complexity and structural warnings are not proof of bugs. Prefer separating planning from validation and execution only where evidence supports it; preserve failure, identity and recovery semantics.</p>'
        '<p>' + str(len(review)) + ' findings; ' + str(len(data["unresolved"])) + ' unresolved call sites.</p><details><summary>Source evidence</summary><ul>' +
        "".join(review[:40]) + '</ul></details><p>All findings and call sites are in architecture.json.</p></section></main></body></html>\n'
    )
    md = ["# " + title, "", intro, "", limits, "", "Open architecture.html for rendered graphs.", "", "## Construction sites"]
    for site in sites:
        e = site["call"]
        md.append(f'- {e["To"]} — {e["File"]}:{e["Line"]}: {site["meaning"]}')
    md += ["", "## Typed business declarations and configuration"]
    for site in data.get("semantics") or []:
        md.append(f'- {site["Kind"]}: {site["Identity"]} — {semantic_caption(site)}')
        for node in site.get("Nodes") or []:
            md.append(f'  - {node["Name"]}: {node["Kind"]}, Next={node["Next"] if node["NextKnown"] else "unknown"}')
        for field in site.get("Fields") or []:
            md.append("  - " + field["Name"] + ": " + field["Expression"].replace("\n", " ") + (" …" if field["Truncated"] else ""))
    md += ["", "## Review candidates", "Warnings require human review; they are not proof of business errors."]
    for row in data["findings"] + data["review"]:
        md.append(f'- {row["Rule"]}: {row["File"]}:{row["Line"]} — {row["Evidence"]}')
    outputs = {"architecture.html": doc.encode("utf-8"), "architecture.md": ("\n".join(md)+"\n").encode("utf-8"),
               "architecture.json": (json.dumps(data, ensure_ascii=False, sort_keys=True, indent=2)+"\n").encode("utf-8"),
               "architecture.overview.dot": overview.encode("utf-8"), "architecture.callflow.dot": flow.encode("utf-8")}
    # Always write this output; a fallback is explicit in HTML when no API
    # was recognized. No stale file remains from an earlier generation.
    outputs["architecture.construction.dot"] = (construction or overview).encode("utf-8")
    return outputs

def generate(report, root, output, names):
    for name in names:
        files = render(scoped_report(report, root, name))
        folder = output / name / "architecture"
        folder.mkdir(parents=True, exist_ok=True)
        for filename, data in sorted(files.items()):
            (folder / filename).write_bytes(data)
        print("Generated " + str(folder / "architecture.html"))

def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--example", help="one indexed example; default all")
    parser.add_argument("--report", type=Path, help="existing typed audit JSON (CI reuse)")
    parser.add_argument("--output-root", type=Path, default=ROOT / "examples")
    args = parser.parse_args()
    if shutil.which("dot") is None:
        parser.error("Graphviz dot is required (Ubuntu/WSL: sudo apt install graphviz)")
    if not args.report and shutil.which("go") is None:
        parser.error("Go toolchain is required when --report is not supplied")
    names = example_names(ROOT)
    if args.example:
        if args.example not in names:
            parser.error("unknown indexed example")
        names = [args.example]
    if args.report:
        generate(json.loads(args.report.read_text(encoding="utf-8")), ROOT, args.output_root, names)
    else:
        with tempfile.TemporaryDirectory() as temp:
            prefix = Path(temp) / "audit"
            env = dict(os.environ)
            # The repository's x/tools importer must match the compiler export format.
            baseline = re.search(r"^go ([0-9.]+)$", (ROOT / "go.mod").read_text(), re.M)[1]
            env.setdefault("GOTOOLCHAIN", "go" + baseline)
            subprocess.run(["go", "run", "./tools/architecture-audit", "-root", ".", "-output", str(prefix)], cwd=ROOT, env=env, check=True)
            generate(json.loads(prefix.with_suffix(".json").read_text(encoding="utf-8")), ROOT, args.output_root, names)

if __name__ == "__main__":
    main()
