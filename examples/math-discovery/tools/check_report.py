"""Independently validate the public polynomial benchmark report.

Uses only Python's standard library. Does not replay Lean proofs and does not
certify novelty, model quality, or the correctness of the orchestration engine.
"""
import hashlib
import json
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
    prior = {checked(e)[0] for e in report.get("SharedEvidence") or []}
    if "PriorKnown" in report:
        require(report["PriorKnown"] == len(prior & seen), "known count mismatch")
        require(report["NewToSnapshot"] == len(seen - prior), "snapshot count mismatch")
    return {"checked": len(seen), "rounds": report["Rounds"],
            "issued": report.get("Issued", 0), "coverage_categories": len(covered),
            "proof_receipts": dict(proof_counts), "known_in_snapshot": len(prior & seen),
            "new_to_snapshot": len(seen - prior), "search_status": report.get("SearchStatus", "")}


if __name__ == "__main__":
    with open(sys.argv[1], encoding="utf-8-sig") as source:
        print(json.dumps(check(json.load(source)), sort_keys=True))
