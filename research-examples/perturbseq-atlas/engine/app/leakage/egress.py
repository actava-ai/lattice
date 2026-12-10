"""Start the withheld-source filtering proxy for one task and build the agent's proxy environment.

The proxy runs as root on loopback. Model-API hosts are tunnelled without TLS interception (``ignore_hosts``);
all other HTTPS is intercepted with a per-container CA so response bodies can be filtered. Agents get the CA
through the usual bundle variables (curl, requests, Node). Bypassing the proxy is not prevented at the network
layer, which is why the transcript deny-scan (``app.leakage.transcript``) is the authoritative check.
"""

from __future__ import annotations

import json
import os
import socket
import subprocess
import time
from collections import Counter
from contextlib import contextmanager
from pathlib import Path

from app.leakage.policy import DenyPolicy

PASSTHROUGH_HOSTS = [r"^(.+\.)?anthropic\.com:443$", r"^(.+\.)?claude\.ai:443$", r"^(.+\.)?claude\.com:443$",
                     r"^(.+\.)?sentry\.io:443$", r"^(.+\.)?statsig\.com:443$"]
SYSTEM_BUNDLES = ["/etc/ssl/certs/ca-certificates.crt", "/etc/ssl/cert.pem"]


def _free_port() -> int:
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def _wait(pred, timeout: float, what: str) -> None:
    end = time.monotonic() + timeout
    while time.monotonic() < end:
        if pred():
            return
        time.sleep(0.1)
    raise RuntimeError(f"egress proxy: timed out waiting for {what}")


def summarize_audit(path: Path) -> dict:
    recs = [json.loads(x) for x in path.read_text().splitlines()] if path.exists() else []
    recs = [r for r in recs if r["decision"] != "ready"]
    return {"requests": len(recs), "decisions": dict(Counter(r["decision"] for r in recs)),
            "denied_hosts": dict(Counter(r["host"] for r in recs if r["decision"].startswith("deny"))),
            "hosts": dict(Counter(r["host"] for r in recs).most_common(20))}


@contextmanager
def filter_proxy(policy: DenyPolicy, state_dir: Path, bundle_path: Path, mitmdump: str = "mitmdump"):
    """Yield ``(env, audit_path)``. ``state_dir`` must not be readable by the agent (holds the policy and CA key)."""
    state_dir.mkdir(parents=True, exist_ok=True, mode=0o700)
    policy_file = state_dir / "policy.json"
    policy_file.write_text(json.dumps({"patterns": list(policy.patterns)}))
    audit = state_dir / "egress_audit.jsonl"
    audit.touch()
    confdir = state_dir / "mitm"
    # mitmproxy (re)loads a script only when its mtime increases from 0; files baked into some images (Modal)
    # carry mtime 0, so the addon would silently never load. A fresh copy has a real mtime.
    addon = state_dir / "proxy_addon.py"
    addon.write_text(Path(__file__).with_name("proxy_addon.py").read_text())
    port = _free_port()
    cmd = [mitmdump, "--mode", "regular", "--listen-host", "127.0.0.1", "--listen-port", str(port),
           "--set", f"confdir={confdir}", "--set", "connection_strategy=lazy",
           "-s", str(addon)]
    for h in PASSTHROUGH_HOSTS:
        cmd += ["--ignore-hosts", h]
    env = {**os.environ, "D1K_DENY_POLICY": str(policy_file), "D1K_EGRESS_AUDIT": str(audit),
           "PYTHONPATH": os.pathsep.join(filter(None, [str(Path(__file__).resolve().parents[2]),
                                                       os.environ.get("PYTHONPATH")]))}
    log = open(state_dir / "mitmdump.log", "w")  # noqa: SIM115 - closed in finally
    proc = subprocess.Popen(cmd, env=env, stdout=log, stderr=subprocess.STDOUT, start_new_session=True)
    try:
        ca = confdir / "mitmproxy-ca-cert.pem"
        try:
            _wait(lambda: proc.poll() is not None or (ca.exists() and _listening(port) and _ready(audit)), 30,
                  "listener, CA and filter addon")
        except RuntimeError as exc:
            raise RuntimeError(f"{exc}; log: {_log_excerpt(state_dir)}") from exc
        if proc.poll() is not None:
            raise RuntimeError(f"egress proxy exited: {_log_excerpt(state_dir)}")
        system = next((Path(b) for b in SYSTEM_BUNDLES if Path(b).exists()), None)
        bundle_path.parent.mkdir(parents=True, exist_ok=True)
        with open(bundle_path, "w") as out:
            if system is not None:
                out.write(system.read_text())
            out.write("\n" + ca.read_text())
        bundle_path.chmod(0o444)
        url = f"http://127.0.0.1:{port}"
        agent_env = {"HTTPS_PROXY": url, "HTTP_PROXY": url, "https_proxy": url, "http_proxy": url,
                     "NO_PROXY": "localhost,127.0.0.1", "no_proxy": "localhost,127.0.0.1",
                     "SSL_CERT_FILE": str(bundle_path), "REQUESTS_CA_BUNDLE": str(bundle_path),
                     "CURL_CA_BUNDLE": str(bundle_path), "NODE_EXTRA_CA_CERTS": str(bundle_path)}
        yield agent_env, audit
    finally:
        proc.terminate()
        try:
            proc.wait(timeout=10)
        except subprocess.TimeoutExpired:
            proc.kill()
        log.close()


def _log_excerpt(state_dir: Path) -> str:
    lines = (state_dir / "mitmdump.log").read_text(errors="replace").splitlines()
    return "\n".join(x for x in lines if "client connect" not in x and "client disconnect" not in x)[-1500:]


def _ready(audit: Path) -> bool:
    return any(json.loads(x).get("decision") == "ready" for x in audit.read_text().splitlines() if x.strip())


def _listening(port: int) -> bool:
    with socket.socket() as s:
        return s.connect_ex(("127.0.0.1", port)) == 0
