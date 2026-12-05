"""Report paired results; never silently average absent or failed samples."""
import json
import re
import statistics
import sys
from collections import defaultdict
from pathlib import Path

root = Path(sys.argv[1])
groups = defaultdict(dict)
latency = defaultdict(dict)
for path in sorted(root.glob("*.log")):
    lines = path.read_text().splitlines()
    if not lines:
        continue
    match = re.search(r"backend=(\S+) variant=(\S+) round=(\d+)", lines[0])
    if not match:
        continue
    backend, variant, round_no = match.groups()
    if any(re.search(r"(^|\s)FAIL($|\s)|--- FAIL:", line) for line in lines):
        print(f"**Failed sample:** {backend}/{variant}/{round_no}")
        continue
    for line in lines:
        if "SCENARIO_REPORT " in line:
            fields = dict(re.findall(r"(\w+)=([^\s]+)", line.split("SCENARIO_REPORT ", 1)[1]))
            qps = fields.get("jobs_per_second", fields.get("sessions_per_second"))
            if qps:
                groups[(backend, fields["scenario"], variant)][round_no] = float(qps)
        if "LOAD_REPORT {" in line:
            data = json.loads(line.split("LOAD_REPORT ", 1)[1])
            if data["target_jobs_per_second"] == 5000:
                groups[(backend, "redis-5000", variant)][round_no] = data["completed_per_second_including_drain"]
                latency[(backend, "redis-5000", variant)][round_no] = data["p99_ms"]

def report(values, title, unit):
    print(f"\n### {title}\n")
    print(f"| Backend | Scenario | Variant | Round 1 | Round 2 | Median ({unit}) | Paired vs base |")
    print("|---|---|---|---:|---:|---:|---:|")
    for key, samples in sorted(values.items()):
        backend, scenario, variant = key
        baseline = values.get((backend, scenario, "base"), {})
        pairs = [100*(samples[r]/baseline[r]-1) for r in sorted(samples.keys() & baseline.keys()) if baseline[r]>0]
        med = f"{statistics.median(samples.values()):.2f}" if len(samples)==2 else "incomplete"
        delta = f"{statistics.median(pairs):+.1f}%" if len(pairs)==2 else "incomplete"
        print(f"| {backend} | {scenario} | {variant} | {samples.get('1', float('nan')):.2f} | {samples.get('2', float('nan')):.2f} | {med} | {delta} |")
report(groups, "Throughput", "jobs or sessions/s")
report(latency, "Redis P99 (lower is better)", "ms")
if not groups:
    print("\nNo complete throughput samples were collected.")
