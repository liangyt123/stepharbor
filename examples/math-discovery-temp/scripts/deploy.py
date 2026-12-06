"""Prepare the shared local services and publish a checked temp report."""
import argparse
import json
import os
import re
import sys
import tempfile
from pathlib import Path

EXAMPLE = Path(__file__).resolve().parents[1]
ORIGINAL = EXAMPLE.parent / "math-discovery"
sys.path.insert(0, str(ORIGINAL / "scripts"))
import bootstrap as shared


def arguments(argv=None):
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("mode", choices=("coverage", "fixed", "discover", "explore", "draft", "proof"))
    p.add_argument("id")
    p.add_argument("--topic")
    p.add_argument("--theorem-file", type=Path)
    p.add_argument("--offline", action="store_true")
    p.add_argument("--resume", action="store_true")
    p.add_argument("--rounds", type=int, choices=range(1, 9), default=3)
    p.add_argument("--budget", type=int, choices=range(1, 25), default=9)
    p.add_argument("--rank", action="store_true")
    p.add_argument("--vector-memory", action="store_true")
    p.add_argument("--lean-copilot", action="store_true", help="use a separately prepared LeanCopilot project; no implicit download")
    p.add_argument("--jev", action="store_true")
    p.add_argument("--polynomial-lean", action="store_true")
    p.add_argument("--lean-session", action="store_true")
    a = p.parse_args(argv)
    if not re.fullmatch(r"[a-z0-9_-]{1,128}", a.id):
        p.error("invalid run ID")
    if bool(a.topic) != (a.mode in ("discover", "explore", "draft")) or bool(a.theorem_file) != (a.mode == "proof"):
        p.error("provide a topic for discover/explore/draft or a theorem file for proof")
    if a.theorem_file:
        a.theorem_file = a.theorem_file.resolve()
        if not a.theorem_file.is_file():
            p.error("theorem file not found")
    if a.mode == "draft" and (a.offline or a.resume):
        p.error("draft requires online inference and a new ID")
    if a.rank and (a.offline or a.mode not in ("coverage", "fixed")) or a.jev and (a.offline or a.mode != "coverage"):
        p.error("rank requires online benchmark; JevAny requires online coverage")
    if (a.vector_memory or a.lean_copilot) and (a.offline or a.mode not in ("coverage", "fixed")):
        p.error("vector memory and LeanCopilot require online benchmark")
    if a.lean_copilot:
        a.polynomial_lean = True
    if a.polynomial_lean and (a.offline or a.mode not in ("coverage", "fixed")) or a.lean_session and (a.offline or a.mode not in ("discover", "proof")):
        p.error("invalid Lean options")
    return a


def needs_lean(a):
    return a.mode in ("discover", "proof") or a.polynomial_lean


def prepare(a, env):
    # Do not pull an embedding model or start vector storage implicitly.
    env[shared.MEMORY_ENV] = "required" if a.vector_memory else "off"
    profile = "offline" if a.offline else "jev" if a.jev else "research" if needs_lean(a) and not a.lean_copilot else "online"
    shared.prepare(profile, env)
    if a.lean_copilot:
        env["PATH"] = str(Path.home() / ".elan" / "bin") + os.pathsep + env.get("PATH", "")
        project = ORIGINAL / "lean-copilot"
        if not (project / "lake-manifest.json").is_file():
            raise RuntimeError("LeanCopilot project must already be prepared; no extra model was downloaded")
        if shared.WINDOWS:
            library = project / ".lake" / "packages" / "LeanCopilot" / ".lake" / "build" / "lib"
            env["PATH"] = str(library) + os.pathsep + env["PATH"]
    if a.jev and needs_lean(a) and not a.lean_copilot:
        shared.prepare_lean(env, "research")


def run_args(a, env, output):
    cmd = ["go", "run", "./examples/math-discovery-temp", "-db", output / "research.db", "-id", a.id, "-model", shared.selected_model(env), "-rounds", str(a.rounds), "-budget", str(a.budget)]
    if not a.offline:
        cmd += ["-endpoint", env[shared.OLLAMA].rstrip("/") + "/api/generate"]
    if a.mode in ("coverage", "fixed"):
        cmd += ["-benchmark", a.mode]
    elif a.mode == "proof":
        cmd += ["-theorem-file", a.theorem_file]
    else:
        cmd += [{"discover": "-topic", "explore": "-explore-topic", "draft": "-formalize-topic"}[a.mode], a.topic]
    if needs_lean(a) and not a.offline:
        cmd += ["-lean-project", ORIGINAL / ("lean-copilot" if a.lean_copilot else "lean")]
    for name, enabled in (("offline", a.offline), ("resume", a.resume), ("rank", a.rank), ("polynomial-lean", a.polynomial_lean), ("lean-session", a.lean_session)):
        if enabled:
            cmd.append("-" + name)
    if a.jev:
        cmd += ["-jev-url", env[shared.JEV]]
    if a.vector_memory:
        cmd += ["-vector-url", env[shared.QDRANT]]
    if a.lean_copilot:
        cmd.append("-lean-copilot")
    return cmd


def publish(a, env, output):
    output.mkdir(parents=True, exist_ok=True)
    temp = None
    try:
        with tempfile.NamedTemporaryFile(dir=output, prefix=".report.", delete=False) as stream:
            temp = Path(stream.name)
            shared.execute(run_args(a, env, output), env=env, stdout=stream)
        shared.execute([sys.executable, EXAMPLE / "tools" / "check_report.py", temp], env=env)
        if a.mode == "draft":
            report = json.loads(temp.read_text(encoding="utf-8"))
            if report["Status"] == "needs-review":
                candidate = output / (a.id + ".theorem.txt")
                content = report["Draft"]["Statement"] + "\n"
                try:
                    with candidate.open("x", encoding="utf-8", newline="\n") as stream:
                        stream.write(content)
                except FileExistsError:
                    if candidate.read_text(encoding="utf-8") != content:
                        raise RuntimeError("Existing human-reviewed theorem differs; use a new ID")
                shared.log("Review the draft and assumptions before passing --theorem-file " + str(candidate))
        target = output / (a.id + ".json")
        temp.replace(target)
        return target
    finally:
        if temp and temp.exists():
            temp.unlink()


def main(argv=None):
    a = arguments(argv)
    env = dict(os.environ)
    try:
        prepare(a, env)
        print(publish(a, env, EXAMPLE / "results"))
    except (OSError, RuntimeError, ValueError, shared.subprocess.SubprocessError) as error:
        shared.log("Deployment failed: " + str(error))
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
