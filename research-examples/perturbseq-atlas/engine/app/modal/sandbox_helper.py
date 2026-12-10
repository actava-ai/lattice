"""Root-side helper executed inside an agent Sandbox (see ``app.modal.sandbox_exec``). Standard library only.

    python sandbox_helper.py launch <user> <cwd> <env.json>   exec argv[5:] as <user> with exactly the env in the file
    python sandbox_helper.py unpack <dest> <user>             extract a tar from stdin into <dest>, owned by <user>
    python sandbox_helper.py pack <dir> <max_bytes> [skip...]  write <dir> as a tar to stdout; regular files and dirs
                                                               only; large files in subdirectories are left out
    python sandbox_helper.py kill <user>                      SIGKILL every process of <user> (repeated sweeps)
"""

import hashlib
import io
import json
import os
import pwd
import signal
import stat
import sys
import tarfile
import time
from pathlib import Path


def launch(user: str, cwd: str, env_file: str, argv: list[str]) -> None:
    env = json.loads(Path(env_file).read_text())
    os.unlink(env_file)  # the credential-bearing env file never outlives the launch
    pw = pwd.getpwnam(user)
    os.setgroups([])
    os.setgid(pw.pw_gid)
    os.setuid(pw.pw_uid)
    os.chdir(cwd)
    os.execvpe(argv[0], argv, env)


def unpack(dest: str, user: str) -> None:
    pw = pwd.getpwnam(user)
    Path(dest).mkdir(parents=True, exist_ok=True)
    with tarfile.open(fileobj=sys.stdin.buffer, mode="r|") as tar:
        tar.extractall(dest, filter="data")
    for root, dirs, files in os.walk(dest):
        for name in [*dirs, *files]:
            os.lchown(os.path.join(root, name), pw.pw_uid, pw.pw_gid)
    os.lchown(dest, pw.pw_uid, pw.pw_gid)


def _sha256(path: str) -> str:
    h = hashlib.sha256()
    with open(path, "rb") as fh:
        for chunk in iter(lambda: fh.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def pack(src: str, max_bytes: int, skip: set[str]) -> None:
    dropped, removed = {}, []
    with tarfile.open(fileobj=sys.stdout.buffer, mode="w|") as tar:
        for root, dirs, files in os.walk(src, followlinks=False):
            for name in sorted([*dirs, *files]):
                p = os.path.join(root, name)
                rel = os.path.relpath(p, src)
                st = os.lstat(p)
                if stat.S_ISDIR(st.st_mode):
                    tar.add(p, arcname=rel, recursive=False)
                elif not stat.S_ISREG(st.st_mode) or st.st_nlink > 1:
                    removed.append(rel)  # links and special files never leave the sandbox
                elif rel in skip:
                    continue
                elif "/" in rel and st.st_size > max_bytes:
                    dropped[rel] = {"bytes": st.st_size, "sha256": _sha256(p)}
                else:
                    tar.add(p, arcname=rel, recursive=False)
            dirs[:] = [d for d in dirs if not os.path.islink(os.path.join(root, d))]
        meta = json.dumps({"dropped": dropped, "removed": removed}).encode()
        info = tarfile.TarInfo(".d1k_pack.json")
        info.size = len(meta)
        tar.addfile(info, io.BytesIO(meta))


def kill(user: str, rounds: int = 5) -> None:
    uid, total = pwd.getpwnam(user).pw_uid, 0
    for _ in range(rounds):
        found = 0
        for d in os.listdir("/proc"):
            if not d.isdigit():
                continue
            try:
                if os.stat(f"/proc/{d}").st_uid == uid:
                    os.kill(int(d), signal.SIGKILL)
                    found += 1
            except (FileNotFoundError, ProcessLookupError, PermissionError):
                continue
        total += found
        if not found:
            break
        time.sleep(0.2)
    print(total)


if __name__ == "__main__":
    mode, *args = sys.argv[1:]
    if mode == "launch":
        launch(args[0], args[1], args[2], args[3:])
    elif mode == "unpack":
        unpack(args[0], args[1])
    elif mode == "pack":
        pack(args[0], int(args[1]), set(args[2:]))
    elif mode == "kill":
        kill(args[0])
    else:
        raise SystemExit(f"unknown mode {mode}")
