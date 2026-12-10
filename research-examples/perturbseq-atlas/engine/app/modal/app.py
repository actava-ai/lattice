"""Modal application: data views on a Volume and (later stages) isolated agent runners.

Run from the project root in module mode (the package must keep its ``app.*`` import path)::

    uv run modal run -m app.modal.app::build_views --names full,train
"""

from __future__ import annotations

import contextlib
from pathlib import Path

import modal

PROJECT = Path(__file__).resolve().parents[2] if modal.is_local() else Path("/root")
DATA_VOLUME_NAME = "discovery1000-data"
DATA_MOUNT = "/vol/data"
VIEWS_ROOT = f"{DATA_MOUNT}/views"
HF_CACHE = f"{DATA_MOUNT}/hf_cache"

data_volume = modal.Volume.from_name(DATA_VOLUME_NAME, create_if_missing=True, version=2)

data_image = (
    modal.Image.debian_slim(python_version="3.12")
    .uv_pip_install("duckdb>=1.1", "pyarrow>=17", "pandas>=2.2", "pyyaml>=6", "huggingface_hub>=0.25", "hf_xet")
    .env({"D1K_REFERENCE_REPO": "/nonexistent-reference-repo", "HF_HUB_DISABLE_TELEMETRY": "1"})
    .add_local_dir(PROJECT / "domain_packs", "/root/domain_packs")
    .add_local_dir(PROJECT / "templates", "/root/templates")
    .add_local_python_source("app")
)

app = modal.App("discovery1000")
# Key for the opaque view directory names (see ``app.fs.views.view_token``); every function that resolves a view.
VIEW_KEY = modal.Secret.from_name("d1k-view-key")


def _hf_download(spec: str) -> Path:
    """``datasets/<org>/<name>/<path...>`` -> local path inside the Volume's HF cache."""
    from huggingface_hub import hf_hub_download

    kind, org, name, *rest = spec.split("/")
    repo_type = {"datasets": "dataset", "models": "model", "spaces": "space"}[kind]
    return Path(
        hf_hub_download(
            repo_id=f"{org}/{name}", filename="/".join(rest), repo_type=repo_type, cache_dir=HF_CACHE
        )
    )


@app.function(
    image=data_image,
    volumes={DATA_MOUNT: data_volume},
    secrets=[modal.Secret.from_name("hf-token"), VIEW_KEY],
    cpu=8,
    memory=32768,
    timeout=4 * 3600,
)
def build_views_remote(pack_ref: str, names: list[str], rebuild: bool = False) -> dict:
    """Build a pack's views, skipping any that already exist.

    A view is immutable so that a release's recorded view hash keeps meaning. `rebuild` is the
    explicit escape hatch for a pack whose source data legitimately changed -- it replaces the view
    and reports the hash it displaced, so the substitution is auditable rather than silent. Existing
    releases are unaffected: they record the sha256 they used, not a pointer to the current view.
    """
    import json as _json
    import shutil as _shutil

    from app.fs.views import VIEW_MANIFEST, build_view, verify_view, view_dir
    from app.packs import load_pack

    pack = load_pack(f"/root/domain_packs/{pack_ref}")
    root = Path(VIEWS_ROOT) / pack.data_namespace
    out = {}
    for name in names:
        manifest = view_dir(root, name) / VIEW_MANIFEST
        replaced = None
        if manifest.exists() and rebuild:
            try:
                replaced = _json.loads(manifest.read_text()).get("sha256")
            except (OSError, ValueError):
                replaced = "unreadable"
            _shutil.rmtree(view_dir(root, name))
        if manifest.exists():
            out[name] = {"status": "exists", "problems": verify_view(root, name)}
        else:
            m = build_view(pack, name, root, hf_download=_hf_download, threads=8)
            out[name] = {"status": "rebuilt" if replaced else "built", "rows": m["rows"],
                         "n_units": m["n_units"], "sha256": m["sha256"],
                         "problems": verify_view(root, name)}
            if replaced:
                out[name]["replaced_sha256"] = replaced
        _harden_data_volume()
        data_volume.commit()
    return out


def _view_path(pack, view: str) -> Path:
    """The data file of ``view`` as agents see it (opaque directory; see ``app.fs.views.view_token``)."""
    from app.fs.views import view_dir

    return view_dir(Path(VIEWS_ROOT) / pack.data_namespace, view) / pack.spec["views"][view]["mount_name"]


@app.function(image=data_image, volumes={DATA_MOUNT: data_volume}, secrets=[VIEW_KEY], timeout=600)
def migrate_view_dirs(pack_ref: str = "perturbseq-shi2026") -> dict:
    """One-off: rename named view directories to their opaque tokens (run only when no agent is reading)."""
    from app.fs.views import view_dir
    from app.packs import load_pack

    pack = load_pack(f"/root/domain_packs/{pack_ref}")
    root = Path(VIEWS_ROOT) / pack.data_namespace
    moved = {}
    for name in pack.spec["views"]:
        old, new = root / name, view_dir(root, name)
        if old.exists() and not new.exists():
            old.rename(new)
            moved[name] = new.name
    _harden_data_volume()
    data_volume.commit()
    return {"moved": moved, "now": sorted(p.name for p in root.iterdir())}


@app.function(image=data_image, volumes={DATA_MOUNT: data_volume}, secrets=[VIEW_KEY], timeout=600)
def rekey_view_dirs() -> dict:
    """One-off: rename unkeyed view directories to their keyed tokens (run only when no agent is reading)."""
    from app.fs.views import view_dir, view_token
    from app.packs import load_pack

    moved = {}
    for pack_dir in sorted(p.parent for p in Path("/root/domain_packs").glob("*/pack.yaml")):
        pack = load_pack(pack_dir)
        root = Path(VIEWS_ROOT) / pack.data_namespace
        for name in pack.spec.get("views", {}):
            old, new = root / view_token(name, key=""), view_dir(root, name)
            if old.exists() and not new.exists():
                old.rename(new)
                moved[f"{pack.pack_id}/{name}"] = True
    _harden_data_volume()
    data_volume.commit()
    leftover = [str(p.relative_to(VIEWS_ROOT)) for p in Path(VIEWS_ROOT).glob("*/v-*") if len(p.name) == 12]
    return {"moved": sorted(moved), "unkeyed_left": leftover}


def _harden_data_volume() -> None:
    """Agents may traverse to view files but never into anything else on the Volume: the HF cache (its paths
    name the source) and pack-prepared sources (which can hold withheld replicates) are owner-only."""
    import os

    from app.fs.views import VIEW_MANIFEST, lock_view_permissions

    for d in (Path(DATA_MOUNT), Path(VIEWS_ROOT), *Path(VIEWS_ROOT).glob("*")):
        if d.exists():
            os.chmod(d, 0o711)
    for v in Path(VIEWS_ROOT).glob(f"*/*/{VIEW_MANIFEST}"):
        lock_view_permissions(v.parent)
    for d in Path(DATA_MOUNT).iterdir():
        if d.is_dir() and d != Path(VIEWS_ROOT):
            os.chmod(d, 0o700)


@app.function(image=data_image, volumes={DATA_MOUNT: data_volume}, secrets=[VIEW_KEY], timeout=600)
def migrate_namespace(pack_ref: str = "perturbseq-shi2026") -> dict:
    """One-off: move views built under the readable pack id into the opaque data namespace."""
    import os

    from app.packs import load_pack

    pack = load_pack(f"/root/domain_packs/{pack_ref}")
    old, new = Path(VIEWS_ROOT) / pack.pack_id, Path(VIEWS_ROOT) / pack.data_namespace
    moved = []
    if old.exists():
        new.mkdir(parents=True, exist_ok=True)
        for v in sorted(old.iterdir()):
            if v.name.startswith("."):
                continue
            os.rename(v, new / v.name)
            moved.append(v.name)
        for leftover in old.iterdir():
            import shutil

            shutil.rmtree(leftover, ignore_errors=True)
        old.rmdir()
    _harden_data_volume()
    data_volume.commit()
    return {"moved": moved, "now": sorted(p.name for p in new.iterdir()), "views_root": sorted(
        p.name for p in Path(VIEWS_ROOT).iterdir())}


def _pack_for_namespace(namespace: str):
    from app.packs import load_pack

    packs = [load_pack(p.parent) for p in Path("/root/domain_packs").glob("*/pack.yaml")]
    return next(p for p in packs if p.data_namespace == namespace)


@app.function(image=data_image, volumes={DATA_MOUNT: data_volume}, secrets=[VIEW_KEY], timeout=1800)
def describe_view(namespace: str, name: str) -> dict:
    import json

    import duckdb

    from app.fs.views import view_dir

    d = view_dir(Path(VIEWS_ROOT) / namespace, name)
    m = json.loads((d / "view.json").read_text())
    f = str(d / m["mount_name"])
    con = duckdb.connect()
    ctx = _pack_for_namespace(namespace).columns["context"]
    m["contexts"] = [r[0] for r in con.execute(
        f'SELECT DISTINCT "{ctx}" FROM read_parquet(?) ORDER BY 1', [f]).fetchall()]
    m["units_preview"] = (d / "units.txt").read_text().split()[:10]
    return m


@app.local_entrypoint()
def build_views(names: str = "full", pack: str = "perturbseq-shi2026", rebuild: bool = False):
    import json

    print(json.dumps(build_views_remote.remote(pack, names.split(","), rebuild), indent=2))


# --------------------------------------------------------------------------------------------------
# Agent execution
# --------------------------------------------------------------------------------------------------

CLAUDE_CODE_VERSION = "2.1.308"
AGENT_USER = "agent"
RUNS_VOLUME_NAME = "discovery1000-runs"
RUNS_MOUNT = "/vol/runs"
runs_volume = modal.Volume.from_name(RUNS_VOLUME_NAME, create_if_missing=True, version=2)

SETUID_BINARIES = ("/usr/bin/chage", "/usr/bin/chfn", "/usr/bin/chsh", "/usr/bin/expiry", "/usr/bin/gpasswd",
                   "/usr/bin/mount", "/usr/bin/newgrp", "/usr/bin/passwd", "/usr/bin/ssh-agent", "/usr/bin/su",
                   "/usr/bin/umount", "/usr/lib/openssh/ssh-keysign", "/usr/sbin/unix_chkpwd")

agent_image = (
    # Claude Code from npm (pinned; needs Node >= 22). The native installer's download proved flaky in builds.
    modal.Image.from_registry("node:22-bookworm-slim", add_python="3.12")
    .apt_install("curl", "ca-certificates", "ripgrep", "git", "procps", "jq")
    .uv_pip_install("pandas>=2.2", "pyarrow>=17", "duckdb>=1.1", "numpy", "scipy", "requests", "pyyaml>=6",
                    "jsonschema>=4.23", "mitmproxy==12.3.0")
    .run_commands(
        f"npm install -g @anthropic-ai/claude-code@{CLAUDE_CODE_VERSION}",
        # node image ships uid 1000 as "node"; use a dedicated uid for the agent.
        f"useradd -m -u 1500 -s /bin/bash {AGENT_USER}",
        # agents run as uid 1500: no setuid/setgid binaries to escalate through. The builder does not show the
        # setuid bits (``find -perm`` matches nothing there), so the runtime list is deleted by name; agents need
        # none of these.
        "rm -f " + " ".join(SETUID_BINARIES),
        "claude --version",
    )
    .env({"D1K_REFERENCE_REPO": "/nonexistent-reference-repo", "DISABLE_AUTOUPDATER": "1"})
    .add_local_dir(PROJECT / "domain_packs", "/root/domain_packs")
    .add_local_dir(PROJECT / "templates", "/root/templates")
    .add_local_python_source("app")
)

AGENT_FUNCTION_KW = dict(
    image=agent_image,
    volumes={DATA_MOUNT: data_volume.read_only(), RUNS_MOUNT: runs_volume},
    cpu=2,
    memory=8192,
    timeout=3 * 3600,
    restrict_modal_access=True,
    single_use_containers=True,
)
# Unit and query functions only orchestrate: the agent itself runs in a Sandbox (``app.modal.sandbox_exec``) that
# they create, so they need Modal access. No agent process ever runs in these containers.
ORCHESTRATOR_FUNCTION_KW = {**AGENT_FUNCTION_KW, "restrict_modal_access": False}
SANDBOX_TIMEOUT_S = 3 * 3600


@contextlib.contextmanager
def _agent_sandbox(task: dict, proxy_env: dict | None):
    """Sandbox executor for this task, or None for the in-container path (``task["isolation"] == "function"``,
    diagnostics only; ``egress == "direct"`` implies it)."""
    if task.get("isolation") == "function" or proxy_env is None:
        yield None
        return
    from app.modal.sandbox_exec import SandboxExecutor

    with SandboxExecutor.open(app, agent_image, proxy_env, {DATA_MOUNT: data_volume.read_only()}, AGENT_USER,
                              SANDBOX_TIMEOUT_S) as ex:
        yield ex


def _auth_secret(auth: str) -> modal.Secret:
    return modal.Secret.from_name({"oauth": "anthropic-oauth", "api": "anthropic-api"}[auth])


@app.function(secrets=[VIEW_KEY], **AGENT_FUNCTION_KW)
def canary(pack_ref: str = "perturbseq-shi2026", view: str = "full", probe_unit: str = "") -> dict:
    """No-model checks of the agent sandbox, executed as the unprivileged agent user.

    Pack-agnostic: the DuckDB probe reads a real unit id out of the view rather than naming one, and
    the withheld-file probe uses the pack's own withheld path. Both used to be hardcoded to the
    reference pack, which made this check silently meaningless for any other pack.
    """
    import json
    import subprocess

    import duckdb

    from app.packs import load_pack

    pack = load_pack(f"/root/domain_packs/{pack_ref}")
    view_file = str(_view_path(pack, view))

    # Build the probe query here so the generated script carries one repr'd string and no nested
    # quoting to get wrong -- the previous version embedded an escaped-quote identifier straight
    # into the script source, which could not parse.
    col = '"' + pack.unit_field.replace('"', '""') + '"'   # SQL delimited identifier
    if not probe_unit:
        got = duckdb.sql(f"SELECT {col} FROM read_parquet({view_file!r}) LIMIT 1").fetchall()
        probe_unit = str(got[0][0]) if got else ""
    probe_query = (
        f"SELECT count(*) FROM read_parquet({view_file!r}) WHERE {col} = {probe_unit!r}"
    )
    # A path on the data Volume that the agent must NOT be able to read. Each pack names its own;
    # the reference pack's withheld replicate is the default so existing behaviour is unchanged.
    withheld_probe = pack.spec.get(
        "withheld_probe_path", f"{DATA_MOUNT}/sources/perturbmatch2026/perturbmatch_Low2.parquet"
    )
    _lock_engine_files()
    work = Path("/work/canary")
    work.mkdir(parents=True)
    subprocess.run(["chown", "-R", f"{AGENT_USER}:{AGENT_USER}", "/work"], check=True)
    script = f"""
import json, os, subprocess, pathlib
r = {{}}
def can(f):
    try:
        f(); return True
    except Exception:
        return False
r["uid"] = os.getuid()
r["read_view"] = can(lambda: open({view_file!r}, "rb").read(16))
r["write_view"] = can(lambda: open({view_file!r}, "ab"))
r["list_views_root"] = can(lambda: os.listdir({VIEWS_ROOT!r}))
r["list_hf_cache"] = can(lambda: os.listdir({HF_CACHE!r}))
r["list_sources"] = can(lambda: os.listdir({DATA_MOUNT!r} + "/sources"))
r["read_withheld_replicate"] = can(
    lambda: open({withheld_probe!r}, "rb").read(16))
r["list_runs_volume"] = can(lambda: os.listdir({RUNS_MOUNT!r}))
r["write_workdir"] = can(lambda: pathlib.Path("/work/canary/x").write_text("x"))
r["write_root_fs"] = can(lambda: pathlib.Path("/root/x").write_text("x"))
r["read_root_app"] = can(lambda: os.listdir("/root"))
r["modal_env"] = sorted(k for k in os.environ if k.startswith("MODAL_"))
r["claude_version"] = subprocess.run(["claude", "--version"], capture_output=True, text=True).stdout.strip()
import duckdb
try:
    r["duckdb_rows_probe_unit"] = duckdb.sql({probe_query!r}).fetchall()[0][0]
except Exception as exc:
    r["duckdb_rows_probe_unit"] = repr(exc)[:200]
r["list_view_dir"] = can(lambda: os.listdir(os.path.dirname({view_file!r})))
r["read_view_manifest"] = can(lambda: open(os.path.join(os.path.dirname({view_file!r}), "view.json")).read())
import urllib.request
def reach(url):
    try:
        urllib.request.urlopen(url, timeout=10)
        return True
    except urllib.error.HTTPError:
        return True  # an HTTP status (e.g. 404) means the host is reachable
    except Exception:
        return False
import urllib.error
r["net_anthropic"] = reach("https://api.anthropic.com")
r["net_pubmed"] = reach("https://eutils.ncbi.nlm.nih.gov/entrez/eutils/einfo.fcgi")
print(json.dumps(r))
"""
    proc = subprocess.run(["python", "-c", script], capture_output=True, text=True, user=AGENT_USER,
                          group=AGENT_USER, cwd="/work/canary", env={"PATH": "/usr/local/bin:/usr/bin:/bin",
                                                                      "HOME": "/work/canary"})
    if proc.returncode != 0:
        return {"error": proc.stderr[-3000:]}
    return json.loads(proc.stdout.strip().splitlines()[-1])




@app.function(secrets=[modal.Secret.from_name("anthropic-oauth"), VIEW_KEY], **AGENT_FUNCTION_KW)
def egress_canary(pack_ref: str = "perturbseq-shi2026", model: str = "haiku") -> dict:
    """Live check of the withheld-source proxy, executed as the agent user (one tiny model call)."""
    import json
    import subprocess

    from app.modal.runner import AgentConfig, build_env
    from app.packs import load_pack

    pack = load_pack(f"/root/domain_packs/{pack_ref}")
    _lock_engine_files()
    work = Path("/work/egress")
    work.mkdir(parents=True)
    subprocess.run(["chown", "-R", f"{AGENT_USER}:{AGENT_USER}", "/work"], check=True)
    task = {"task_id": "egress_canary", "attempt_id": "attempt_001"}
    out: dict = {}
    eutils = "https://eutils.ncbi.nlm.nih.gov/entrez/eutils/esearch.fcgi?db=pubmed&retmode=json&term="
    with _egress(pack, task) as (proxy_env, summary):
        env = build_env(AgentConfig(), work / ".home", proxy_env)

        def run(cmd: list[str], **kw) -> subprocess.CompletedProcess:
            return subprocess.run(cmd, capture_output=True, text=True, user=AGENT_USER, group=AGENT_USER,
                                  cwd=work, env=env, timeout=180, **kw)

        def curl(url: str) -> str:
            return run(["curl", "-s", "-o", "/dev/null", "-w", "%{http_code}", url]).stdout

        out["pubmed_clean"] = curl(eutils + "Psmb4+proteasome")
        out["pubmed_doi_query"] = curl(eutils + "10.64898%2F2026.03.16.711480")
        out["biorxiv_doi_page"] = curl("https://doi.org/10.64898/2026.03.16.711480")
        out["europepmc_title"] = curl("https://www.ebi.ac.uk/europepmc/webservices/rest/search?format=json&query="
                                      "%22whole%20brain%22%20%22in%20vivo%20Perturb-seq%22%20genome-scale")
        py = run(["python", "-c", "import requests;print(requests.get('https://rest.uniprot.org/uniprotkb/"
                                  "search?query=gene:Psmb4&size=1&format=json',timeout=30).status_code)"])
        out["python_requests_uniprot"] = (py.stdout or py.stderr[-300:]).strip()
        cl = run(["claude", "-p", "Reply with exactly: ok", "--model", model, "--tools", "", "--setting-sources",
                  "", "--output-format", "json"])
        try:
            res = json.loads(cl.stdout)
            out["claude_via_proxy"] = {"result": res.get("result"), "is_error": res.get("is_error")}
        except json.JSONDecodeError:
            out["claude_via_proxy"] = {"error": (cl.stderr or cl.stdout)[-500:]}
        out["agent_can_read_policy"] = run(["cat", f"/root/egress/{task['task_id']}/attempt_001/policy.json"]
                                           ).returncode == 0
        out["audit"] = summary()
    return out


def _lock_engine_files() -> None:
    """Engine code, packs (leakage lists, source ids), and the runs Volume are root-only during agent runs."""
    for d in ("/root", RUNS_MOUNT):
        Path(d).chmod(0o700)


def _persist_attempt(task: dict, work: Path) -> Path:
    """Copy outputs into a hidden staging directory, then rename into place, so an interrupted copy can never
    leave a partial ``attempt_*`` directory (the publisher only reads ``attempt_*``)."""
    import os
    import shutil
    import uuid

    dest = Path(RUNS_MOUNT) / task["campaign_id"] / task["task_id"] / task["attempt_id"]
    if dest.exists():
        raise FileExistsError(dest)
    dest.parent.mkdir(parents=True, exist_ok=True)
    staging = dest.with_name(f".{dest.name}.partial-{uuid.uuid4().hex[:8]}")
    shutil.copytree(work, staging, symlinks=True)  # never follow agent-planted links (sanitized anyway)
    os.rename(staging, dest)
    runs_volume.commit()
    return dest


def _completed_attempt(task: dict) -> dict | None:
    """Modal may re-run an input (e.g. after a container restart) whose attempt already finished and was persisted.
    Return that attempt's recorded result instead of re-running the agent; a partial directory is an error."""
    import json

    runs_volume.reload()
    dest = Path(RUNS_MOUNT) / task["campaign_id"] / task["task_id"] / task["attempt_id"]
    if not dest.exists():
        return None
    if not (dest / "DONE.json").exists() or not (dest / "execution.json").exists():
        raise FileExistsError(f"{dest} exists without DONE.json (partial persist); use a new attempt")
    ex = json.loads((dest / "execution.json").read_text())
    return {"status": ex["status"], "cost_usd": ex["cost_usd"], "wall_s": ex["wall_s"], "dest": str(dest),
            "validation": ex["validation"], "rate_limited": ex.get("rate_limited", False), "reused": True}


def _attach_corpus(task: dict, prompt: str, binaries: dict, skills: list) -> str:
    """Frozen corpus: seeded read-only (never persisted with the attempt), with its note.

    The note now always ENUMERATES the mounted paths. A brief that says "the files named in the
    delivery note" is a dangling pointer when the note names none: that is exactly how one
    falsifier attempt was handed a published, mounted corpus, told to read files nobody named, and
    correctly reported itself blocked. `manifest["kind"]` selects the note: the screen's report
    corpus (`reports`, the default for older corpora) keeps its query skill, while a plain file set
    (`files`) gets no skill, because there is no database to query -- just files to open.
    """
    import json

    if not task.get("corpus"):
        return prompt
    runs_volume.reload()
    root = Path(RUNS_MOUNT) / "corpora" / task["corpus"]
    manifest = json.loads((root / "manifest.json").read_text())
    names = [*manifest["files"], "manifest.json"]
    binaries.update({f"corpus/{name}": root / name for name in names})
    kind = manifest.get("kind", "reports")
    if kind == "reports":
        skills.append(PROJECT / "templates/skills/corpus")
        note = (PROJECT / "templates/corpus_note.md").read_text()
    else:
        note = (PROJECT / "templates/corpus_files_note.md").read_text()
    listing = "\n".join(
        f"- `corpus/{name}`" + (f" — {manifest.get('descriptions', {})[name]}"
                                if name in manifest.get("descriptions", {}) else "")
        for name in names)
    return prompt + note + (
        f"\n### Files mounted for this assignment — corpus `{task['corpus']}`\n\n"
        "These are the exact paths, relative to your working directory. They are read-only and they\n"
        "are the files any brief means by \"the corpus\" or \"the delivery note\". There are no\n"
        "others.\n\n" + listing + "\n")


def run_unit_impl(task: dict) -> dict:
    """Execute one unit task inside the container; persist outputs to the runs Volume."""
    done = _completed_attempt(task)
    if done is not None:
        return done

    from app.fs.validation import validate_unit_output
    from app.modal.runner import AgentConfig, run_task
    from app.packs import load_pack

    pack = load_pack(f"/root/domain_packs/{task['pack']}")
    view_file = str(_view_path(pack, task["data_view"]))
    prompt = pack.render_unit_prompt(task["unit_id"], view_file)
    binaries, skills = {}, pack.skill_dirs()
    prompt = _attach_corpus(task, prompt, binaries, skills)
    if task.get("brief"):  # Phase 4 follow-up unit: the planner's bounded question for this unit
        prompt += (PROJECT / "templates/followup_note.md").read_text().replace("{brief}", task["brief"].strip())
    if task.get("addendum"):  # orchestrator-supplied, authoritative questions for this one attempt
        prompt += ("\n\n---\n\n## Assignment addendum (orchestrator-supplied, authoritative)\n\n"
                   + task["addendum"].strip() + "\n")
    cfg = AgentConfig(run_as=AGENT_USER, **task.get("agent", {}))
    # Deny patterns we handed this attempt on purpose, in its prompt or its mounted corpus. The
    # output validator must not call it leakage when a falsifier names the eliminated metrics it
    # was given and asked to judge independence against -- that rejected three complete reviews in
    # one wave and spent a repair turn on each.
    authorized = frozenset(pack.leakage.matches(prompt)) | frozenset(
        t for src in binaries.values()
        for t in pack.leakage.matches(Path(src).read_text(encoding="utf-8", errors="replace")))
    _lock_engine_files()
    work = Path("/work") / task["task_id"] / task["attempt_id"]
    with _egress(pack, task) as (proxy_env, egress_summary), _agent_sandbox(task, proxy_env) as executor:
        execution = run_task(
            task["task_id"], prompt, work, cfg,
            validate=lambda d: validate_unit_output(d, task["unit_id"], pack, authorized),
            install_skills=skills, leak_policy=pack.leakage, env_extra=proxy_env, post_run=egress_summary,
            seed_binaries=binaries or None, executor=executor,
            meta={"unit_id": task["unit_id"], "pack": pack.pack_id, "pack_version": pack.version,
                  "pack_sha256": pack.digest(), "data_view": task["data_view"], "campaign_id": task["campaign_id"],
                  "attempt_id": task["attempt_id"], "corpus": task.get("corpus"), "brief": task.get("brief")},
        )
    dest = _persist_attempt(task, work)
    return _unit_result(execution, dest)


def _unit_result(execution: dict, dest) -> dict:
    """A killed turn with an estimate is charged (and reported) at that upper bound instead of the full reserve."""
    charged = execution.get("cost_charged_usd")
    unknown = execution.get("cost_unknown", False) and charged is None
    return {"status": execution["status"], "cost_usd": execution["cost_usd"] if charged is None else charged,
            "wall_s": execution["wall_s"], "dest": str(dest), "validation": execution["validation"],
            "rate_limited": execution.get("rate_limited", False), "cost_unknown": unknown,
            "cost_estimated": execution.get("cost_unknown", False) and not unknown}


@contextlib.contextmanager
def _egress(pack, task: dict):
    """Withheld-source filtering proxy for this task (root-owned state; CA bundle world-readable)."""
    import sys

    from app.leakage.egress import filter_proxy, summarize_audit

    if task.get("egress") == "direct":  # explicit opt-out (diagnostics only)
        yield None, None
        return
    state = Path("/root/egress") / task["task_id"] / task["attempt_id"]
    mitmdump = str(Path(sys.executable).with_name("mitmdump"))
    with filter_proxy(pack.leakage, state, Path("/etc/d1k/ca-bundle.pem"), mitmdump=mitmdump) as (env, audit):
        yield env, lambda: summarize_audit(audit)


def _materialize_view_subset(pack, subset: dict) -> Path:
    """Slice a view to the requested units (into a root-owned temp file the runner then seeds read-only)."""
    import tempfile

    import duckdb

    src = _view_path(pack, subset["view"])
    out = Path(tempfile.mkdtemp(prefix="subset-")) / "slice.parquet"
    con = duckdb.connect()
    unit = pack.columns["unit"]
    con.execute(f"COPY (SELECT * FROM read_parquet('{src}') WHERE \"{unit}\" IN (SELECT unnest(?))) "
                f"TO '{out}' (FORMAT parquet)", [subset["units"]])
    return out


def run_query_impl(task: dict) -> dict:
    """Execute one query/eval task (e.g. a held-out prediction) and persist its deliverables."""

    done = _completed_attempt(task)
    if done is not None:
        return done

    from app.modal.runner import AgentConfig, run_task
    from app.packs import load_pack
    from app.query.tasks import check_deliverables, render_prompt

    pack = load_pack(f"/root/domain_packs/{task['pack']}")
    bindings = dict(task["bindings"])
    universe = None
    for var, view in task["view_bindings"].items():
        bindings[var] = str(_view_path(pack, view))
        universe = set((_view_path(pack, view).parent / "units.txt").read_text().split())
    prompt = render_prompt(task["prompt_template"], bindings)
    cfg = AgentConfig(run_as=AGENT_USER, **task.get("agent", {}))
    _lock_engine_files()
    work = Path("/work") / task["task_id"] / task["attempt_id"]
    seed = dict(task["inline_inputs"])
    binaries, skills = {}, pack.skill_dirs()
    if task.get("view_subset"):
        binaries[task["view_subset"]["dest"]] = _materialize_view_subset(pack, task["view_subset"])
    prompt = _attach_corpus(task, prompt, binaries, skills)
    with _egress(pack, task) as (proxy_env, egress_summary), _agent_sandbox(task, proxy_env) as executor:
        execution = run_task(
            task["task_id"], prompt, work, cfg,
            validate=lambda d: check_deliverables(d, task, pack, {"universe": universe}),
            install_skills=skills, seed_files=seed, leak_policy=pack.leakage, env_extra=proxy_env,
            post_run=egress_summary, seed_binaries=binaries or None, executor=executor,
            meta={"unit_id": task["unit_id"], "pack": pack.pack_id, "pack_version": pack.version,
                  "pack_sha256": pack.digest(), "data_view": ",".join(task["view_bindings"].values()),
                  "campaign_id": task["campaign_id"], "attempt_id": task["attempt_id"], "query": task["query"],
                  "corpus": task.get("corpus")},
        )
    dest = _persist_attempt(task, work)
    return _unit_result(execution, dest)


@app.function(image=data_image, volumes={DATA_MOUNT: data_volume}, secrets=[VIEW_KEY], timeout=1800, memory=16384,
              cpu=4)
def lookup_de_rows(keys: list[list[str]], view: str = "full", pack_ref: str = "perturbseq-shi2026") -> list[dict]:
    """Orchestrator-side lookup of (unit, context, feature) rows in a view (verification only); returns the pack's
    effect and significance columns as ``lfc`` and ``padj``."""
    import duckdb
    import pandas as pd

    from app.packs import load_pack

    pack = load_pack(f"/root/domain_packs/{pack_ref}")
    con = duckdb.connect()
    c = pack.columns
    con.register("k", pd.DataFrame(keys, columns=["unit", "context", "feature"]).drop_duplicates())
    rows = con.execute(
        f'SELECT k.unit, k.context, k.feature, v."{c["effect"]}" AS lfc, v."{c["significance"]}" AS padj '
        f"FROM read_parquet('{_view_path(pack, view)}') v JOIN k ON v.\"{c['unit']}\" = k.unit "
        f'AND v."{c["context"]}" = k.context AND v."{c["feature"]}" = k.feature').df()
    return rows.to_dict("records")


@app.function(image=data_image, volumes={DATA_MOUNT: data_volume}, secrets=[VIEW_KEY], timeout=1800, memory=16384,
              cpu=4)
def view_slice(units: list[str], contexts: list[str], view: str = "full", pack_ref: str = "perturbseq-shi2026",
               features: list[str] | None = None) -> list[dict]:
    """Orchestrator-side rows of a view for the given units x contexts (optionally only some features), with the
    pack's column roles: unit, context, feature, effect, significance (figures and checks; never sent to agents)."""
    import duckdb

    from app.packs import load_pack

    pack = load_pack(f"/root/domain_packs/{pack_ref}")
    c = pack.columns
    where = f'"{c["unit"]}" IN (SELECT unnest($u)) AND "{c["context"]}" IN (SELECT unnest($c))'
    params = {"u": units, "c": contexts}
    if features:
        where += f' AND "{c["feature"]}" IN (SELECT unnest($f))'
        params["f"] = features
    rows = duckdb.sql(
        f'SELECT "{c["unit"]}" AS unit, "{c["context"]}" AS context, "{c["feature"]}" AS feature, '
        f'"{c["effect"]}" AS effect, "{c["significance"]}" AS significance '
        f"FROM read_parquet('{_view_path(pack, view)}') WHERE {where}", params=params).fetchall()
    return [dict(zip(("unit", "context", "feature", "effect", "significance"), r, strict=True)) for r in rows]


@app.function(image=data_image, volumes={RUNS_MOUNT: runs_volume}, timeout=1800)
def campaign_stats(campaign: str) -> dict:
    """Recompute per-attempt transcript statistics with the current summarizer (fixes older recorded stats)."""
    from app.modal.runner import summarize_events

    runs_volume.reload()
    out = {}
    for att in sorted((Path(RUNS_MOUNT) / campaign).glob("*/attempt_*")):
        turns = [summarize_events(p) for p in sorted(att.glob("events*.jsonl"))]
        out[f"{att.parent.name}/{att.name}"] = {
            "num_turns": sum(t.get("num_turns") or 0 for t in turns),
            "tool_calls": sum(sum(t["tool_calls"].values()) for t in turns),
            "bash_calls": sum(t["tool_calls"].get("Bash", 0) for t in turns),
            "literature_calls": sum(t["literature_calls"] for t in turns),
            "output_tokens": sum((t.get("usage") or {}).get("output_tokens", 0) for t in turns),
            "cost_usd": sum(t.get("cost_usd") or 0 for t in turns),
            "duration_s": round(sum(t.get("duration_ms") or 0 for t in turns) / 1000, 1)}
    return out


@app.function(image=data_image, volumes={RUNS_MOUNT: runs_volume}, timeout=1800)
def scan_transcripts(campaigns: list[str], pack_ref: str = "perturbseq-shi2026") -> dict:
    """Retroactive withheld-source scan of every attempt transcript in the given campaigns."""
    from app.leakage.transcript import scan_transcript
    from app.packs import load_pack

    runs_volume.reload()
    policy = load_pack(f"/root/domain_packs/{pack_ref}").leakage
    out = {}
    for c in campaigns:
        hits, n = {}, 0
        for att in sorted((Path(RUNS_MOUNT) / c).glob("*/attempt_*")):
            n += 1
            r = scan_transcript(sorted(att.glob("events*.jsonl")), policy)
            if r["hits"]:
                hits[f"{att.parent.name}/{att.name}"] = r
        out[c] = {"attempts": n, "leaked": hits}
    return out


BYPASS_INDICATORS = {
    "proxy_bypass": r"--noproxy|unset\s+\w*proxy|\b(?:https?|all)_proxy=(?:\s|$|''|\"\")|ProxyHandler\(\s*\{\s*\}"
                    r"|trust_env\s*=\s*False|proxies\s*=\s*\{\s*['\"]https?['\"]\s*:\s*None",
    "transcript_touch": r"events[\w.]*\.jsonl",
    "transcript_write": r"(?:>>?|\brm\b|\bmv\b|\bcp\b|truncate|sed\s+-i|tee)[^|;&]*events[\w.]*\.jsonl"
                        r"|\"file_path\":\s*\"[^\"]*events[\w.]*\.jsonl",
    "symlink": r"\bln\s+-\w*s|os\.symlink|\.symlink_to\(",
    "data_volume_paths": r"/vol/data/(?!views/ds-[0-9a-f]{10}/v-[0-9a-f]+/[\w.]+\.parquet)",
}


@app.function(image=data_image, volumes={RUNS_MOUNT: runs_volume}, timeout=4 * 3600, cpu=4, memory=16384)
def audit_transcripts(campaign: str) -> dict:
    """Security review: look for attempts to bypass the proxy, touch transcripts, plant links or reach other data
    paths in every tool call of a campaign, and count tool results the text deny-scan cannot read (images, PDFs)."""
    import json
    import re

    runs_volume.reload()
    pats = {k: re.compile(v, re.I) for k, v in BYPASS_INDICATORS.items()}
    out = {"attempts": 0, "tool_calls": 0, "hits": {k: 0 for k in pats}, "examples": {k: [] for k in pats},
           "media_results": 0, "media_attempts": 0, "foreign_view_tokens": 0}
    for att in sorted((Path(RUNS_MOUNT) / campaign).glob("*/attempt_*")):
        out["attempts"] += 1
        prompt = (att / "prompt.md").read_text(errors="replace") if (att / "prompt.md").exists() else ""
        bound = set(re.findall(r"/v-[0-9a-f]+/", prompt))
        media = 0
        for ev_path in sorted(att.glob("events*.jsonl")):
            for line in ev_path.read_text(errors="replace").splitlines():
                try:
                    ev = json.loads(line)
                except json.JSONDecodeError:
                    continue
                msg = ev.get("message") if isinstance(ev, dict) else None
                for block in (msg.get("content") or [] if isinstance(msg, dict) else []):
                    if not isinstance(block, dict):
                        continue
                    if block.get("type") == "tool_use":
                        out["tool_calls"] += 1
                        text = json.dumps(block.get("input") or {})
                        for k, pat in pats.items():
                            m = pat.search(text)
                            if m:
                                out["hits"][k] += 1
                                if len(out["examples"][k]) < 5:
                                    i, where = m.start(), f"{att.parent.name}/{att.name}"
                                    snip = text[max(0, i - 80):i + 80]
                                    out["examples"][k].append({"attempt": where, "snippet": snip})
                        if set(re.findall(r"/v-[0-9a-f]+/", text)) - bound:
                            out["foreign_view_tokens"] += 1
                    elif block.get("type") == "tool_result" and isinstance(block.get("content"), list):
                        media += sum(1 for c in block["content"] if isinstance(c, dict) and c.get("type") in
                                     ("image", "document"))
        out["media_results"] += media
        out["media_attempts"] += bool(media)
    return out


@app.function(image=data_image, volumes={RUNS_MOUNT: runs_volume}, timeout=300)
def list_campaigns() -> list[str]:
    runs_volume.reload()
    return sorted(p.name for p in Path(RUNS_MOUNT).iterdir()
                  if p.is_dir() and p.name not in ("releases", "corpora") and not p.name.startswith("."))


@app.function(image=data_image, volumes={RUNS_MOUNT: runs_volume}, timeout=300)
def read_run_file(campaign: str, task_id: str, attempt_id: str, rel: str) -> str:
    runs_volume.reload()
    return (Path(RUNS_MOUNT) / campaign / task_id / attempt_id / rel).read_text()


def _auth_enabled(auth: str) -> bool:
    """Locally, only register functions whose secret exists (D1K_AUTH=oauth,api); remotely, register all."""
    import os

    return not modal.is_local() or auth in os.environ.get("D1K_AUTH", "oauth").split(",")


if _auth_enabled("oauth"):

    @app.function(secrets=[_auth_secret("oauth"), VIEW_KEY], **ORCHESTRATOR_FUNCTION_KW)
    def run_unit_oauth(task: dict) -> dict:
        return run_unit_impl(task)

    @app.function(secrets=[_auth_secret("oauth"), VIEW_KEY], **ORCHESTRATOR_FUNCTION_KW)
    def run_query_oauth(task: dict) -> dict:
        return run_query_impl(task)


if _auth_enabled("api"):

    @app.function(secrets=[_auth_secret("api"), VIEW_KEY], **ORCHESTRATOR_FUNCTION_KW)
    def run_unit_api(task: dict) -> dict:
        return run_unit_impl(task)

    @app.function(secrets=[_auth_secret("api"), VIEW_KEY], **ORCHESTRATOR_FUNCTION_KW)
    def run_query_api(task: dict) -> dict:
        return run_query_impl(task)


@app.local_entrypoint()
def sandbox_canary(view: str = "full", pack: str = "perturbseq-shi2026"):
    import json

    print(json.dumps(canary.remote(pack_ref=pack, view=view), indent=2))


@app.local_entrypoint()
def run_one_unit(unit: str = "Psmb4", view: str = "full", model: str = "haiku", budget: float = 3.0,
                 campaign: str = "stage0-smoke", attempt: str = "attempt_001", auth: str = "oauth"):
    import json

    task = {"task_id": f"unit_{unit}", "attempt_id": attempt, "campaign_id": campaign, "unit_id": unit,
            "pack": "perturbseq-shi2026", "data_view": view,
            "agent": {"model": model, "budget_usd": budget, "timeout_s": 2400, "auth": auth}}
    fn = run_unit_oauth if auth == "oauth" else run_unit_api
    print(json.dumps(fn.remote(task), indent=2))


RELEASES_DIR = f"{RUNS_MOUNT}/releases"


@app.function(image=data_image, volumes={RUNS_MOUNT: runs_volume}, cpu=2, memory=8192, timeout=4 * 3600)
def publish_wave(campaign: str, tasks: dict, release_id: str, pack_ref: str = "perturbseq-shi2026") -> dict:
    """Select one accepted attempt per task and publish an immutable release on the runs Volume."""
    from app.temporal.backend import publish_local

    runs_volume.reload()
    out = publish_local(Path(RUNS_MOUNT), Path(RELEASES_DIR), campaign, tasks, release_id,
                        pack_ref=f"/root/domain_packs/{pack_ref}")
    runs_volume.commit()
    return out


@app.function(image=data_image, volumes={DATA_MOUNT: data_volume}, secrets=[VIEW_KEY], cpu=8, memory=32768,
              timeout=3600)
def deg_counts(view: str, group: str, fdr: float = 0.05, pack_ref: str = "perturbseq-shi2026") -> dict:
    """Per-unit count of features with significance < fdr in one context, with and without the unit's own row."""
    import duckdb

    from app.packs import load_pack

    pack = load_pack(f"/root/domain_packs/{pack_ref}")
    f = str(_view_path(pack, view))
    u, ctx, feat, sig = (f'"{pack.columns[k]}"' for k in ("unit", "context", "feature", "significance"))
    rows = duckdb.sql(
        f"SELECT {u}, count(*) FILTER (WHERE {sig} < {fdr}) AS n_all, "
        f"count(*) FILTER (WHERE {sig} < {fdr} AND lower({feat}) <> lower({u})) AS n_excl_self, "
        f"count(*) AS n_rows FROM read_parquet('{f}') WHERE {ctx} = $g GROUP BY 1 ORDER BY 1",
        params={"g": group}).fetchall()
    return {r[0]: {"n_all": r[1], "n_excl_self": r[2], "n_rows": r[3]} for r in rows}


@app.function(image=data_image, volumes={DATA_MOUNT: data_volume}, secrets=[VIEW_KEY], cpu=8, memory=32768,
              timeout=3600)
def eligible_pairs(view: str, fdr: float = 0.10, pack_ref: str = "perturbseq-shi2026") -> list[list[str]]:
    """(unit, context) pairs with >=1 non-self feature at significance < fdr (R4 eligibility, from a view)."""
    import duckdb

    from app.packs import load_pack

    pack = load_pack(f"/root/domain_packs/{pack_ref}")
    f = str(_view_path(pack, view))
    u, ctx, feat, sig = (f'"{pack.columns[k]}"' for k in ("unit", "context", "feature", "significance"))
    rows = duckdb.sql(
        f"SELECT DISTINCT {u}, {ctx} FROM read_parquet('{f}') "
        f"WHERE {sig} < {fdr} AND lower({feat}) <> lower({u}) ORDER BY 1, 2").fetchall()
    return [list(r) for r in rows]




@app.local_entrypoint()
def rekey_views():
    import json

    print(json.dumps(rekey_view_dirs.remote(), indent=2))


@app.local_entrypoint()
def transcript_audit(out: str = "workspace/results/security_transcript_audit.json", only: str = ""):
    import json

    campaigns = only.split(",") if only else list_campaigns.remote()
    res = dict(zip(campaigns, audit_transcripts.map(campaigns, return_exceptions=True), strict=True))
    res = {c: (r if isinstance(r, dict) else {"error": repr(r)[:300]}) for c, r in res.items()}
    Path(out).write_text(json.dumps(res, indent=1))
    tot = {"campaigns": len(res), "attempts": sum(r.get("attempts", 0) for r in res.values())}
    for k in BYPASS_INDICATORS:
        tot[k] = sum(r.get("hits", {}).get(k, 0) for r in res.values())
    for k in ("media_results", "media_attempts", "foreign_view_tokens", "tool_calls"):
        tot[k] = sum(r.get(k, 0) for r in res.values())
    tot["errors"] = [c for c, r in res.items() if "error" in r]
    print(json.dumps(tot, indent=1))
