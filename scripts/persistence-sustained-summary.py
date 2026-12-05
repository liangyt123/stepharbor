"""Compare paired sustained samples. Missing/failed samples never pass."""
import json
import re
import statistics
import sys
from pathlib import Path

root = Path(sys.argv[1])
data = {}
routes = {}
for path in sorted(root.glob("*.log")):
    lines = path.read_text().splitlines()
    if not lines:
        continue
    m = re.search(r"backend=(\S+) variant=(\S+) round=(\d+)", lines[0])
    if not m:
        continue
    backend, mode, rep = m.groups()
    if any(re.search(r"(^|\s)FAIL($|\s)|--- FAIL:", line) for line in lines):
        print(f"**Failed:** {backend}/{mode}/{rep}")
        continue
    for line in lines:
        if "SUSTAINED_REPORT " in line:
            d = json.loads(line.split("SUSTAINED_REPORT ", 1)[1])
            data[backend, mode, d["phase"], rep] = d
        if "ROUTE_REPORT " in line:
            fields = dict(re.findall(r"(\w+)=([^\s]+)", line.split("ROUTE_REPORT ", 1)[1]))
            k = backend, mode, rep, fields["op"]
            r = routes.setdefault(k, {"items": 0, "min": 1000000, "max": 0})
            r["items"] += int(fields["items"])
            r["min"] = min(r["min"], int(fields["min_capacity"]))
            r["max"] = max(r["max"], int(fields["max_capacity"]))
print("### Agent Harness sustained load\n")
print("| Backend | Phase | Mode | Median jobs/s | Median P95 ms | Median P99 ms |")
print("|---|---|---|---:|---:|---:|")
backends = sorted({k[0] for k in data})
for backend in backends:
    for phase in ("low", "high", "recovery"):
        for mode in ("auto", "direct", "batch"):
            samples = [data.get((backend, mode, phase, rep)) for rep in ("1", "2")]
            if any(s is None for s in samples):
                print(f"| {backend} | {phase} | {mode} | incomplete | — | — |")
                continue
            med = [statistics.median(s[k] for s in samples) for k in ("jobs_per_second", "p95_ms", "p99_ms")]
            print(f"| {backend} | {phase} | {mode} | {med[0]:.2f} | {med[1]:.2f} | {med[2]:.2f} |")
print("\n### Auto relative to the best fixed mode (paired per round)\n")
print("| Backend | Phase | Auto / best fixed throughput | Auto P99 / fastest fixed P99 |")
print("|---|---|---:|---:|")
for backend in backends:
    for phase in ("low", "high", "recovery"):
        ratios, tails = [], []
        for rep in ("1", "2"):
            a,d,b = [data.get((backend, mode, phase, rep)) for mode in ("auto","direct","batch")]
            if a is None or d is None or b is None:
                continue
            ratios.append(100*a["jobs_per_second"]/max(d["jobs_per_second"],b["jobs_per_second"]))
            tails.append(100*a["p99_ms"]/min(d["p99_ms"],b["p99_ms"]))
        if len(ratios) == 2:
            print(f"| {backend} | {phase} | {statistics.median(ratios):.1f}% | {statistics.median(tails):.1f}% |")
        else:
            print(f"| {backend} | {phase} | incomplete | incomplete |")
print("\n### Observed Auto dispatch routes and collection bounds\n")
print("| Backend | Round | Route | Items | Min capacity | Max capacity |")
print("|---|---:|---|---:|---:|---:|")
for (backend,mode,rep,op), r in sorted(routes.items()):
    if mode == "auto":
        print(f"| {backend} | {rep} | {op} | {r['items']} | {r['min']} | {r['max']} |")
print("\nDirect Apply includes mandatory isolated transitions such as Wait. Route logs are per-second dispatch observations, not proof of a particular internal policy decision. Fixed-client tests measure closed-loop throughput, not a fixed external offered QPS.")
if not backends:
    print("\nNo complete sustained samples.")
