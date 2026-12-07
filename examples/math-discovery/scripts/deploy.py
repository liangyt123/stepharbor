"""Prepare the shared local services and publish a checked math discovery report."""
import argparse
import json
import os
import re
import shutil
import sys
import tempfile
from pathlib import Path

EXAMPLE = Path(__file__).resolve().parents[1]
import bootstrap as shared


def arguments(argv=None):
    p = argparse.ArgumentParser(description=__doc__, epilog="For external AI deployment: deploy.py mcp --help")
    p.add_argument("mode", choices=("coverage", "fixed", "discover", "explore", "draft", "proof", "research"))
    p.add_argument("id")
    p.add_argument("--topic")
    p.add_argument("--provider", choices=("ollama","openai-compatible"), default="ollama")
    p.add_argument("--endpoint", help="full chat-completions endpoint for openai-compatible")
    p.add_argument("--chat-token-field", choices=("max_tokens","max_completion_tokens"), default="max_tokens")
    p.add_argument("--model", help="primary reasoning model")
    p.add_argument("--plan-model", help="installed planning model")
    p.add_argument("--review-model", help="installed review model")
    p.add_argument("--draft-model", help="installed formalization model for research")
    p.add_argument("--quiet", action="store_true", help="disable Go progress logs")
    p.add_argument("--theorem-file", type=Path)
    p.add_argument("--offline", action="store_true")
    p.add_argument("--resume", action="store_true")
    p.add_argument("--workers", type=int, choices=range(1,17), default=3, help="parallel DAG workers")
    p.add_argument("--gpu-parallel", type=int, choices=range(1,9), default=1, help="shared GPU request limit")
    p.add_argument("--lean-parallel", type=int, choices=range(1,9), default=2, help="Lean verification limit")
    p.add_argument("--rounds", type=int, choices=range(1, 9), default=3)
    p.add_argument("--budget", type=int, choices=range(1, 25), default=9)
    p.add_argument("--sage", action="store_true", help="use installed SageMath for bounded experiments in explore/research")
    p.add_argument("--rank", action="store_true")
    p.add_argument("--vector-memory", action="store_true")
    p.add_argument("--lean-copilot", action="store_true", help="use a separately prepared LeanCopilot project; no implicit download")
    p.add_argument("--jev", action="store_true")
    p.add_argument("--polynomial-lean", action="store_true")
    p.add_argument("--lean-session", action="store_true")
    a = p.parse_args(argv)
    if not re.fullmatch(r"[a-z0-9_-]{1,128}", a.id):
        p.error("invalid run ID")
    if bool(a.topic) != (a.mode in ("discover", "explore", "draft", "research")) or bool(a.theorem_file) != (a.mode == "proof"):
        p.error("provide a topic for research/discover/explore/draft or a theorem file for proof")
    if (a.plan_model or a.review_model) and a.mode not in ("explore", "research"):
        p.error("role models require explore or research")
    if a.draft_model and a.mode != "research":
        p.error("draft model requires research")
    if a.mode == "research" and (a.resume or len(a.id) > 118 or not a.topic.strip() or len(a.topic) > 1000):
        p.error("research requires a new ID of at most 118 characters and a topic of 1–1000 characters")
    if a.theorem_file:
        a.theorem_file = a.theorem_file.resolve()
        if not a.theorem_file.is_file():
            p.error("theorem file not found")
    if a.mode == "draft" and (a.offline or a.resume):
        p.error("draft requires online inference and a new ID")
    if a.provider == "openai-compatible" and (a.offline or not a.endpoint or not a.model or a.vector_memory):
        p.error("openai-compatible requires online --endpoint and --model; local vector memory is not supported in this mode yet")
    if a.provider == "ollama" and a.endpoint:
        p.error("use existing Ollama environment configuration for local endpoints")
    if a.sage and (a.offline or a.mode not in ("explore", "research")):
        p.error("Sage requires online explore or research")
    if a.rank and (a.offline or a.mode not in ("coverage", "fixed")) or a.jev and (a.offline or a.mode not in ("coverage", "discover", "research", "proof")):
        p.error("rank requires online benchmark; JevAny requires online coverage or research")
    if a.vector_memory and (a.offline or a.mode not in ("coverage", "fixed", "discover", "research")) or a.lean_copilot and (a.offline or a.mode not in ("coverage", "fixed", "discover", "research", "proof")):
        p.error("vector memory requires online benchmark or research; Copilot also supports proof")
    if a.lean_copilot and a.mode in ("coverage", "fixed"):
        a.polynomial_lean = True
    if a.polynomial_lean and (a.offline or a.mode not in ("coverage", "fixed")) or a.lean_session and (a.offline or a.mode not in ("discover", "proof", "research")):
        p.error("invalid Lean options")
    return a


def needs_lean(a):
    return a.mode in ("discover", "proof", "research") or a.polynomial_lean


def prepare(a, env):
    if a.sage and not shutil.which("sage", path=env.get("PATH")):
        raise RuntimeError("Install SageMath in the current Linux/WSL environment first; no implicit download")
    # Do not pull an embedding model or start vector storage implicitly.
    env[shared.MEMORY_ENV] = "required" if a.vector_memory else "off"
    env["OLLAMA_NUM_PARALLEL"] = str(a.gpu_parallel)
    shared.log(f"Concurrency: workers={a.workers}, GPU={a.gpu_parallel}, Lean={a.lean_parallel}; an already running Ollama keeps its server configuration")
    profile = "offline" if a.offline else "jev" if a.jev else "research" if needs_lean(a) and not a.lean_copilot else "online"
    if a.model:
        env[shared.MODEL_ENV] = a.model
    shared.log("Preparing services: " + profile)
    if a.provider == "ollama":
        shared.prepare(profile, env)
    else:
        shared.command("go")
        if needs_lean(a) and not a.lean_copilot:
            shared.prepare_lean(env, "research")
        if a.jev:
            urls = shared.service_candidates(env, shared.JEV, 8008, shared.windows_gateway())
            url = shared.first_ready(urls, "/openapi.json")
            if not url:
                raise RuntimeError("Start optional JevAny service first")
            env[shared.JEV] = url
    extras = {m for m in (a.plan_model, a.review_model, a.draft_model) if m}
    if extras and not a.offline and a.provider == "ollama":
        models = shared.installed_models(env[shared.OLLAMA])
        missing = sorted(m for m in extras if shared.model_name(m) not in models)
        if missing:
            raise RuntimeError("Install role models explicitly: " + ", ".join(missing))
    if a.lean_copilot:
        env["PATH"] = str(Path.home() / ".elan" / "bin") + os.pathsep + env.get("PATH", "")
        project = EXAMPLE / "lean-copilot"
        if not (project / "lake-manifest.json").is_file():
            raise RuntimeError("LeanCopilot project must already be prepared; no extra model was downloaded")
        if shared.WINDOWS:
            library = project / ".lake" / "packages" / "LeanCopilot" / ".lake" / "build" / "lib"
            env["PATH"] = str(library) + os.pathsep + env["PATH"]
    if a.provider == "ollama" and a.jev and needs_lean(a) and not a.lean_copilot:
        shared.prepare_lean(env, "research")


def run_args(a, env, output):
    cmd = ["go", "run", "./examples/math-discovery", "-db", output / "research-v5.db", "-id", a.id, "-model", shared.selected_model(env), "-rounds", str(a.rounds), "-budget", str(a.budget), "-workers", str(a.workers), "-gpu-parallel", str(a.gpu_parallel), "-lean-parallel", str(a.lean_parallel)]
    if a.quiet:
        cmd.append("-progress=false")
    if a.mode == "explore":
        if a.sage:
            cmd.append("-sage")
        for flag, model in (("-plan-model", a.plan_model), ("-review-model", a.review_model)):
            if model:
                cmd += [flag, model]
    if not a.offline:
        if a.provider == "openai-compatible":
            cmd += ["-provider", a.provider, "-endpoint", a.endpoint, "-chat-token-field", a.chat_token_field]
        else:
            cmd += ["-endpoint", env[shared.OLLAMA].rstrip("/") + "/api/generate"]
    if a.mode in ("coverage", "fixed"):
        cmd += ["-benchmark", a.mode]
    elif a.mode == "proof":
        cmd += ["-theorem-file", a.theorem_file]
    else:
        cmd += [{"discover": "-topic", "explore": "-explore-topic", "draft": "-formalize-topic"}[a.mode], a.topic]
    if needs_lean(a) and not a.offline:
        cmd += ["-lean-project", EXAMPLE / ("lean-copilot" if a.lean_copilot else "lean")]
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
            shared.log("Running " + a.mode + " [" + a.id + "]; live progress on stderr")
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
        shared.log("Published checked report: " + str(target))
        return target
    finally:
        if temp and temp.exists():
            temp.unlink()


def research(a, env, output):
    """Run bounded stages; each report passes the existing independent checker."""
    import copy

    def stage(mode, topic, model=None):
        child = copy.copy(a)
        child.mode, child.id, child.topic = mode, a.id + "-" + mode, topic
        child.sage = a.sage and mode == "explore"
        child.lean_session = a.lean_session and mode == "discover"
        child.vector_memory = a.vector_memory and mode == "discover"
        child.lean_copilot = a.lean_copilot and mode == "discover"
        child.jev = a.jev and mode == "discover"
        child_env = dict(env)
        if model:
            child_env[shared.MODEL_ENV] = model
        shared.log("Research stage: " + mode + f" (vector={child.vector_memory}, jev={child.jev}, copilot={child.lean_copilot})")
        path = publish(child, child_env, output)
        return path, json.loads(path.read_text(encoding="utf-8"))

    # Never execute model-drafted Lean statements without human review.
    # Preserve the original topic; only use bounded unverified review as guidance.
    exploration, report = stage("explore", a.topic)
    sweeps = [v["Sweep"] for key, v in sorted(report["Values"].items())
              if key.endswith("-experiment") and v.get("Sweep")]
    if sweeps:
        # Every sweep was independently recomputed by the report checker.
        compact = [f"{s['P']},{s['Q']},{s['R']} bound={s['Bound']} pairs={s['Pairs']} solutions={s['Solutions']} primitive={s['Primitive']} samples={s['Examples']}" for s in sweeps]
        focus = a.topic + "\nChecked bounded power-equation sweeps (not proofs or novelty): " + "; ".join(compact)
    else:
        # No audited systematic experiment grammar for other topics yet.
        focus = a.topic
    sage_evidence = [v["MathEvidence"] for key, v in sorted(report["Values"].items())
                     if key.endswith("-experiment") and v.get("MathEvidence")]
    if sage_evidence:
        focus += "\nChecked Sage finite evidence (not proofs): " + json.dumps(sage_evidence, ensure_ascii=False, separators=(",", ":"))
    # Go's discovery topic limit is bytes, not characters.
    focus = focus.encode("utf-8")[:4000].decode("utf-8", errors="ignore")
    discovery, evidence = stage("discover", focus)
    stages = {"explore": exploration.name, "discover": discovery.name}
    found = [f for f in (evidence["State"].get("Findings") or [])
             if f["Receipt"]["Status"] == "proved"][:3]
    if not a.offline and found:
        notes = "; ".join(f["Candidate"]["Statement"] + " [proved; novelty not assessed]" for f in found)
        topic = (" ".join((a.topic + " | Checked candidate outcomes: " + notes).split()))[:1000]
        draft, _ = stage("draft", topic, a.draft_model)
        stages["draft"] = draft.name
    manifest = {"Kind": "research-pipeline", "Topic": a.topic, "Stages": stages,
                "ProofStatus": "unverified", "Novelty": "not-assessed",
                "Offline": a.offline, "Next": "online-validation" if a.offline else "human-review" if found else "no-proved-candidate"}
    target = output / (a.id + ".json")
    temp = None
    try:
        with tempfile.NamedTemporaryFile(dir=output, prefix=".pipeline.", delete=False, mode="w", encoding="utf-8") as stream:
            temp = Path(stream.name)
            json.dump(manifest, stream, ensure_ascii=False, indent=2)
        temp.replace(target)
    finally:
        if temp:
            temp.unlink(missing_ok=True)
    return target


def main(argv=None):
    argv = list(sys.argv[1:] if argv is None else argv)
    if argv and argv[0] == "mcp":
        import deploy_mcp
        return deploy_mcp.main(argv[1:])
    a = arguments(argv)
    env = dict(os.environ)
    try:
        prepare(a, env)
        print((research if a.mode == "research" else publish)(a, env, EXAMPLE / "results"))
    except (OSError, RuntimeError, ValueError, shared.subprocess.SubprocessError) as error:
        shared.log("Deployment failed: " + str(error))
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
