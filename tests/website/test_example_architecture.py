#!/usr/bin/env python3
"""Fast regression tests for both HTML rendering branches, without a Go audit."""
import json
from pathlib import Path
import runpy
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
GEN = runpy.run_path(str(ROOT / "scripts/generate-example-architecture.py"))
RENDER = GEN["render"]
MODULE = GEN["MODULE"]


def fixture(construction):
    path = "examples/demo/main.go"
    caller = MODULE + "/examples/demo.main"
    callee = MODULE + ".BindDAG"
    call = {"From": caller, "To": callee, "File": path, "Line": 5, "Column": 1}
    return {
        "semantics": [{
            "Kind": "workflow", "Identity": MODULE + "/src/workflow.Spec",
            "Owner": caller, "File": path, "Line": 5, "Column": 1,
            "Partial": False, "Fields": [
                {"Name": "Name", "Known": True, "Constant": "trial", "Expression": '"trial"', "Truncated": False},
                {"Name": "Version", "Known": True, "Constant": "1", "Expression": '"1"', "Truncated": False},
            ], "Nodes": [
                {"Name": "first", "Kind": "Step", "Next": ["second"], "NextKnown": True, "Handler": "return x + 1"},
                {"Name": "second", "Kind": "Async", "Next": [], "NextKnown": True, "Handler": "&workflow.Async{...}",
                 "Callbacks": [{"Name": "OnTimeout", "Identity": caller + ".timeout",
                                "Expression": "func() { recover() }",
                                "Fields": [{"Name": "ControlFlow", "Expression": "if timedOut", "Known": False,
                                            "Constant": "", "Truncated": False}]}]},
            ],
        }, {
            "Kind": "dag-construction", "Identity": MODULE + "/examples/demo.buildGraph",
            "Owner": caller, "File": path, "Line": 12, "Column": 1,
            "Partial": True, "Fields": [
                {"Name": "ReturnType", "Expression": "[]dag.Node", "Known": False, "Constant": "", "Truncated": False},
                {"Name": "Parameter[0]", "Expression": "depth int", "Known": False, "Constant": "", "Truncated": False},
                {"Name": "Accumulator", "Expression": "nodes", "Known": False, "Constant": "", "Truncated": False},
                {"Name": "ControlFlow", "Expression": "if remaining > 0", "Known": False, "Constant": "", "Truncated": False},
                {"Name": "RecursiveClosureCall", "Expression": "add(path + \"a\", remaining - 1)", "Known": False, "Constant": "", "Truncated": False},
            ],
            "Nodes": [{
                "Name": "path", "Kind": "DAG node template", "Next": [], "NextKnown": False,
                "Handler": "remaining", "Fields": [
                    {"Name": "ID", "Expression": "path", "Known": False, "Constant": "", "Truncated": False},
                    {"Name": "DependsOn", "Expression": "deps", "Known": False, "Constant": "", "Truncated": False},
                    {"Name": "Input", "Expression": "remaining", "Known": False, "Constant": "", "Truncated": False},
                ],
            }],
        }],
        "example": "demo", "module": MODULE, "build": {"GOOS": "linux"},
        "packages": [],
        "imports": [{"From": MODULE + "/examples/demo", "To": MODULE, "File": path, "Line": 2}],
        "functions": [{"ID": caller, "Locations": [{"File": path, "Line": 4}]}],
        "calls": [call] if construction else [], "candidates": [],
        "unresolved": [], "findings": [], "review": [],
        "construction": [{"call": call, "meaning": "Register graph", "source": "5: x < y"}] if construction else [],
    }


class RenderTest(unittest.TestCase):
    def test_duration_display_preserves_exact_constant(self):
        field = {"Name": "Async.Timeout", "Known": True, "Truncated": False,
                 "Constant": "120000000000", "Display": "2m0s", "Expression": "2*time.Minute"}
        self.assertEqual(GEN["semantic_field"]({"Fields": [field]}, "Async.Timeout"), "2m0s")
        table = GEN["semantic_field_table"]([field])
        self.assertIn("Async.Timeout: 2m0s", table)
        self.assertIn("120000000000", table)
        integer = dict(field, Name="Count")
        del integer["Display"]
        self.assertEqual(GEN["semantic_field"]({"Fields": [integer]}, "Count"), "120000000000")

    def test_async_callbacks_appear_in_primary_graph(self):
        data = fixture(True)
        node = data["semantics"][0]["Nodes"][1]
        node["Callbacks"] = [
            {"Name": "OnEvent", "Flow": [
                {"Kind": "if", "Text": "approved", "Then": [
                    {"Kind": "return", "Text": 'return "approved"'}]},
                {"Kind": "return", "Text": 'return "rejected"'}]},
            {"Name": "OnTimeout", "Flow": [
                {"Kind": "return", "Text": 'return "timed out"'}]},
        ]
        captured = []
        def capture(labels, edges):
            captured.append((labels, edges))
            return "dot"
        with patch.dict(GEN["semantic_views"].__globals__, {"dot_graph": capture}):
            GEN["semantic_views"](data)
        labels, edges = captured[0]
        self.assertIn(("1", "stage-1-callback-0-entry", "OnEvent handler", False), edges)
        self.assertIn(("1", "stage-1-callback-1-entry", "OnTimeout handler", False), edges)
        self.assertIn('return "approved"', labels.values())
        self.assertIn('return "rejected"', labels.values())
        self.assertIn('return "timed out"', labels.values())

    def test_business_relationships_preserve_callback_origins(self):
        data = fixture(True)
        callback = {"ID": "closure", "Kind": "function-flow", "Identity": "callback", "Owner": "callback"}
        caller = {"ID": "caller", "Kind": "function-flow", "Identity": "recommend", "Owner": "recommend"}
        call = {"ID": "call", "Kind": "matching", "Identity": "NewRanker", "Owner": "recommend",
                "Links": [{"Role": "CallbackArgument", "Target": "closure"}]}
        data["semantics"].extend([caller, callback, call])
        captured = {}
        def capture(labels, edges):
            captured.update(labels=labels, edges=edges)
            return "dot"
        with patch.dict(GEN["business_relationship_view"].__globals__, {"dot_graph": capture}):
            GEN["business_relationship_view"](data)
        self.assertIn(("caller", "closure", "CallbackArgument origin", True), captured["edges"])

    def test_termination_has_no_fallthrough(self):
        labels, edges = GEN["structured_flow_graph"]([
            {"Kind": "if", "Text": "err != nil", "Then": [
                {"Kind": "terminate", "Text": "log.Fatal(err)"}]},
            {"Kind": "statement", "Text": "continueBusiness()"},
        ])
        stop = next(k for k, v in labels.items() if v.startswith("Terminate:"))
        self.assertFalse(any(a == stop for a, _, _, _ in edges))
        condition = next(k for k, v in labels.items() if v.startswith("if "))
        follow = next(k for k, v in labels.items() if v == "continueBusiness()")
        self.assertIn((condition, follow, "false", False), edges)

    def test_branch_ownership_in_actual_dot(self):
        captured = {}
        def capture(labels, edges):
            captured.update(labels=labels, edges=edges)
            return "dot"
        rows = [
            {"Kind": "if", "Text": "approved", "Line": 7,
             "Then": [{"Kind": "return", "Text": 'return "approved"', "Line": 8}]},
            {"Kind": "return", "Text": 'return "rejected"', "Line": 10},
        ]
        with patch.dict(GEN["structured_flow_dot"].__globals__, {"dot_graph": capture}):
            GEN["structured_flow_dot"](rows)
        labels = captured["labels"]
        condition = next(k for k, v in labels.items() if v.startswith("if approved"))
        yes = next(k for k, v in labels.items() if v.startswith('return "approved"'))
        no = next(k for k, v in labels.items() if v.startswith('return "rejected"'))
        self.assertIn((condition, yes, "true", False), captured["edges"])
        self.assertIn((condition, no, "false", False), captured["edges"])
        self.assertFalse(any(a == yes or a == no for a, _, _, _ in captured["edges"]))

    def test_both_render_paths_are_complete_and_reproducible(self):
        # Rendering logic must run even on runners without Graphviz. The
        # full generation job separately exercises the real dot executable.
        def fake_svg(dot, prefix):
            self.assertTrue(dot.startswith("digraph G {"))
            return '<svg id="' + prefix + '"></svg>'

        with patch.dict(RENDER.__globals__, {"svg": fake_svg}):
            for construction in (False, True):
                with self.subTest(construction=construction):
                    data = fixture(construction)
                    files = RENDER(data)
                    self.assertEqual(files, RENDER(data))
                    self.assertEqual(len(files), 6)
                    self.assertEqual(json.loads(files["architecture.json"]), data)
                    page = files["architecture.html"].decode()
                    self.assertTrue(page.endswith("</body></html>\n"))
                    self.assertIn('class="architecture-mobile-note"', page)
                    self.assertIn('class="architecture-report"', page)
                    self.assertIn('id="semantic-0"', page)
                    self.assertIn("trial@1", page)
                    self.assertIn('id="site-0"', page)
                    self.assertIn("Declared Next: second", page)
                    self.assertIn("OnTimeout callback", page)
                    self.assertIn("func() { recover() }", page)
                    self.assertIn("Dynamic construction logic / 动态构图逻辑", page)
                    self.assertIn("if remaining &gt; 0", page)
                    self.assertIn("add(path + &quot;a&quot;, remaining - 1)", page)
                    self.assertIn("依赖关系", page)
                    self.assertIn("不绘制未经证明的固定边", page)
                    self.assertIn("Cache: no explicit typed cache", page)
                    self.assertIn('id="callflow"', page)
                    self.assertIn('id="overview"', page)
                    if construction:
                        self.assertIn('id="construction"', page)
                        self.assertIn("x &lt; y", page)
                        self.assertIn("BindDAG", page)
                        self.assertIn("Example dependencies", page)
                    else:
                        self.assertNotIn('id="construction"', page)
                        self.assertIn("fallback view", page)


if __name__ == "__main__":
    unittest.main()
