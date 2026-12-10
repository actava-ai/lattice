"""Run agent turns inside a Modal Sandbox whose only permitted egress is a tunnel to the task's filtering proxy.

Modal Functions cannot restrict egress (no per-destination allowlist; ``unshare`` and iptables are unavailable), so
the parent function keeps the proxy, the transcripts and every root-side step (validation, sanitizing,
persistence), and runs only the agent CLI in a Sandbox created with ``cidr_allowlist=[<tunnel ip>/32]``. The CLI's
stdout streams back to the parent, so the transcript never exists where the agent can touch it. After each turn
the agent's processes are killed and its work directory is pulled back (regular files and directories only).
"""

from __future__ import annotations

import contextlib
import io
import json
import shutil
import socket
import subprocess
import sys
import tarfile
import threading
import time
from pathlib import Path

HELPER = "/root/d1k_sandbox_helper.py"  # written at open: local sources are mounted into Functions, not Sandboxes
SANDBOX_CA = "/etc/d1k/ca-bundle.pem"
RELAY_PORT = 8899
PROXY_VARS = ("HTTPS_PROXY", "HTTP_PROXY", "https_proxy", "http_proxy")
CA_VARS = ("SSL_CERT_FILE", "REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE", "NODE_EXTRA_CA_CERTS")


def _relay(target_port: int) -> subprocess.Popen:
    """The proxy listens on loopback; the tunnel needs a non-loopback listener, so relay 0.0.0.0 -> proxy."""
    code = f"""
import socket, threading
def pipe(a, b):
    try:
        while (d := a.recv(65536)):
            b.sendall(d)
    except OSError:
        pass
    finally:
        a.close(); b.close()
s = socket.socket(); s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
s.bind(("0.0.0.0", {RELAY_PORT})); s.listen(256)
while True:
    c, _ = s.accept()
    try:
        u = socket.create_connection(("127.0.0.1", {target_port}))
    except OSError:
        c.close(); continue
    threading.Thread(target=pipe, args=(c, u), daemon=True).start()
    threading.Thread(target=pipe, args=(u, c), daemon=True).start()
"""
    return subprocess.Popen([sys.executable, "-c", code], start_new_session=True)


def _tar_dir(src: Path) -> bytes:
    buf = io.BytesIO()
    with tarfile.open(fileobj=buf, mode="w") as tar:
        tar.add(src, arcname=".")
    return buf.getvalue()


class SandboxExecutor:
    """Executes the runner's turns in one Sandbox per attempt. Use :meth:`open`."""

    def __init__(self, sb, proxy_url: str, user: str):
        self.sb, self.proxy_url, self.user = sb, proxy_url, user
        self.dropped: dict = {}
        self.removed: list[str] = []
        self.skip: set[str] = set()

    @classmethod
    @contextlib.contextmanager
    def open(cls, app, image, proxy_env: dict, volumes: dict, user: str, timeout_s: int, cpu: float = 2,
             memory: int = 8192):
        import modal

        port = int(proxy_env["HTTPS_PROXY"].rsplit(":", 1)[1])
        relay = _relay(port)
        try:
            with modal.forward(RELAY_PORT, unencrypted=True) as tunnel:
                host, tport = tunnel.tcp_socket
                ip = socket.gethostbyname(host)
                sb = modal.Sandbox.create("sleep", str(timeout_s), app=app, image=image, timeout=timeout_s,
                                          volumes=volumes, cpu=cpu, memory=memory, outbound_cidr_allowlist=[f"{ip}/32"])
                try:
                    ex = cls(sb, f"http://{ip}:{tport}", user)
                    ex._root("chmod 700 /root && mkdir -p /etc/d1k /work && chmod 755 /work")
                    ex._write_root_file(SANDBOX_CA, Path(proxy_env["SSL_CERT_FILE"]).read_bytes(), mode="444")
                    ex._write_root_file(HELPER, Path(__file__).with_name("sandbox_helper.py").read_bytes())
                    yield ex
                finally:
                    sb.terminate()
        finally:
            relay.terminate()

    # -- sandbox primitives ------------------------------------------------------------------------------
    def _exec(self, *args: str, stdin: bytes | None = None, timeout: int = 600):
        import modal

        p = self.sb.exec(*args, text=False, timeout=timeout)
        try:
            for i in range(0, len(stdin or b""), 1 << 20):  # the stream buffer must be drained per chunk
                p.stdin.write(stdin[i:i + (1 << 20)])
                p.stdin.drain()
            p.stdin.write_eof()
            p.stdin.drain()
        except modal.exception.ConflictError as exc:  # the process exited before reading its input
            p.wait()
            raise RuntimeError(f"sandbox: {args[:3]} exited early ({p.returncode}): "
                               f"{p.stderr.read().decode(errors='replace')[-800:]}") from exc
        return p

    def _root(self, cmd: str) -> str:
        p = self._exec("bash", "-c", cmd)
        p.wait()
        out = p.stdout.read().decode(errors="replace")
        if p.returncode != 0:
            raise RuntimeError(f"sandbox: {cmd!r} failed: {p.stderr.read().decode(errors='replace')[-500:]}")
        return out

    def _write_root_file(self, path: str, data: bytes, mode: str = "600") -> None:
        p = self._exec("bash", "-c", f"umask 077; cat > {path} && chmod {mode} {path}", stdin=data)
        p.wait()
        if p.returncode != 0:
            raise RuntimeError(f"sandbox: writing {path} failed")

    # -- runner interface --------------------------------------------------------------------------------
    def env(self, env: dict) -> dict:
        """Point the agent at the tunnelled proxy and the in-sandbox CA bundle."""
        env = dict(env)
        for k in PROXY_VARS:
            env[k] = self.proxy_url
        env["NO_PROXY"] = env["no_proxy"] = "localhost,127.0.0.1"
        for k in CA_VARS:
            env[k] = SANDBOX_CA
        return env

    def push(self, local: Path, remote: str | None = None) -> None:
        """Copy a parent directory into the sandbox at the same path, owned by the agent user."""
        p = self._exec("python", HELPER, "unpack", remote or str(local), self.user, stdin=_tar_dir(local),
                       timeout=1800)
        p.wait()
        if p.returncode != 0:
            raise RuntimeError(f"sandbox: push {local} failed: {p.stderr.read().decode(errors='replace')[-500:]}")

    def run(self, cmd: list[str], env: dict, cwd: Path, prompt: str, events_fh, timeout_s: int) -> tuple:
        """One CLI turn. Returns (exit_code, timed_out, stderr)."""
        env_file = f"/root/turn-env-{time.monotonic_ns()}.json"
        self._write_root_file(env_file, json.dumps(env).encode())
        p = self._exec("python", HELPER, "launch", self.user, str(cwd), env_file, *cmd, stdin=prompt.encode(),
                       timeout=timeout_s + 120)
        err: list[bytes] = []
        pumps = [threading.Thread(target=lambda: [events_fh.write(c) for c in p.stdout], daemon=True),
                 threading.Thread(target=lambda: err.append(p.stderr.read()), daemon=True)]
        for t in pumps:
            t.start()
        deadline, timed_out = time.monotonic() + timeout_s, False
        while p.poll() is None:
            if time.monotonic() > deadline:
                timed_out = True
                break
            time.sleep(1)
        self.kill()
        for t in pumps:
            t.join(timeout=60)
        return (None if timed_out else p.returncode), timed_out, b"".join(err)

    def kill(self) -> None:
        self._root(f"python {HELPER} kill {self.user}")

    def pull(self, remote: Path, local: Path, max_bytes: int) -> None:
        """Mirror the sandbox work directory into ``local`` (after the agent's processes are dead)."""
        p = self._exec("python", HELPER, "pack", str(remote), str(max_bytes), *sorted(self.skip), timeout=3600)
        data = p.stdout.read()
        p.wait()
        if p.returncode != 0:
            raise RuntimeError(f"sandbox: pull failed: {p.stderr.read().decode(errors='replace')[-500:]}")
        for child in local.iterdir():
            shutil.rmtree(child) if child.is_dir() and not child.is_symlink() else child.unlink()
        with tarfile.open(fileobj=io.BytesIO(data), mode="r") as tar:
            meta = json.load(tar.extractfile(".d1k_pack.json"))
            members = [m for m in tar.getmembers() if m.name != ".d1k_pack.json"]
            tar.extractall(local, members=members, filter="data")
        self.dropped.update(meta["dropped"])
        self.removed = sorted(set(self.removed) | set(meta["removed"]))
