"""Shared local deployment launcher for Windows, WSL, Linux and macOS."""
import argparse
import json
import os
import platform
import re
import shutil
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path

EXAMPLE = Path(__file__).resolve().parents[1]
ROOT = EXAMPLE.parents[1]
OUT = EXAMPLE / "results"
PROFILES = ("online", "offline", "lean", "copilot", "jev", "research", "discover", "discover-offline")
DEFAULT_MODEL = json.loads((EXAMPLE / "models.json").read_text(encoding="utf-8"))["model"]
MODEL_ENV = "MATH_DISCOVERY_MODEL"
MEMORY_ENV = "MATH_DISCOVERY_SHARED_MEMORY"
EMBEDDING_MODEL = "nomic-embed-text"
WINDOWS = os.name == "nt"
WSL = not WINDOWS and ("microsoft" in platform.release().lower() or "WSL_DISTRO_NAME" in os.environ)
OLLAMA = "MATH_DISCOVERY_OLLAMA_URL"
QDRANT = "MATH_DISCOVERY_QDRANT_URL"
JEV = "MATH_DISCOVERY_JEV_URL"
OPENER = urllib.request.build_opener(urllib.request.ProxyHandler({}))


def log(message):
    print(message, file=sys.stderr, flush=True)


def command(name):
    path = shutil.which(name)
    if not path:
        raise RuntimeError(f"Missing {name}; install it and make it available on PATH.")
    return path


def execute(args, *, cwd=ROOT, env=None, stdout=None, timeout=None):
    log("> " + " ".join(map(str, args)))
    subprocess.run(list(map(str, args)), cwd=cwd, env=env, stdout=stdout,
                   check=True, timeout=timeout)


def reachable(url):
    try:
        with OPENER.open(url, timeout=2) as response:
            return response.status == 200
    except (OSError, ValueError):
        return False


def wait_ready(url, seconds=45):
    end = time.monotonic() + seconds
    while time.monotonic() < end:
        if reachable(url):
            return True
        time.sleep(1)
    return False


def base_url(value):
    value = value.strip().rstrip("/")
    parsed = urllib.parse.urlsplit(value)
    if (parsed.scheme not in ("http", "https") or not parsed.hostname
            or parsed.username or parsed.password or parsed.path
            or parsed.query or parsed.fragment):
        raise RuntimeError(f"Expected a service base URL, got {value!r}")
    return value


def windows_gateway():
    if not WSL or not shutil.which("ip"):
        return None
    result = subprocess.run(["ip", "-4", "route", "show", "default"],
                            capture_output=True, text=True, check=False)
    match = re.search(r"\bvia\s+(\d+\.\d+\.\d+\.\d+)", result.stdout)
    return match.group(1) if match else None


def service_candidates(env, key, port, gateway=None):
    if env.get(key):
        return [base_url(env[key])]
    candidates = [f"http://127.0.0.1:{port}"]
    if gateway:
        candidates.append(f"http://{gateway}:{port}")
    return candidates


def first_ready(candidates, path):
    return next((url for url in candidates if reachable(url + path)), None)


def ollama_command():
    if WSL:
        return shutil.which("ollama.exe") or shutil.which("ollama")
    return shutil.which("ollama") or shutil.which("ollama.exe")


def windows_exe(binary):
    return WSL and bool(binary) and binary.lower().endswith(".exe")


def ollama_env(env, url, binary):
    result = dict(env)
    result["OLLAMA_HOST"] = url
    result["OLLAMA_NUM_PARALLEL"] = "1"
    result["OLLAMA_MAX_LOADED_MODELS"] = "1"
    if windows_exe(binary):
        # WSL only forwards named variables to Windows processes.
        names = ("OLLAMA_HOST", "OLLAMA_NUM_PARALLEL", "OLLAMA_MAX_LOADED_MODELS")
        forwarded = [item for item in result.get("WSLENV", "").split(":")
                     if item and item.split("/")[0] not in names]
        result["WSLENV"] = ":".join(forwarded + [name + "/w" for name in names])
    return result


def start_ollama(binary, env):
    OUT.mkdir(exist_ok=True)
    options = ({"creationflags": subprocess.CREATE_NEW_PROCESS_GROUP | subprocess.DETACHED_PROCESS}
               if WINDOWS else {"start_new_session": True})
    log("Starting Ollama on loopback; logs: results/ollama.log")
    with (OUT / "ollama.log").open("ab") as output:
        subprocess.Popen([binary, "serve"], cwd=ROOT,
                         env=ollama_env(env, "http://127.0.0.1:11434", binary),
                         stdin=subprocess.DEVNULL, stdout=output,
                         stderr=subprocess.STDOUT, **options)


def model_name(name):
    return name if ":" in name.rsplit("/", 1)[-1] else name + ":latest"


def installed_models(url):
    with OPENER.open(url + "/api/tags", timeout=10) as response:
        payload = json.load(response)
    return {model_name(item.get("name") or item["model"])
            for item in payload.get("models", [])}


def pull_model(url, binary, env, model):
    if binary:
        execute([binary, "pull", model], env=ollama_env(env, url, binary))
    else:
        # A reachable explicitly configured server does not require a CLI.
        log("Pulling " + model + " via Ollama API")
        request = urllib.request.Request(
            url + "/api/pull", data=json.dumps({"model": model, "stream": False}).encode(),
            headers={"Content-Type": "application/json"})
        with OPENER.open(request, timeout=3600) as response:
            result = json.load(response)
        if result.get("status") != "success":
            raise RuntimeError("Ollama pull failed: " + str(result))


def selected_model(env):
    return env.get(MODEL_ENV, "").strip() or DEFAULT_MODEL


def prepare_ollama(env, gateway):
    candidates = service_candidates(env, OLLAMA, 11434, gateway)
    binary = ollama_command()
    url = first_ready(candidates, "/api/tags")
    if not url and not env.get(OLLAMA):
        if not binary:
            raise RuntimeError("Install Ollama from https://ollama.com/download; WSL can use ollama.exe.")
        # In NAT WSL, an existing Windows loopback-only instance cannot
        # be reached from Linux. Do not start a conflicting server.
        existing_windows = False
        if windows_exe(binary):
            try:
                existing_windows = subprocess.run(
                    [binary, "list"], env=ollama_env(env, "http://127.0.0.1:11434", binary),
                    stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=10
                ).returncode == 0
            except subprocess.TimeoutExpired:
                pass
        if not existing_windows:
            start_ollama(binary, env)
            end = time.monotonic() + 30
            while not url and time.monotonic() < end:
                url = first_ready(candidates, "/api/tags")
                if not url:
                    time.sleep(1)
    if not url:
        hint = ""
        if WSL:
            hint = (" Windows Ollama on loopback may be isolated by WSL NAT. "
                    "Use WSL mirrored networking (Windows 11 22H2+) or configure a "
                    "restricted Windows listener/firewall and set " + OLLAMA +
                    " to its reachable address. See https://learn.microsoft.com/windows/wsl/networking. "
                    "No firewall or listener settings were changed.")
        raise RuntimeError("Cannot reach Ollama at " + ", ".join(candidates) + "." + hint)
    env[OLLAMA] = url
    log("Ollama: " + url + (" using " + binary if binary else " (HTTP)"))
    model = selected_model(env)
    env[MODEL_ENV] = model
    models = installed_models(url)
    if model_name(model) not in models:
        pull_model(url, binary, env, model)
        models = installed_models(url)
    else:
        log("Model already installed: " + model)
    if model_name(model) not in models:
        raise RuntimeError("Model not visible on selected Ollama: " + model)
    # Never download a second model automatically. Reuse existing embedding
    # weights only; the ordinary research workflow works without Qdrant.
    memory = env.get(MEMORY_ENV, "auto").strip().lower()
    if memory not in ("auto", "off", "required"):
        raise RuntimeError(MEMORY_ENV + " must be auto, off or required")
    available = model_name(EMBEDDING_MODEL) in models
    if memory == "required" and not available:
        raise RuntimeError("Shared memory requested but nomic-embed-text is not installed; no extra model was downloaded.")
    env[MEMORY_ENV] = "required" if available and memory != "off" else "off"
    if env[MEMORY_ENV] == "off":
        log("Shared vector memory disabled; no extra model download. SQLite research state remains enabled.")


def prepare_qdrant(env, gateway):
    candidates = service_candidates(env, QDRANT, 6333, gateway)
    url = first_ready(candidates, "/readyz")
    if not url and not env.get(QDRANT):
        docker = command("docker")
        try:
            execute([docker, "info"], stdout=subprocess.DEVNULL, timeout=15)
        except (subprocess.CalledProcessError, subprocess.TimeoutExpired):
            if not (WINDOWS or WSL):
                raise RuntimeError("Docker daemon is unavailable; start it and retry.")
            try:
                execute([docker, "desktop", "start"], timeout=120)
            except (subprocess.CalledProcessError, subprocess.TimeoutExpired):
                raise RuntimeError("Start Docker Desktop and enable WSL integration if applicable, then retry.")
        execute([docker, "compose", "-f", EXAMPLE / "compose.yaml", "up", "-d"])
        end = time.monotonic() + 45
        while not url and time.monotonic() < end:
            url = first_ready(candidates, "/readyz")
            if not url:
                time.sleep(1)
    if not url:
        raise RuntimeError("Qdrant not ready at " + ", ".join(candidates)
                           + "; check Docker and " + QDRANT)
    env[QDRANT] = url
    log("Qdrant: " + url)


def prepare_lean(env, mode):
    # Elan's user-local installation is supported without root privileges.
    elan_bin = Path.home() / ".elan" / "bin"
    env["PATH"] = str(elan_bin) + os.pathsep + env.get("PATH", "")
    lake = shutil.which("lake", path=env["PATH"])
    if not lake:
        if WINDOWS:
            execute([command("winget"), "install", "--id", "Lean.Elan", "--exact",
                     "--accept-package-agreements", "--accept-source-agreements"], env=env)
        else:
            curl = command("curl")
            with tempfile.TemporaryDirectory() as temp:
                installer = Path(temp) / "elan-init.sh"
                execute([curl, "-fsSL", "https://elan.lean-lang.org/elan-init.sh", "-o", installer])
                execute(["sh", installer, "-y", "--default-toolchain", "none", "--no-modify-path"], env=env)
        lake = shutil.which("lake", path=env["PATH"])
        if not lake:
            raise RuntimeError("Elan installed but lake not found; reopen your shell or add ~/.elan/bin to PATH.")
    project = EXAMPLE / ("lean-copilot" if mode == "copilot" else "lean")
    if mode == "copilot":
        for tool in ("git", "cmake", "git-lfs"):
            command(tool)
    # Lake selects the pinned version through the checked-in lean-toolchain.
    execute([lake, "--version"], cwd=project, env=env)
    manifest = project / "lake-manifest.json"
    if not manifest.exists():
        execute([lake, "update"], cwd=project, env=env)
    execute([lake, "exe", "cache", "get"], cwd=project, env=env)
    if mode == "copilot":
        execute([lake, "exe", "LeanCopilot/download"], cwd=project, env=env)
        execute([lake, "build", "LeanCopilot"], cwd=project, env=env)
        if WINDOWS:
            library = project / ".lake" / "packages" / "LeanCopilot" / ".lake" / "build" / "lib"
            env["PATH"] = str(library) + os.pathsep + env["PATH"]


def prepare(mode, env):
    command("go")
    if mode in ("offline", "discover-offline"):
        return
    gateway = windows_gateway()
    prepare_ollama(env, gateway)
    if env[MEMORY_ENV] == "required":
        prepare_qdrant(env, gateway)
    if mode in ("lean", "copilot", "research", "discover"):
        prepare_lean(env, mode)
    if mode == "jev":
        urls = service_candidates(env, JEV, 8008, gateway)
        url = first_ready(urls, "/openapi.json")
        if not url:
            raise RuntimeError("Start the optional JevAny service per README.md; checked " + ", ".join(urls))
        env[JEV] = url


def run_args(mode, run_id, resume, env=None, topic=None, rounds=None, theorem_file=None, max_nodes=None):
    env = env if env is not None else {}
    model = selected_model(env)
    args = ["go", "run", "./examples/math-discovery", "-adaptive", "-research-goals",
            "-rounds", "10", "-max-candidates", "32", "-timeout", "90m",
            "-id", run_id, "-db", OUT / "research.db", "-model", model, "-decision-model", model]
    if mode in ("discover", "discover-offline"):
        args = ["go", "run", "./examples/math-discovery", "-discover-topic", topic,
                "-rounds", str(rounds or 3), "-timeout", "90m",
                "-id", run_id, "-db", OUT / "research.db", "-model", model]
        if mode == "discover-offline":
            args += ["-offline"]
        else:
            args += ["-lean-project", EXAMPLE / "lean"]
        if resume:
            args += ["-resume"]
        return args
    if mode == "research" and topic:
        return ["go", "run", "./examples/math-discovery", "-formalize-topic", topic, "-model", model, "-timeout", "10m"]
    if theorem_file:
        # Up to 15 distinct recipes, three per round; two structural nodes per round.
        budget = max_nodes or 15
        args = ["go", "run", "./examples/math-discovery", "-theorem-file", theorem_file,
                "-rounds", str(rounds or 5), "-max-candidates", str(budget), "-timeout", "90m",
                "-id", run_id, "-db", OUT / "research.db", "-model", model]
        if mode == "offline":
            args += ["-offline"]
        else:
            args += ["-lean-project", EXAMPLE / "lean"]
        if resume:
            args += ["-resume"]
        return args
    if topic:
        args = ["go", "run", "./examples/math-discovery", "-topic", topic, "-rounds", str(rounds or 1),
                "-timeout", "90m", "-id", run_id, "-db", OUT / "research.db", "-model", model]
        if mode == "offline":
            args += ["-offline"]
        if resume:
            args += ["-resume"]
        return args
    if mode == "offline":
        args += ["-offline"]
    else:
        if env.get(MEMORY_ENV) == "required":
            args += ["-shared-memory"]
        if mode == "lean":
            args += ["-lean-project", EXAMPLE / "lean"]
        elif mode == "copilot":
            args += ["-lean-project", EXAMPLE / "lean-copilot", "-lean-search"]
        elif mode == "jev":
            args += ["-jev"]
    if resume:
        args += ["-resume"]
    return args


def run(mode, run_id, resume, env, topic=None, rounds=None, theorem_file=None, max_nodes=None):
    OUT.mkdir(exist_ok=True)
    target = OUT / (run_id + ".json")
    temp = None
    try:
        with tempfile.NamedTemporaryFile(dir=OUT, prefix=".report.", delete=False) as output:
            temp = Path(output.name)
            execute(run_args(mode, run_id, resume, env, topic, rounds, theorem_file, max_nodes), env=env, stdout=output)
        execute([sys.executable, EXAMPLE / "tools" / "check_report.py", temp], env=env)
        if mode == "research" and topic:
            report = json.loads(temp.read_text(encoding="utf-8"))
            if report["Status"] == "needs-review":
                statement = report["Draft"]["Statement"]
                candidate = OUT / (run_id + ".theorem.txt")
                content = statement + "\n"
                # Never overwrite a human-edited or previously approved file.
                try:
                    with candidate.open("x", encoding="utf-8", newline="\n") as stream:
                        stream.write(content)
                except FileExistsError:
                    if candidate.read_text(encoding="utf-8") != content:
                        raise RuntimeError("Existing theorem draft differs; use a new ID")
                print("Candidate (NOT verified): " + statement)
                print("Review the assumptions and limitations in the report, then explicitly pass --theorem-file " + str(candidate) + " with a new proof ID.")
        temp.replace(target)
        print("Report: " + str(target))
    finally:
        if temp and temp.exists():
            temp.unlink()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=("setup", "run"))
    parser.add_argument("mode", choices=PROFILES, nargs="?", default="online")
    parser.add_argument("run_id", nargs="?")
    parser.add_argument("--resume", action="store_true")
    parser.add_argument("--topic", help="public mathematical research question")
    parser.add_argument("--theorem-file", type=Path, help="trusted single-line Lean proposition file")
    parser.add_argument("--max-attempts", type=int, choices=range(1, 16), help="proof recipe budget (default 15)")
    parser.add_argument("--rounds", type=int, choices=range(1, 9), help="topic research rounds (default 1)")
    args = parser.parse_args()
    if args.action == "run" and not re.fullmatch(r"[a-zA-Z0-9_-]+", args.run_id or ""):
        parser.error("run requires an ID using letters, numbers, underscores or hyphens")
    if args.mode in ("discover", "discover-offline") and args.action == "run":
        if not args.topic or not args.topic.strip() or len(args.topic.strip()) > 1000 or args.theorem_file is not None or args.max_attempts is not None:
            parser.error("discover requires --topic, with optional --rounds and --resume")
    elif args.theorem_file is not None:
        if args.action != "run" or args.mode not in ("research", "offline") or args.topic is not None:
            parser.error("--theorem-file requires research/offline run and no --topic")
        args.theorem_file = args.theorem_file.resolve()
        if not args.theorem_file.is_file():
            parser.error("theorem file not found")
    elif args.mode == "research" and args.action == "run":
        if not args.topic or not args.topic.strip() or len(args.topic.strip()) > 1000:
            parser.error("research requires --topic for a draft or --theorem-file for a confirmed proposition")
        if args.resume or args.rounds is not None or args.max_attempts is not None:
            parser.error("formalization draft does not accept --resume, --rounds or --max-attempts; use these for the confirmed proof")
    elif args.max_attempts is not None:
        parser.error("--max-attempts requires --theorem-file")
    elif args.topic is not None:
        if args.action != "run" or args.mode not in ("online", "offline") or not args.topic.strip() or len(args.topic.strip()) > 1000:
            parser.error("--topic requires online/offline run and a 1–1000 character question")
    elif args.rounds is not None:
        parser.error("--rounds requires --topic")
    env = dict(os.environ)
    if args.topic or args.theorem_file or args.mode in ("research", "discover", "discover-offline"):
        env[MEMORY_ENV] = "off"
    try:
        prepare("online" if args.mode == "research" and args.topic else args.mode, env)
        if args.action == "setup":
            execute(["go", "test", "-count=1", "./examples/math-discovery"], env=env)
            log("Setup complete. The run command also prepares dependencies automatically.")
        else:
            run(args.mode, args.run_id, args.resume, env, args.topic, args.rounds, args.theorem_file, args.max_attempts)
    except (OSError, RuntimeError, ValueError, subprocess.SubprocessError) as error:
        log("Deployment failed: " + str(error))
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
