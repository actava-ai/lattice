"""Run one Claude Code CLI agent for one task, isolated, with event capture and a repair turn.

Verified against Claude Code 2.1.308 (Stage 0 spike):
- ``--tools`` restricts the built-in tool set exactly; ``--resume <session>`` continues a session.
- ``--max-budget-usd`` is enforced (coarsely: checked between turns; result subtype ``error_max_budget_usd``).
- ``--max-turns`` is accepted but NOT enforced, so turn counts are recorded, and runaway runs are bounded
  by the dollar budget and a wall-clock timeout instead.
- ``--bare`` accepts only ANTHROPIC_API_KEY auth, so isolation uses a fresh ``CLAUDE_CONFIG_DIR``/``HOME``
  plus ``--setting-sources project``: the project is the run directory we create, and ``project`` is the only
  source that loads skills from ``<cwd>/.claude/skills``.
- Bundled skills cannot be unloaded without also removing pack skills (``--disable-slash-commands``), but
  ``--disallowedTools "Skill(<name>)"`` blocks them even under bypassPermissions.

Auth modes: ``oauth`` (default; CLAUDE_CODE_OAUTH_TOKEN, small runs), ``api`` (ANTHROPIC_API_KEY, large
runs), ``local`` (developer machine's existing login; never used in containers).
"""

from __future__ import annotations

import contextlib
import json
import os
import re
import shutil
import subprocess
import threading
import time
from collections import Counter
from collections.abc import Callable
from dataclasses import asdict, dataclass, field
from pathlib import Path

UNIT_TOOLS = ("Bash", "Read", "Write", "Edit", "Glob", "Grep", "Skill")
# Skills bundled with Claude Code 2.1.308 (from the stream-json init event); denied for unit agents.
BUNDLED_SKILLS = (
    "deep-research", "design", "design-sync", "dataviz", "update-config", "verify", "debug", "code-review",
    "simplify", "batch", "fewer-permission-prompts", "doctor", "loop", "schedule", "claude-api",
    "workflow-authoring", "run", "run-skill-generator", "plugin-authoring", "keybindings-help", "init",
    "security-review",
)
PROTECTED_DISALLOWED = ("WebSearch", "WebFetch")
LITERATURE_SCRIPT_HINTS = ("ncbi_entrez.py", "ncbi_pmc.py", "rest_request.py", "opentargets_graphql.py")
# Agents also call literature/database APIs directly (curl/requests); count those too.
LITERATURE_HOSTS = ("eutils.ncbi.nlm.nih.gov", "pubmed.ncbi.nlm.nih.gov", "ncbi.nlm.nih.gov/pmc", "europepmc.org",
                    "api.openalex.org", "rest.uniprot.org", "string-db.org", "reactome.org", "ebi.ac.uk",
                    "opentargets.org", "rest.ensembl.org", "proteinatlas.org", "api.crossref.org", "biorxiv.org")
AUTH_ENV = {"oauth": "CLAUDE_CODE_OAUTH_TOKEN", "api": "ANTHROPIC_API_KEY"}


ENV_NOTE = ("Data files named in the task are readable at the paths given, but their directories cannot be "
            "listed (an `ls` there reports Permission denied by design). Open the files directly by path.")


@dataclass
class AgentConfig:
    model: str = "haiku"
    budget_usd: float = 4.0
    timeout_s: int = 2400
    max_turns: int = 60  # recorded and passed, but not enforced by the CLI (see module docstring)
    tools: tuple[str, ...] = UNIT_TOOLS
    protected: bool = True
    web_tools: bool = False  # allow WebSearch/WebFetch (only for unprotected runs)
    auth: str = "oauth"
    system_append: str = ENV_NOTE
    repair_budget_usd: float = 1.0
    finalize_timeout_s: int = 600  # after an initial-turn timeout: one resumed turn writes deliverables from work done
    run_as: str | None = None  # unprivileged user for the CLI process (required when the runner is root)


@dataclass
class TurnRecord:
    kind: str  # "initial" | "repair"
    exit_code: int | None
    timed_out: bool
    wall_s: float
    session_id: str | None = None
    subtype: str | None = None
    is_error: bool | None = None
    error_text: str | None = None
    terminal_reason: str | None = None
    num_turns: int | None = None
    cost_usd: float | None = None
    cost_estimate_usd: float | None = None  # killed turns only: upper bound from transcript input tokens
    usage: dict = field(default_factory=dict)
    model: str | None = None
    cli_version: str | None = None
    tools_available: list[str] = field(default_factory=list)
    tool_calls: dict[str, int] = field(default_factory=dict)
    skill_calls: dict[str, int] = field(default_factory=dict)
    literature_calls: int = 0
    web_searches: int = 0
    stderr_tail: str = ""


def build_command(cfg: AgentConfig, resume_session: str | None = None, budget: float | None = None) -> list[str]:
    tools = list(cfg.tools) + (["WebSearch", "WebFetch"] if cfg.web_tools and not cfg.protected else [])
    cmd = [
        "claude", "-p", "-",
        "--model", cfg.model,
        "--output-format", "stream-json", "--verbose",
        "--permission-mode", "bypassPermissions",
        "--setting-sources", "project",
        "--tools", ",".join(tools),
        "--max-turns", str(cfg.max_turns),
        "--max-budget-usd", f"{budget if budget is not None else cfg.budget_usd:.2f}",
    ]
    denied = [f"Skill({s})" for s in BUNDLED_SKILLS]
    if cfg.protected:
        denied += PROTECTED_DISALLOWED
    cmd += ["--disallowedTools", ",".join(denied)]
    if cfg.system_append:
        cmd += ["--append-system-prompt", cfg.system_append]
    if resume_session:
        cmd += ["--resume", resume_session]
    return cmd


def build_env(cfg: AgentConfig, agent_home: Path, extra: dict[str, str] | None = None) -> dict[str, str]:
    if cfg.auth == "local":
        env = dict(os.environ)
    else:
        var = AUTH_ENV[cfg.auth]
        secret = os.environ.get(var)
        if not secret:
            raise RuntimeError(f"auth={cfg.auth} requires {var} in the runner environment")
        agent_home.mkdir(parents=True, exist_ok=True)
        env = {
            "PATH": os.environ.get("PATH", "/usr/local/bin:/usr/bin:/bin"),
            "HOME": str(agent_home),
            "CLAUDE_CONFIG_DIR": str(agent_home / ".claude"),
            "LANG": "C.UTF-8",
            var: secret,
        }
        passthrough = ("HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "SSL_CERT_FILE", "REQUESTS_CA_BUNDLE",
                       "NODE_EXTRA_CA_CERTS")
        for k in passthrough:
            if os.environ.get(k):
                env[k] = os.environ[k]
    env.update({
        "CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1",
        "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
        "DISABLE_AUTOUPDATER": "1",
    })
    env.update(extra or {})
    return env


# Upper-bound spend per 1M transcript input tokens (fresh + cache read + cache write) for a turn killed before its
# result event. Completed Haiku unit turns cost $0.08-0.18 per 1M (s3-main-t2 sample, n=15); transcript output counts
# are streaming snapshots, so input tokens are the reliable measure. Models without a rate keep cost unknown.
KILLED_TURN_USD_PER_MTOK = {"haiku": 0.25, "sonnet": 0.75, "opus": 1.25}

RATE_LIMIT_PATTERNS = re.compile(
    r"rate[ _-]?limit|\b429\b|overloaded|usage limit|session limit|hit your limit|too many requests", re.I)


def looks_rate_limited(*texts: str | None) -> bool:
    return any(bool(t and RATE_LIMIT_PATTERNS.search(t)) for t in texts)


def summarize_events(path: Path) -> dict:
    """Parse a stream-json transcript into run statistics."""
    out: dict = {"tool_calls": Counter(), "skill_calls": Counter(), "literature_calls": 0, "web_searches": 0}
    inputs: dict[str, int] = {}  # per assistant message: input-side tokens (repeated per content block, keep max)
    if not path.exists():
        return out
    for line in path.read_text(errors="replace").splitlines():
        try:
            ev = json.loads(line)
        except json.JSONDecodeError:
            continue
        t = ev.get("type")
        if t == "system" and ev.get("subtype") == "init":
            out.update(session_id=ev.get("session_id"), model=ev.get("model"),
                       cli_version=ev.get("claude_code_version"), tools_available=ev.get("tools", []))
        elif t == "assistant":
            msg = ev.get("message") or {}
            u = msg.get("usage") or {}
            n = sum(u.get(k) or 0 for k in ("input_tokens", "cache_read_input_tokens", "cache_creation_input_tokens"))
            key = msg.get("id") or str(len(inputs))
            inputs[key] = max(inputs.get(key, 0), n)
            for block in (ev.get("message") or {}).get("content") or []:
                if block.get("type") != "tool_use":
                    continue
                name = block.get("name", "?")
                out["tool_calls"][name] += 1
                inp = block.get("input") or {}
                if name == "Skill":
                    out["skill_calls"][str(inp.get("skill") or inp.get("command") or "?")] += 1
                cmd = str(inp.get("command", "")) if name == "Bash" else ""
                if cmd and any(h in cmd for h in LITERATURE_SCRIPT_HINTS + LITERATURE_HOSTS):
                    out["literature_calls"] += 1
                if name in ("WebSearch", "WebFetch"):
                    out["web_searches"] += 1
        elif t == "result":
            # A session can emit several results (e.g. a background task finishing re-enters the loop): turns,
            # duration and usage add up; total_cost_usd is already cumulative.
            out["result_events"] = out.get("result_events", 0) + 1
            out["num_turns"] = (out.get("num_turns") or 0) + (ev.get("num_turns") or 0)
            out["duration_ms"] = (out.get("duration_ms") or 0) + (ev.get("duration_ms") or 0)
            usage = out.get("usage") or {}
            for k, v in (ev.get("usage") or {}).items():
                if isinstance(v, int | float):
                    usage[k] = usage.get(k, 0) + v
            out.update(subtype=ev.get("subtype"), is_error=ev.get("is_error"), usage=usage,
                       terminal_reason=ev.get("terminal_reason"), cost_usd=ev.get("total_cost_usd"),
                       session_id=ev.get("session_id") or out.get("session_id"))
            if ev.get("is_error"):
                out["error_text"] = str(ev.get("result") or ev.get("errors") or "")[-1000:]
    out["tool_calls"] = dict(out["tool_calls"])
    out["skill_calls"] = dict(out["skill_calls"])
    out["transcript_input_tokens"] = sum(inputs.values())
    return out


def killed_turn_cost(model: str | None, input_tokens: int) -> float | None:
    rate = next((r for k, r in KILLED_TURN_USD_PER_MTOK.items() if k in (model or "")), None)
    return None if rate is None else round(input_tokens * rate / 1e6, 6)


def run_turn(
    cfg: AgentConfig, prompt: str, cwd: Path, events_path: Path, agent_home: Path, kind: str,
    resume_session: str | None = None, budget: float | None = None, env_extra: dict | None = None,
    timeout_s: int | None = None, executor=None,
) -> TurnRecord:
    cmd = build_command(cfg, resume_session, budget)
    env = build_env(cfg, agent_home, env_extra)
    start = time.monotonic()
    if executor is not None:  # sandboxed (``app.modal.sandbox_exec``): the CLI's stdout streams back to us
        from app.fs.runs import LARGE_ARTIFACT_BYTES

        env = executor.env(env)
        with open(events_path, "wb") as ev_fh:
            returncode, timed_out, err_b = executor.run(cmd, env, cwd, prompt, ev_fh, timeout_s or cfg.timeout_s)
        executor.pull(cwd, cwd, LARGE_ARTIFACT_BYTES)
        return _turn_record(cfg, kind, events_path, returncode, timed_out, start, err_b.decode(errors="replace"), env)
    timed_out = False
    user_kw = {"user": cfg.run_as, "group": cfg.run_as} if cfg.run_as else {}
    if cfg.run_as:
        _chown_tree(cwd, cfg.run_as)
        _chown_tree(agent_home, cfg.run_as)
    # The transcript is the authoritative leak record, so it is pumped through a pipe into a file the agent cannot
    # reach (``events_path`` lives in a root-only directory): the agent can append to the stream but never rewrite it.
    err: list[bytes] = []
    with open(events_path, "wb") as ev_fh:
        proc = subprocess.Popen(cmd, cwd=cwd, env=env, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                                stderr=subprocess.PIPE, start_new_session=True, **user_kw)
        pumps = [threading.Thread(target=shutil.copyfileobj, args=(proc.stdout, ev_fh), daemon=True),
                 threading.Thread(target=lambda: err.append(proc.stderr.read()), daemon=True)]
        for t in pumps:
            t.start()
        try:
            proc.stdin.write(prompt.encode())
            proc.stdin.close()
        except BrokenPipeError:
            pass
        try:
            proc.wait(timeout=timeout_s or cfg.timeout_s)
        except subprocess.TimeoutExpired:
            timed_out = True
            os.killpg(proc.pid, 9)
            proc.wait()
        # Nothing the agent started may outlive its turn (detached jobs could otherwise rewrite files while root
        # validates and persists them, or hold the transcript pipe open).
        if cfg.run_as:
            kill_user_processes(cfg.run_as)
        else:
            with contextlib.suppress(ProcessLookupError):
                os.killpg(proc.pid, 9)
        for t in pumps:
            t.join(timeout=30)
    stderr = b"".join(err).decode(errors="replace")
    return _turn_record(cfg, kind, events_path, proc.returncode, timed_out, start, stderr, env)


def _turn_record(cfg: AgentConfig, kind: str, events_path: Path, returncode, timed_out: bool, start: float,
                 stderr: str, env: dict) -> TurnRecord:
    s = summarize_events(events_path)
    estimate = None
    if timed_out and s.get("cost_usd") is None:
        estimate = killed_turn_cost(s.get("model") or cfg.model, s.get("transcript_input_tokens", 0))
    return TurnRecord(
        kind=kind, exit_code=returncode, timed_out=timed_out, wall_s=round(time.monotonic() - start, 1),
        session_id=s.get("session_id"), subtype=s.get("subtype"), is_error=s.get("is_error"),
        error_text=s.get("error_text"),
        terminal_reason=s.get("terminal_reason"), num_turns=s.get("num_turns"), cost_usd=s.get("cost_usd"),
        cost_estimate_usd=estimate, usage=s.get("usage", {}), model=s.get("model"), cli_version=s.get("cli_version"),
        tools_available=s.get("tools_available", []), tool_calls=s["tool_calls"], skill_calls=s["skill_calls"],
        literature_calls=s["literature_calls"], web_searches=s["web_searches"],
        stderr_tail=_redact((stderr or "")[-2000:], env),
    )


def kill_user_processes(user: str, rounds: int = 5) -> int:
    """SIGKILL every process owned by ``user`` (repeated, in case one forks while we sweep). Returns the count."""
    import pwd

    uid, killed = pwd.getpwnam(user).pw_uid, 0
    for _ in range(rounds):
        found = 0
        for d in Path("/proc").iterdir():
            if not d.name.isdigit():
                continue
            try:
                if d.stat().st_uid == uid:
                    os.kill(int(d.name), 9)
                    found += 1
            except (FileNotFoundError, ProcessLookupError, PermissionError):
                continue
        killed += found
        if not found:
            break
        time.sleep(0.2)
    return killed


def sanitize_tree(root: Path) -> list[str]:
    """Remove what root must never follow out of an agent-written tree: symlinks, special files (FIFOs, sockets,
    devices) and hard links. Call only after the agent's processes are dead. Returns the removed paths."""
    import stat

    removed = []
    for dirpath, dirnames, filenames in os.walk(root, followlinks=False):
        for name in [*dirnames, *filenames]:
            p = Path(dirpath) / name
            st = p.lstat()
            if stat.S_ISDIR(st.st_mode):
                continue
            if stat.S_ISLNK(st.st_mode) or not stat.S_ISREG(st.st_mode) or st.st_nlink > 1:
                p.unlink()
                removed.append(str(p.relative_to(root)))
        dirnames[:] = [d for d in dirnames if (Path(dirpath) / d).is_dir() and not (Path(dirpath) / d).is_symlink()]
    return removed


def _chown_tree(root: Path, user: str) -> None:
    import pwd

    pw = pwd.getpwnam(user)
    root.mkdir(parents=True, exist_ok=True)
    for p in [root, *root.rglob("*")]:
        os.lchown(p, pw.pw_uid, pw.pw_gid)


def _redact(text: str, env: dict) -> str:
    for var in AUTH_ENV.values():
        if len(env.get(var) or "") >= 8:
            text = text.replace(env[var], "[REDACTED]")
    return text


FINALIZE_PROMPT = """Your time for analysis is up; the long-running command you were waiting on was stopped. Do not
start new analyses or wait on background jobs. Using only results you already have, write the required
deliverables now (for a unit task: report.md with all required sections and ledgers). Where an analysis did
not finish, say so explicitly in the caveats rather than guessing. Then reply DONE.
"""

REPAIR_PROMPT = """Your deliverables failed automated validation. Fix ONLY the problems listed below by editing the
named files in place (for a unit task: report.md; keep everything else unchanged; do not invent evidence or
references — remove or correct unsupported rows instead). Then reply DONE.

Problems:
{problems}
"""


def run_task(
    task_id: str,
    prompt: str,
    out_dir: Path,
    cfg: AgentConfig,
    validate: Callable[[Path], object] | None = None,
    install_skills: list[Path] | None = None,
    env_extra: dict | None = None,
    meta: dict | None = None,
    seed_files: dict[str, str] | None = None,
    seed_binaries: dict[str, Path] | None = None,
    leak_policy=None,
    post_run: Callable[[], dict] | None = None,
    executor=None,
) -> dict:
    """Run one task to completion: initial turn, validation, at most one repair turn, then DONE.json.

    ``validate(out_dir)`` must return an object with ``ok`` (bool), ``summary()`` and ``repair_instructions()``.
    """
    out_dir.mkdir(parents=True, exist_ok=False)
    agent_home = out_dir.parent / f".{out_dir.name}.home"
    tdir = out_dir.parent / f".{out_dir.name}.transcripts"  # beside the work dir, owned by the runner
    tdir.mkdir(mode=0o700)
    if install_skills:
        skills_dir = out_dir / ".claude" / "skills"
        skills_dir.mkdir(parents=True)
        for s in install_skills:
            shutil.copytree(s, skills_dir / s.name)
    for rel, content in (seed_files or {}).items():
        f = out_dir / rel
        f.parent.mkdir(parents=True, exist_ok=True)
        f.write_text(content)
        f.chmod(0o444)
    for rel, src in (seed_binaries or {}).items():
        f = out_dir / rel
        f.parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(src, f)
        f.chmod(0o444)
    (out_dir / "prompt.md").write_text(prompt)
    if executor is not None:
        executor.skip = set(seed_binaries or {})  # reproducible inputs are hashed from their source, not pulled
        executor.push(out_dir)
        agent_home.mkdir(parents=True, exist_ok=True)
        executor.push(agent_home)
    turns = [run_turn(cfg, prompt, out_dir, tdir / "events.jsonl", agent_home, "initial", env_extra=env_extra,
                      executor=executor)]

    def _authorized_tags() -> frozenset[str]:
        """Deny patterns this attempt was deliberately GIVEN: the prompt and every seeded input.

        Reading a file the orchestrator mounted is not exfiltration. Anything the agent obtained
        some other way still counts: either because the pattern does not appear in these texts, or
        because the scan attributes the hit to a network call rather than to a local read.
        """
        if leak_policy is None:
            return frozenset()
        texts = [prompt, *(seed_files or {}).values()]
        for src in (seed_binaries or {}).values():
            try:
                texts.append(Path(src).read_text(encoding="utf-8", errors="replace"))
            except OSError:
                continue
        return frozenset(t for text in texts for t in leak_policy.matches(text))

    authorized = _authorized_tags()

    def leak_scan() -> dict | None:
        if leak_policy is None:
            return None
        from app.leakage.transcript import scan_transcript

        return scan_transcript(sorted(tdir.glob("events*.jsonl")), leak_policy, authorized,
                               seeded_paths=tuple(seed_binaries or {}) + tuple(seed_files or {}))

    leak = leak_scan()
    if turns[0].timed_out and turns[0].session_id and not (leak and leak["hits"]):
        # Salvage: resume the session once, briefly, to write deliverables from the work already done.
        turns.append(run_turn(cfg, FINALIZE_PROMPT, out_dir, tdir / "events.finalize.jsonl", agent_home,
                              "finalize", resume_session=turns[0].session_id, budget=cfg.repair_budget_usd,
                              env_extra=env_extra, timeout_s=cfg.finalize_timeout_s, executor=executor))
        leak = leak_scan()
    sanitized = sanitize_tree(out_dir)
    validation = validate(out_dir) if validate else None
    if leak and leak["hits"]:
        pass  # a leaked session must not be resumed: the withheld content is already in its context
    elif validation is not None and not validation.ok and turns[0].session_id and not turns[-1].timed_out:
        repair = REPAIR_PROMPT.format(problems=validation.repair_instructions())
        turns.append(run_turn(cfg, repair, out_dir, tdir / "events.repair.jsonl", agent_home, "repair",
                              resume_session=turns[0].session_id, budget=cfg.repair_budget_usd,
                              env_extra=env_extra, executor=executor))
        sanitized += sanitize_tree(out_dir)
        validation = validate(out_dir)
        leak = leak_scan()

    from app.fs.publisher import sha256_file
    from app.fs.runs import LARGE_ARTIFACT_BYTES

    dropped = {}  # agent scratch caches (multi-GB matrices): record and discard, they are not outputs
    for f in sorted(out_dir.rglob("*")):
        rel = str(f.relative_to(out_dir))
        # Only scratch inside subdirectories (analysis/, ...): top-level deliverables and transcripts are always kept.
        if f.is_file() and "/" in rel and rel not in (seed_binaries or {}) and f.stat().st_size > LARGE_ARTIFACT_BYTES:
            dropped[rel] = {"bytes": f.stat().st_size, "sha256": sha256_file(f)}
            f.unlink()
    if executor is not None:
        dropped.update(executor.dropped)
        sanitized += [r for r in executor.removed if r not in sanitized]
    seeded = {}
    for rel, src in (seed_binaries or {}).items():  # large reproducible inputs (view slices): hash, do not persist
        seeded[rel] = sha256_file(src)
        (out_dir / rel).unlink(missing_ok=True)
    status = (
        "leaked" if leak and leak["hits"]
        else "timeout" if turns[-1].timed_out
        else "accepted" if validation is not None and validation.ok
        else "rejected" if validation is not None
        else "completed"
    )
    execution = {
        "task_id": task_id,
        "status": status,
        "config": {k: v for k, v in asdict(cfg).items() if k != "system_append"},
        "system_append_chars": len(cfg.system_append),
        "turns": [asdict(t) for t in turns],
        "cost_usd": round(sum(t.cost_usd or 0 for t in turns), 6),
        # A killed turn emits no result event, so its spend is unknown (not zero); admission then charges the
        # attempt's reserved budget instead of this figure.
        "cost_unknown": any(t.timed_out and t.cost_usd is None for t in turns),
        # reported spend plus the upper-bound estimate for killed turns; None when a killed turn has no estimate
        "cost_charged_usd": None if any(t.timed_out and t.cost_usd is None and t.cost_estimate_usd is None
                                        for t in turns)
        else round(sum(t.cost_usd if t.cost_usd is not None else (t.cost_estimate_usd or 0) for t in turns), 6),
        "rate_limited": any((t.is_error or t.exit_code) and looks_rate_limited(t.error_text, t.stderr_tail)
                            for t in turns),
        "wall_s": round(sum(t.wall_s for t in turns), 1),
        "validation": validation.summary() if validation is not None else None,
        "seed_binaries_sha256": seeded,
        "sanitized_paths": sanitized,
        "dropped_large_files": dropped,
        "transcript_leak": leak,
        "egress": post_run() if post_run else None,
        **(meta or {}),
    }
    (out_dir / "execution.json").write_text(json.dumps(execution, indent=2, default=str) + "\n")
    shutil.rmtree(out_dir / ".claude", ignore_errors=True)  # installed skills are not outputs
    for f in out_dir.glob("events*.jsonl"):  # agent-written look-alikes never stand in for the real transcripts
        f.unlink()
    for f in sorted(tdir.iterdir()):
        shutil.copyfile(f, out_dir / f.name)
    shutil.rmtree(tdir)
    artifacts = {
        str(p.relative_to(out_dir)): sha256_file(p)
        for p in sorted(out_dir.rglob("*")) if p.is_file() and p.name != "DONE.json"
    }
    (out_dir / "DONE.json").write_text(json.dumps({"task_id": task_id, "status": status,
                                                    "artifacts": artifacts}, indent=2) + "\n")
    shutil.rmtree(agent_home, ignore_errors=True)
    return execution
