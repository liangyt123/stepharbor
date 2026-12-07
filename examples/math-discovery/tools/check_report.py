"""Validate math discovery report integrity and exact evidence; never replay/certify Lean."""
import hashlib
import json
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[3] / "tools"))
from math_report_checks import require, polynomial, check_arithmetic_counterexample, check_formalization

GOALS = {p + "-" + s for p in ("constant", "linear", "higher") for s in ("identity", "counterexample")}


def proof(receipt, offline):
    source = receipt["Source"]
    require(hashlib.sha256(source.encode()).hexdigest() == receipt["SourceSHA256"], "source hash mismatch")
    require(not offline or (receipt["Status"] != "proved" and receipt.get("FormalStatus") != "proved"), "offline proof claim")
    search = receipt.get("Search")
    if search:
        require(not offline and search["Status"] in ("proved", "unproved"), "invalid Copilot status")
        require(hashlib.sha256(search["Source"].encode()).hexdigest() == search["SourceSHA256"], "Copilot source hash mismatch")
        require(search["Source"].startswith("import LeanCopilot\n") and "  search_proof\n#print axioms research_goal" in search["Source"], "invalid Copilot source")
        if search["Status"] == "proved":
            require(receipt.get("FormalStatus") == "proved" and source == search["Source"], "missing Copilot proof")
        else:
            require(source != search["Source"], "missing independent fallback")
            require(search["Source"].split(" := by\n", 1)[0] == "import LeanCopilot\n" + source.split(" := by\n", 1)[0], "Copilot changed target")
    if receipt["Status"] == "proved" or receipt.get("FormalStatus") == "proved":
        require("#print axioms research_goal" in source, "missing proof target receipt")


def check_polynomial(candidate, receipt):
    a, b = (polynomial(candidate[k]) for k in ("Left", "Right"))
    r = receipt["Polynomial"]
    equal, degree = a == b, max(len(a), len(b)) - 1
    goal = ("constant" if degree == 0 else "linear" if degree == 1 else "higher") + ("-identity" if equal else "-counterexample")
    require(r["Equal"] == equal and r["Degree"] == degree and r["Goal"] == goal and receipt["Status"] == ("equal" if equal else "unequal"), "wrong polynomial result")
    if not equal:
        i = next(i for i in range(degree + 1) if (a[i] if i < len(a) else 0) != (b[i] if i < len(b) else 0))
        x = r["X"]
        require(type(x) is int and 0 <= x <= 8 and r["MismatchDegree"] == i, "bad polynomial witness")
        left, right = (sum(v * x**i for i, v in enumerate(side)) for side in (a, b))
        require(left != right and (left, right) == (r["Left"], r["Right"]), "wrong polynomial witness values")
    else:
        require(r["MismatchDegree"] == -1, "equal polynomial has mismatch")
    return goal


def check(report):
    kind = report["Kind"]
    if kind == "formalization-draft":
        return check_formalization(report)
    require(report["Novelty"] == "not-assessed", "unsupported novelty claim")
    graph, deps = report["Graph"], report["Dependencies"]
    nodes = graph["Nodes"]
    ids = {n["ID"] for n in nodes}
    require(graph["Sealed"] and graph["Terminal"] == len(nodes) == len(ids) and set(deps) == ids, "incomplete graph")
    require(all(n["Status"] == "succeeded" for n in nodes), "unsuccessful graph node")
    # Acyclic dependency closure, independent of reporting order.
    visited = set()
    while len(visited) < len(ids):
        ready = {i for i in ids - visited if set(deps[i] or []) <= visited}
        require(ready, "invalid/cyclic dependencies")
        visited |= ready
    if kind == "topic-research":
        require(report["ProofStatus"] == "unverified" and set(report["Values"]) == ids, "invalid exploration report")
        for v in report["Values"].values():
            require(0 < len(v["Text"]) <= 1500 and len(v["Checks"] or []) <= 4, "invalid exploration output")
            for r in v["Checks"] or []:
                e = r["Input"]
                require(all(type(e[k]) is int and 1 <= e[k] <= 10000 for k in ("X", "Y", "Z")) and type(e["N"]) is int and 1 <= e["N"] <= 32, "experiment bounds")
                require(r["Equal"] == (e["X"]**e["N"] + e["Y"]**e["N"] == e["Z"]**e["N"]), "incorrect experiment")
        # Independently enumerate the bounded domain; model prose is not
        # trusted as evidence. Verify all expected sweeps, not just those present.
        signatures = [(2,2,2),(2,3,4),(2,3,5),(2,3,7),(2,5,7),(3,3,4),(3,4,5),(4,4,5)]
        from math import gcd
        keys = ("fermat equation","fermat-type","fermat's last theorem","fermat last theorem","generalized fermat","generalised fermat","费马型","费马方程","费马大定理","費馬型","費馬方程","費馬大定理")
        grounded = any(key in report["Topic"].lower() for key in keys)
        if grounded:
            rounds = len(ids) // 5
            require(1 <= rounds <= 8 and len(ids) == rounds * 5, "invalid sweep rounds")
            for i in range(1, rounds+1):
                s = report["Values"][f"r{i:02d}-experiment"].get("Sweep")
                require(isinstance(s, dict), "missing systematic experiment")
                p, q, r = signatures[i-1]
                b = 256
                require((s["P"], s["Q"], s["R"], s["Bound"]) == (p,q,r,b), "invalid sweep signature or range")
                z_index = {z**r: z for z in range(1,b+1)}
                count, primitive, examples = 0, 0, []
                for x in range(1,b+1):
                    for y in range(1,b+1):
                        z = z_index.get(x**p+y**q)
                        if z is not None:
                            count += 1
                            primitive += gcd(gcd(x,y),z) == 1
                            if len(examples) < 8:
                                examples.append([x,y,z])
                require((s["Pairs"],s["Solutions"],s["Primitive"],s["Examples"] or []) == (b*b,count,primitive,examples), "incorrect sweep evidence")
        # Bind receipts to planner requests and recompute finite evidence.
        sys.path.insert(0, str(Path(__file__).resolve().parents[3] / "plugins" / "sage"))
        from evidence import validate as validate_sage, verify as verify_sage
        for key, value in report["Values"].items():
            req, receipt = value.get("MathRequest"), value.get("MathEvidence")
            if req is not None:
                require(report.get("SageEnabled") is True and key.endswith("-plan") and not report["Offline"], "unexpected Sage request")
                validate_sage(req)
            if receipt is not None:
                require(report.get("SageEnabled") is True and key.endswith(("-experiment","-review")) and not report["Offline"], "unexpected Sage receipt")
                plan = report["Values"][key.split("-")[0]+"-plan"].get("MathRequest")
                require(receipt["Request"] == plan and isinstance(receipt["Engine"], str) and receipt["Engine"].startswith("SageMath version "), "unbound Sage receipt")
                verify_sage(plan, receipt["Result"])
                if key.endswith("-review"):
                    require(receipt == report["Values"][key.split("-")[0]+"-experiment"].get("MathEvidence"), "changed review evidence")
            if key.endswith("-experiment") and report.get("SageEnabled") is True:
                plan = report["Values"][key.split("-")[0]+"-plan"].get("MathRequest")
                require((plan is None) == (receipt is None), "missing or unrequested Sage experiment")
        return {"kind": kind, "nodes": len(ids)}
    state, offline = report["State"], report["Offline"]
    stats = state["Pruning"]
    fields = ("DuplicatePaths", "EligibleParents", "RepeatedDisplays", "StagnantDisplays", "DeferredParents", "DeferredOptions", "ExhaustedParents", "CycleDisplays", "SelectedParents", "BeamWidthPeak", "OfferedOptions", "SelectedOptions", "PlanningCalls")
    require(all(type(stats[k]) is int and stats[k] >= 0 for k in fields), "invalid pruning counters")
    require(stats["EligibleParents"] == stats["ExhaustedParents"] + stats["SelectedParents"] + stats["DeferredParents"], "invalid frontier accounting")
    require(stats["SelectedOptions"] <= stats["OfferedOptions"] and stats["BeamWidthPeak"] <= 6, "invalid search bounds")
    shared = state.get("SharedEvidence") or []
    require(len(shared) <= 8 and (not shared or (kind == "polynomial-benchmark" and not offline)), "invalid shared memory")
    keys = set()
    for e in shared:
        a, b = (polynomial(e["Polynomial"][k]) for k in ("Left", "Right"))
        key = "=".join(sorted(json.dumps(list(side), separators=(",", ":")) for side in (a, b)))
        require(e["Key"] == key and e["Equal"] == (a == b) and key not in keys, "invalid remembered comparison")
        keys.add(key)
    arithmetic = state.get("ArithmeticMemory") or []
    require(len(arithmetic) <= 8 and (not arithmetic or (kind == "autonomous-discovery" and not offline)), "invalid arithmetic memory")
    keys = set()
    for row in arithmetic:
        require(isinstance(row["Key"], str) and row["Key"] not in keys, "duplicate arithmetic memory")
        keys.add(row["Key"])
        if row.get("Witness"):
            check_arithmetic_counterexample(row["Equality"], row["Witness"])
    covered, receipts = set(), set()
    for f in state["Findings"] or []:
        c, r = f["Candidate"], f["Receipt"]
        proof(r, offline)
        require(r["NodeID"] in ids and r["NodeID"] not in receipts, "invalid receipt node")
        receipts.add(r["NodeID"])
        if c.get("Parent"):
            require(c["Parent"] in (deps[r["NodeID"]] or []), "missing continuation edge")
        if c.get("Polynomial"):
            covered.add(check_polynomial(c["Polynomial"], r))
        if r.get("Counterexample"):
            require(r["Status"] == "refuted" and c.get("Equality"), "unexpected witness")
            check_arithmetic_counterexample(c["Equality"], r["Counterexample"])
        if r.get("Auxiliary"):
            aux = r["Auxiliary"]
            proof(aux, offline)
            require(aux["NodeID"] in (deps[r["NodeID"]] or []), "missing auxiliary edge")
            if aux.get("Counterexample"):
                check_arithmetic_counterexample(c["Auxiliary"], aux["Counterexample"])
            require(r["Status"] != "proved" or aux["Status"] == "proved", "unverified auxiliary proof")
    if state.get("Composition"):
        proof(state["Composition"], offline)
        require(state["Composition"]["NodeID"] == "compose" and "compose" in ids, "missing composition node")
    if report.get("Benchmark") == "coverage":
        require(set(report["MissingCoverage"] or []) == GOALS - covered, "incorrect coverage")
        require((state["Status"] == "converged") == (covered == GOALS), "false coverage convergence")
    if kind == "theorem-research":
        target = report["Statement"]
        negated = "¬ (" + target + ")"
        def certifies(f, goal, statement):
            c, r = f["Candidate"], f["Receipt"]
            return (c["Target"] == goal and c["Statement"] == statement and r["Status"] == "proved"
                    and "theorem research_goal : (" + statement + ") := by" in r["Source"])
        findings = state["Findings"] or []
        positive = any(certifies(f, "g", target) for f in findings)
        negative = any(certifies(f, "not", negated) for f in findings)
        composition = state.get("Composition")
        positive |= bool(composition and composition["Status"] == "proved" and "theorem research_goal : (" + target + ") := by" in composition["Source"])
        require(not (positive and negative), "contradictory receipts")
        expected = "proved" if positive else "refuted" if negative else "unknown"
        require(report["ProofStatus"] == expected and (not offline or expected == "unknown"), "invalid theorem verdict")
        require((state["Status"] in ("proved", "refuted")) == (expected != "unknown") and (expected == "unknown" or state["Status"] == expected), "inconsistent theorem state")
    else:
        require(report["ProofStatus"] == "unverified", "invalid proof summary")
    return {"kind": kind, "nodes": len(ids), "covered": sorted(covered), "status": state["Status"]}


if __name__ == "__main__":
    with open(sys.argv[1], encoding="utf-8-sig") as source:
        print(json.dumps(check(json.load(source)), sort_keys=True))
