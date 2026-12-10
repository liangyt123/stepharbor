import argparse
import csv
import json
import math
import statistics
from collections import defaultdict
from pathlib import Path

parser = argparse.ArgumentParser(description="Summarize paired benchmarks and export every timed sample")
parser.add_argument("samples", type=Path, help="directory produced by run.sh")
parser.add_argument("csv", type=Path, help="sample CSV to write")
parser.add_argument("--rounds", type=int, default=7)
args = parser.parse_args()
if args.rounds < 1:
    parser.error("--rounds must be positive")

groups = defaultdict(dict)
samples = []
for file in sorted(args.samples.glob("*.json")):
    shape, variant, trial = file.stem.split("-")
    trial = int(trial)
    payload = json.loads(file.read_text())
    timings = payload["milliseconds"]
    assert payload["shape"] == shape
    assert len(timings) == (30 if shape == "task" else 5), file
    assert all(math.isfinite(t) and t > 0 for t in timings), file
    if shape == "task":
        order = ("step", "river") if trial % 2 else ("river", "step")
    else:
        variants = ("step", "lang", "step_parallel")
        offset = (trial - 1) % len(variants)
        order = variants[offset:] + variants[:offset]
    groups[shape, variant][trial] = statistics.median(timings)
    samples.extend(
        (shape, payload["nodes"], payload["framework"], variant, trial, order.index(variant) + 1, i, elapsed)
        for i, elapsed in enumerate(timings, 1)
    )

for shape in ("chain", "fanout", "task"):
    variants = ("step", "river") if shape == "task" else ("step", "step_parallel", "lang")
    for variant in variants:
        rows = groups[shape, variant]
        assert set(rows) == set(range(1, args.rounds + 1)), (shape, variant, list(rows))
        medians = list(rows.values())
        print(f"{shape:6} {variant:13} median={statistics.median(medians):8.3f} ms"
              f"  round range={min(medians):.3f}–{max(medians):.3f} ms")
    comparator = "river" if shape == "task" else "lang"
    peer = groups[shape, comparator]
    for variant in ("step",) if shape == "task" else ("step", "step_parallel"):
        current = groups[shape, variant]
        ratio = statistics.median(peer[n] / current[n] for n in peer)
        wins = sum(peer[n] > current[n] for n in peer)
        print(f"{shape:6} {variant:13} {comparator}/{variant} paired median={ratio:.3f}x  StepHarbor wins={wins}/{args.rounds}")

assert len(samples) == args.rounds * 90, len(samples)
with args.csv.open("w", newline="") as output:
    writer = csv.writer(output, lineterminator="\n")
    writer.writerow(("shape", "nodes", "framework", "configuration", "round", "position", "sample", "milliseconds"))
    writer.writerows(samples)
