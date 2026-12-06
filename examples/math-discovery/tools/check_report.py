"""Independently validate the public polynomial benchmark report.

Uses only Python's standard library. Does not replay Lean proofs and does not
certify novelty, model quality, or the correctness of the orchestration engine.
"""
import hashlib
import json
import re
import sys
from collections import Counter

GOALS = {
    prefix + "-" + suffix
    for prefix in ("constant", "linear", "higher")
    for suffix in ("identity", "counterexample")
}


def require(condition, message):
    if not condition:
        raise ValueError(message)


def polynomial(values):
    require(isinstance(values, list) and 1 <= len(values) <= 9,
            "invalid coefficient array")
    require(all(type(v) is int and abs(v) <= 1000 for v in values),
            "invalid coefficient")
    values = list(values)
    while len(values) > 1 and values[-1] == 0:
        values.pop()
    return values


def checked(entry):
    c = entry["Candidate"]
    a, b = polynomial(c["Left"]), polynomial(c["Right"])
    equal = a == b
    require(equal == (entry["Status"] == "accepted"), "verdict disagreement")
    key = "=".join(sorted(json.dumps(v, separators=(",", ":")) for v in (a, b)))
    require(entry["Key"] == key, "candidate key disagreement")
    if not equal:
        for i in range(max(len(a), len(b))):
            x = a[i] if i < len(a) else 0
            y = b[i] if i < len(b) else 0
            if x != y:
                require(entry["Mismatch"] == {"Degree": i, "Left": x, "Right": y},
                        "incorrect coefficient mismatch")
                break
    degree = max(len(a), len(b)) - 1
    prefix = "constant" if degree == 0 else "linear" if degree == 1 else "higher"
    return key, prefix + ("-identity" if equal else "-counterexample")


def check(report):
    evidence = report.get("Evidence") or []
    seen, covered = set(), set()
    counts = Counter()
    rounds = {}
    for entry in evidence:
        status = entry["Status"]
        require(status in ("accepted", "rejected", "duplicate", "invalid"),
                "unknown evidence status")
        n = entry["Round"]
        require(type(n) is int and 1 <= n <= report["Rounds"], "invalid evidence round")
        counts[status] += 1
        rounds.setdefault(n, Counter())[status] += 1
        if status in ("accepted", "rejected"):
            key, goal = checked(entry)
            require(key not in seen, "repeated verified key")
            seen.add(key)
            covered.add(goal)
        elif status == "duplicate":
            require(entry["Key"] in seen, "duplicate without earlier evidence")
    history = report.get("History") or []
    require(len(history) == report["Rounds"], "round count mismatch")
    for name in ("Accepted", "Rejected", "Duplicates", "Invalid"):
        status = "duplicate" if name == "Duplicates" else name.lower()
        require(counts[status] == report["Total"][name], "total mismatch: " + name)
        for i, row in enumerate(history, 1):
            require(row[name] == rounds.get(i, {}).get(status, 0),
                    "history mismatch: " + name)
    require(len(seen) == report["UniqueCandidates"], "unique count mismatch")
    nodes = report.get("ResearchNodes") or []
    prior_nodes = {}
    proof_counts = Counter()
    for node in nodes:
        node_id, parent = node["ID"], node["Parent"]
        require(node_id not in prior_nodes, "duplicate branch ID")
        if parent:
            require(parent in prior_nodes and prior_nodes[parent] < node["Round"],
                    "invalid branch lineage")
        prior_nodes[node_id] = node["Round"]
        proof = node.get("Proof")
        if proof:
            require(proof["Status"] in ("proved", "refuted", "error"), "invalid proof status")
            proof_counts[proof["Status"]] += 1
            if proof["Source"]:
                digest = hashlib.sha256(proof["Source"].encode()).hexdigest()
                require(digest == proof["SourceSHA256"], "proof source hash mismatch")
            if proof["Status"] != "error":
                require(proof["Status"] == ("proved" if node["Status"] == "accepted" else "refuted")
                        and node["Status"] in ("accepted", "rejected"), "proof verdict disagreement")
    require(len(nodes) <= report.get("Issued", 0), "more completed branches than issued")
    if "ProofCounts" in report:
        require(dict(proof_counts) == report["ProofCounts"], "proof count mismatch")
    plans = report.get("ResearchPlans") or []
    if plans:
        require(len(plans) == report["Rounds"], "missing completed-round plans")
        require(all(p["Goal"] in GOALS and 1 <= p["Width"] <= 8 for p in plans),
                "invalid plan")
        require(set(report.get("MissingGoals") or []) == GOALS - covered, "coverage mismatch")
        if report["SearchStatus"] == "converged":
            require(covered == GOALS, "false convergence")
    graph = report.get("GraphNodes") or []
    if graph:
        graph_ids = set()
        expected = {}
        for i in range(1, report["Rounds"] + 1):
            plan_id, join_id = f"r{i:02d}-plan", f"r{i:02d}-join"
            previous = [f"r{i-1:02d}-join"] if i > 1 else []
            expected[plan_id] = previous
            branches = [n["ID"] for n in nodes if n["Round"] == i]
            for branch_id in branches:
                expected[branch_id] = [plan_id]
            expected[join_id] = [plan_id] + previous + branches
        if report["SearchStatus"] == "no_candidates":
            i = report["Rounds"] + 1
            expected[f"r{i:02d}-plan"] = [f"r{i-1:02d}-join"] if i > 1 else []
        require(len(graph) == len(expected), "DAG node count mismatch")
        require(len(nodes) == report["Issued"], "DAG candidate count mismatch")
        for n in graph:
            node_id = n["ID"]
            deps = n.get("DependsOn") or []
            require(node_id not in graph_ids and node_id in expected, "unexpected DAG node")
            require(n["Status"] == "succeeded", "unsuccessful DAG node in completed report")
            require(deps == expected[node_id], "DAG dependency mismatch")
            require(all(p in graph_ids for p in deps), "DAG parent not declared earlier")
            graph_ids.add(node_id)
    prior = {checked(e)[0] for e in report.get("SharedEvidence") or []}
    if "PriorKnown" in report:
        require(report["PriorKnown"] == len(prior & seen), "known count mismatch")
        require(report["NewToSnapshot"] == len(seen - prior), "snapshot count mismatch")
    return {"checked": len(seen), "rounds": report["Rounds"],
            "issued": report.get("Issued", 0), "dag_nodes": len(graph), "coverage_categories": len(covered),
            "proof_receipts": dict(proof_counts), "known_in_snapshot": len(prior & seen),
            "new_to_snapshot": len(seen - prior), "search_status": report.get("SearchStatus", "")}


def check_theorem(report):
    require(report["ProofStatus"] in ("proved", "unproved"), "invalid theorem status")
    attempts = report["Attempts"]
    require(1 <= len(attempts) + sum(bool(a.get("Auxiliary")) for a in attempts) <= 15, "invalid attempt budget")
    recipes = set()
    proved = False
    lemmas = report.get("Lemmas") or []
    require(len(lemmas) == 0 or 2 <= len(lemmas) <= 8, "invalid lemma list")
    targets = report.get("Targets") or []
    target_map = {t["ID"]: t["Statement"] for t in targets}
    require(len(target_map) == len(targets), "duplicate target ID")
    require([t["Statement"] for t in targets] == (lemmas or [report["Statement"]]), "target statements mismatch")
    require(all(t["ID"] and all(p in ("left", "right") for p in t["ID"].split("-")) for t in targets) if lemmas else list(target_map) == [""], "invalid target IDs")
    verified = {}
    prior_attempts = {}
    graph_by_id = {n["ID"]: n for n in report["GraphNodes"]}
    for a in attempts:
        target = a.get("Target", "")
        key = (target, a["Recipe"])
        require(key not in recipes, "repeated recipe for target")
        recipes.add(key)
        require(target in target_map, "invalid attempt target")
        p = a["Proof"]
        node_id = a["NodeID"]
        require(node_id in graph_by_id and node_id not in prior_attempts, "invalid attempt node")
        prefix, sep, action = a["Recipe"].rpartition("/")
        predecessor = a.get("ContinuationOf", "")
        if sep:
            require(len(a["Recipe"].split("/")) <= 4, "proof path too long")
            old = prior_attempts.get(predecessor)
            kind, colon, name = action.partition(":")
            if colon:
                require(kind in ("apply", "exact") and len(name) <= 160
                        and re.fullmatch(r"[A-Za-z_][A-Za-z0-9_']*(?:\.[A-Za-z_][A-Za-z0-9_']*)*", name)
                        and old is not None and name in (old["Proof"].get("Premises") or [])[:8],
                        "unretrieved or invalid premise")
            else:
                require(action in ("simp", "omega", "ring", "norm_num", "assumption", "rfl", "intro", "constructor",
                                   "exact_search", "aesop", "linarith", "nlinarith"), "unsupported continuation action")
            require(old is not None and old["Recipe"] == prefix and old.get("Target", "") == target
                    and old["Proof"]["Status"] == "error" and old["Proof"].get("RemainingGoals"),
                    "invalid continuation receipt")
            require(predecessor in (graph_by_id[node_id].get("DependsOn") or []), "missing continuation dependency")
        else:
            require(not predecessor, "unexpected predecessor")
        prior_attempts[node_id] = a
        require(p["Status"] in ("proved", "error"), "invalid proof receipt")
        require(hashlib.sha256(p["Source"].encode()).hexdigest() == p["SourceSHA256"], "source hash mismatch")
        goal = target_map[target]
        auxiliary = a.get("Auxiliary")
        if auxiliary:
            require(not target and not predecessor and a["Recipe"].startswith("auxiliary:"), "invalid auxiliary attempt")
            memory_id = auxiliary.get("MemoryID", "")
            if memory_id:
                matches = [m["Auxiliary"] for m in (report.get("Memory") or [])
                           if m.get("Auxiliary") and m["Auxiliary"]["ID"] == memory_id and m["Proved"]]
                require(len(matches) == 1 and matches[0]["Proposal"] == auxiliary["Proposal"], "unknown remembered auxiliary")
            lemma = auxiliary["Proof"]
            lemma_node = auxiliary["NodeID"]
            require(lemma_node in graph_by_id and lemma_node in (graph_by_id[node_id].get("DependsOn") or []), "missing auxiliary dependency")
            require(lemma["Status"] in ("proved", "error") and hashlib.sha256(lemma["Source"].encode()).hexdigest() == lemma["SourceSHA256"], "invalid auxiliary receipt")
            if lemma.get("Counterexample"):
                require(lemma["Status"] == "error" and lemma["Backend"] == "counterexample", "invalid auxiliary counterexample")
                check_arithmetic_counterexample(auxiliary["Proposal"], lemma["Counterexample"])
            if lemma["Status"] != "proved":
                require(p["Status"] == "error" and p["Backend"] == "not-run" and not p["Source"], "unverified auxiliary used")
            else:
                require("theorem research_aux : (" in p["Source"] and "have h_research_aux := research_aux" in p["Source"], "missing replayed auxiliary")
                require("theorem research_goal : (" + goal + ") := by" in p["Source"], "changed proposition")
        else:
            require(not a["Recipe"].startswith("auxiliary:"), "missing auxiliary receipt")
            require("theorem research_goal : (" + goal + ") := by" in p["Source"], "changed proposition")
        if p["Status"] == "proved":
            if target:
                verified[target] = a["NodeID"]
            else:
                proved = True
    composition = report.get("Composition")
    if composition:
        require(len(lemmas) >= 2 and set(verified) == set(target_map), "missing verified lemmas")
        require(composition["Status"] in ("proved", "error"), "invalid composition status")
        require(hashlib.sha256(composition["Source"].encode()).hexdigest() == composition["SourceSHA256"], "composition hash mismatch")
        require("theorem research_goal : (" + report["Statement"] + ") := by" in composition["Source"], "changed final proposition")
        require("exact And.intro " in composition["Source"], "missing composition")
        for target, statement in target_map.items():
            require("theorem research_" + target.replace("-", "_") + " : (" + statement + ") := by" in composition["Source"], "missing leaf proof")
        compose = next((n for n in report["GraphNodes"] if n["ID"] == "compose"), None)
        require(compose is not None and all(v in compose["DependsOn"] for v in verified.values()), "missing composition dependencies")
        proved = composition["Status"] == "proved"
    require((report["ProofStatus"] == "proved") == proved, "proof status mismatch")
    require(not report["Offline"] or not proved, "offline proof claim")
    seen = set()
    for n in report["GraphNodes"]:
        require(n["ID"] not in seen and n["Status"] == "succeeded", "invalid theorem node")
        require(all(p in seen for p in n.get("DependsOn") or []), "invalid theorem dependency")
        seen.add(n["ID"])
    pruning = report.get("Pruning") or {}
    if "PlanningCalls" in pruning:
        require(all(type(v) is int and v >= 0 for v in pruning.values()), "invalid pruning metrics")
        require(pruning["BeamWidthPeak"] <= 6 and pruning["SelectedOptions"] <= pruning["OfferedOptions"], "invalid frontier metrics")
        require(pruning["SelectedParents"] + pruning["DeferredParents"] + pruning["ExhaustedParents"] == pruning["EligibleParents"], "inconsistent parent metrics")
        require(pruning["SelectedOptions"] == sum(not a.get("Auxiliary") for a in attempts), "inconsistent selected proof count")
    return {"kind": report["Kind"], "attempts": len(attempts), "proof_status": report["ProofStatus"], "pruning": pruning}


def check_topic(report):
    require(report["Kind"] == "topic-research" and report["ProofStatus"] == "unverified",
            "topic research cannot certify a theorem")
    rounds = report["Rounds"]
    require(type(rounds) is int and 1 <= rounds <= 8, "invalid topic rounds")
    require(isinstance(report["Topic"], str) and 1 <= len(report["Topic"]) <= 1000, "invalid topic")
    expected = []
    previous = []
    for i in range(1, rounds + 1):
        prefix = f"r{i:02d}-"
        plan = prefix + "plan"
        expected.append((plan, "plan", i, previous))
        branches = []
        for role in ("background", "approach", "experiment"):
            node = prefix + role
            expected.append((node, role, i, [plan]))
            branches.append(node)
        review = prefix + "review"
        expected.append((review, "review", i, [plan] + branches))
        previous = [review]
    require(len(report["Nodes"]) == len(expected), "topic DAG node count")
    count = 0
    for node, (node_id, role, round_no, deps) in zip(report["Nodes"], expected):
        require((node["ID"], node["Role"], node["Round"], node.get("DependsOn") or []) ==
                (node_id, role, round_no, deps), "topic DAG dependency mismatch")
        output = node["Output"]
        require(isinstance(output["Text"], str) and 1 <= len(output["Text"]) <= 1500, "invalid topic output")
        checks = output.get("Checks") or []
        require(len(checks) <= 4, "too many experiments")
        for check in checks:
            e = check["Input"]
            require(all(type(e[k]) is int and 1 <= e[k] <= 10000 for k in ("X", "Y", "Z"))
                    and type(e["N"]) is int and 1 <= e["N"] <= 32, "experiment outside bounds")
            require(type(check["Equal"]) is bool and check["Equal"] ==
                    (e["X"] ** e["N"] + e["Y"] ** e["N"] == e["Z"] ** e["N"]), "wrong experiment verdict")
            count += 1
    return {"kind": report["Kind"], "rounds": rounds, "nodes": len(expected),
            "finite_checks": count, "proof_status": report["ProofStatus"]}


def check_formalization(report):
    require(report["ProofStatus"] == "unverified", "draft cannot certify a theorem")
    require(report["Status"] in ("needs-review", "unsupported"), "invalid draft status")
    require(isinstance(report["Topic"], str) and 1 <= len(report["Topic"]) <= 1000, "invalid question")
    draft = report["Draft"]
    require(isinstance(draft["Explanation"], str) and 1 <= len(draft["Explanation"]) <= 1500, "invalid explanation")
    for field in ("Assumptions", "Limitations"):
        values = draft.get(field) or []
        require(isinstance(values, list) and len(values) <= 8 and all(isinstance(v, str) and 1 <= len(v) <= 300 for v in values), "invalid draft metadata")
    statement = draft["Statement"]
    if report["Status"] == "needs-review":
        require(isinstance(statement, str) and 1 <= len(statement.encode()) <= 4096 and "\n" not in statement and "\r" not in statement, "invalid candidate")
        require(hashlib.sha256(statement.encode()).hexdigest() == report["StatementSHA256"], "candidate hash mismatch")
    else:
        require(statement == "" and report["StatementSHA256"] == "", "unsupported draft contains candidate")
    return {"kind": report["Kind"], "status": report["Status"], "proof_status": report["ProofStatus"]}


def check_arithmetic_counterexample(proposal, witness):
    # Independent exact evaluator for the bounded expression grammar.
    import ast
    require(proposal["Domain"] in ("Int", "Nat"), "invalid domain")
    x, y = witness["X"], witness["Y"]
    require(type(x) is int and type(y) is int and abs(x) <= 5 and abs(y) <= 5, "invalid witness")
    nat = proposal["Domain"] == "Nat"
    require(not nat or min(x, y) >= 0, "negative Nat witness")
    def evaluate(node):
        if isinstance(node, ast.Name) and node.id in ("x", "y"):
            return x if node.id == "x" else y
        if isinstance(node, ast.Constant) and type(node.value) is int and 0 <= node.value <= 1000:
            return node.value
        if isinstance(node, ast.BinOp) and isinstance(node.op, (ast.Add, ast.Sub, ast.Mult)):
            a, b = evaluate(node.left), evaluate(node.right)
            result = a + b if isinstance(node.op, ast.Add) else a * b if isinstance(node.op, ast.Mult) else max(0, a-b) if nat else a-b
        elif isinstance(node, ast.Call) and isinstance(node.func, ast.Name) and node.func.id == "pow" and len(node.args) == 2 and not node.keywords:
            require(isinstance(node.args[1], ast.Constant) and type(node.args[1].value) is int and 0 <= node.args[1].value <= 8, "invalid power")
            base, exponent = evaluate(node.args[0]), node.args[1].value
            require(base.bit_length() * exponent <= 4096, "oversized witness")
            result = base ** exponent
        else:
            raise ValueError("unsupported arithmetic witness")
        require(result.bit_length() <= 4096, "oversized witness")
        return result
    # Go accepts decimal literals with leading zeros which it renders
    # using decimal values. Normalize them for Python's AST parser.
    def expression(text):
        require(isinstance(text, str) and len(text) <= 200, "invalid expression")
        normalized = re.sub(r"\b0+(\d+)\b", lambda m: str(int(m.group(0))), text)
        return evaluate(ast.parse(normalized.strip(), mode="eval").body)
    a, b = expression(proposal["Left"]), expression(proposal["Right"])
    require(a != b and str(a) == witness["Left"] and str(b) == witness["Right"], "incorrect counterexample")


def check_discovery(report):
    require(report["Novelty"] == "not-assessed", "novelty not established")
    rounds = report["Rounds"]
    require(type(rounds) is int and 1 <= rounds <= 8, "invalid discovery rounds")
    require(isinstance(report["Topic"], str) and 1 <= len(report["Topic"]) <= 1000, "invalid topic")
    require(len(report["Findings"]) == rounds and len(report["GraphNodes"]) == 2 * rounds, "incomplete discovery")
    previous = []
    statements = set()
    proved = 0
    metrics = {"Counterexamples": 0, "Duplicates": 0, "InvalidOrEmpty": 0, "ProofAttempts": 0}
    for i, finding in enumerate(report["Findings"], 1):
        plan, verify = f"r{i:02d}-propose", f"r{i:02d}-verify"
        for node, node_id, deps in zip(report["GraphNodes"][2*i-2:2*i], (plan, verify), (previous, [plan])):
            require(node["ID"] == node_id and (node.get("DependsOn") or []) == deps and node["Status"] == "succeeded", "invalid discovery topology")
        previous = [verify]
        require(finding["Round"] == i and finding["NodeID"] == verify, "invalid finding identity")
        status = finding["Status"]
        require(status in ("skipped", "unproved", "proved", "refuted"), "invalid finding status")
        if status == "skipped":
            require(not finding["Statement"] and finding["Proposal"] is None and finding["Proof"] is None, "skipped finding has evidence")
            require(finding["SkipReason"] in ("duplicate", "no-valid-proposal"), "invalid skip reason")
            metrics["Duplicates" if finding["SkipReason"] == "duplicate" else "InvalidOrEmpty"] += 1
            continue
        require(not finding["SkipReason"], "unexpected skip reason")
        statement, proof = finding["Statement"], finding["Proof"]
        require(statement not in statements and finding["Proposal"] is not None, "duplicate or missing conjecture")
        statements.add(statement)
        require(hashlib.sha256(proof["Source"].encode()).hexdigest() == proof["SourceSHA256"], "invalid proof hash")
        require("theorem research_goal : (" + statement + ") := by" in proof["Source"], "changed conjecture")
        require((status == "proved") == (proof["Status"] == "proved") and (not report["Offline"] or status != "proved"), "invalid proof claim")
        if status == "refuted":
            require(proof["Backend"] == "counterexample" and proof["Status"] == "error", "invalid counterexample receipt")
            check_arithmetic_counterexample(finding["Proposal"], proof["Counterexample"])
            metrics["Counterexamples"] += 1
        else:
            require(not proof.get("Counterexample"), "unexpected counterexample")
            metrics["ProofAttempts"] += 1
        proved += status == "proved"
    require(report["Pruning"] == metrics, "incorrect discovery pruning metrics")
    return {"kind": report["Kind"], "rounds": rounds, "proved": proved, "novelty": report["Novelty"], "pruning": metrics}


if __name__ == "__main__":
    with open(sys.argv[1], encoding="utf-8-sig") as source:
        report = json.load(source)
        kind = report.get("Kind")
        result = check_discovery(report) if kind == "autonomous-discovery" else check_formalization(report) if kind == "formalization-draft" else check_theorem(report) if kind == "theorem-research" else check_topic(report) if kind == "topic-research" else check(report)
        print(json.dumps(result, sort_keys=True))
