#!/usr/bin/env python3
"""Run a configured foreground ConnectorOps worker in its assigned checkout."""
from concurrent.futures import ThreadPoolExecutor, TimeoutError
from contextlib import ExitStack
import datetime
import re
import fcntl
import hashlib
import json
import os
from pathlib import Path
import socket
import subprocess
import sys
import urllib.error
import urllib.request
import uuid


def git(root, *args):
    return subprocess.check_output(["git", "-C", root, *args], stderr=subprocess.DEVNULL)


def changed_paths(root, base):
    tracked = git(root, "diff", "--no-ext-diff", "--no-renames", "--name-only", "-z", base, "--")
    untracked = git(root, "ls-files", "--others", "--exclude-standard", "-z")
    return sorted({p.decode() for p in (tracked + untracked).split(b"\0") if p})


def check_paths(unit, paths):
    roots = [p.rstrip("/") for p in unit["writePaths"]]
    for p in paths:
        if not any(r == "." or p == r or p.startswith(r + "/") for r in roots):
            raise ValueError("candidate contains paths outside the assigned unit")


def observe(origin, state, lock, session=""):
    return dict(origin, process=state, workspaceLock=lock, session=session,
                pod=os.getenv("POD_NAME", ""), workerId=socket.gethostname(),
                observedAt=datetime.datetime.now(datetime.timezone.utc).isoformat())


def post(report):
    url = os.getenv("CORED_WORKER_REPORT_URL")
    token = os.getenv("CORED_WORKER_REPORT_TOKEN")
    if url and token:
        request = urllib.request.Request(url, json.dumps(report).encode(), headers={
            "Content-Type": "application/json", "X-Agent-Question-Token": token,
        })
        try:
            with urllib.request.urlopen(request, timeout=4):
                pass
        except (OSError, urllib.error.HTTPError):
            print("worker observation could not be delivered", file=sys.stderr)


def read_reply(child, events, fallback):
    # Drain stdout while the supervisor continues sending heartbeats.
    try:
        first = child.stdout.read(1)
        if events and first == b"\x1e":
            line = child.stdout.readline(512)
            if not line.endswith(b"\n"):
                raise ValueError("invalid session notice")
            notice = json.loads(line)
            sid = notice.get("sessionId") if isinstance(notice, dict) else None
            if not isinstance(sid, str) or not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_.-]{0,127}", sid):
                raise ValueError("invalid session notice")
            fallback["sessionId"] = sid
            print("\x1e" + json.dumps({"sessionId": sid}), flush=True)
            first = b""
        body = first + child.stdout.read((512 << 10) + 1)
        if len(body) > 512 << 10:
            raise ValueError("oversized worker reply")
        return body
    except (OSError, ValueError):
        child.kill()
        raise


def run():
    # A synchronized tree travels on stdin, never via an argv string.
    limit = 64 << 20
    raw = sys.stdin.buffer.read(limit + 1)
    if len(raw) > limit:
        raise ValueError("oversized envelope")
    envelope = json.loads(raw)
    if sys.argv[1:] != [envelope["op"], "--payload-file", "-"]:
        raise ValueError("unexpected invocation")
    payload = envelope["payload"]
    if len(raw) > 1 << 20 and not payload.get("contextDirectory"):
        raise ValueError("oversized envelope")
    assignment = payload["delivery"]
    unit = assignment["unit"]
    origin = {k: payload["execution"][k] for k in ("plan", "run", "node", "attempt")}
    config = json.loads(Path(os.environ["CORED_DELIVERY_CONFIG"]).read_text())
    root = Path(config["repos"][unit["repo"]]).resolve(strict=True)
    if root != Path(os.fsdecode(git(root, "rev-parse", "--show-toplevel")).strip()).resolve():
        raise ValueError("a dedicated checkout root is required")
    program = Path(config["operations"][envelope["op"]]).resolve(strict=True)
    lock_dir = Path(config["lockDirectory"]).resolve(strict=True)
    lock_name = hashlib.sha256(os.fsencode(root)).hexdigest() + ".lock"
    outcome = {"ok": True, "result": {"sessionId": "supervisor-" + uuid.uuid4().hex,
                                       "decision": "blocked", "status": "failed"}}
    result = outcome["result"]
    fallback_id = result["sessionId"]
    with (lock_dir / lock_name).open("a+b") as lock, ExitStack() as resources:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        try:
            base = os.fsdecode(git(root, "rev-parse", "HEAD")).strip()
            check_paths(unit, changed_paths(root, base))
            child_env = os.environ.copy()
            child_env.pop("CORED_WORKER_REPORT_TOKEN", None)
            child_env.pop("CORED_CONTEXT_TOKEN", None)
            child_env.pop("CORED_CONTEXT_DIR", None)
            bundle = payload.pop("contextDirectory", None)
            if bundle is not None:
                from context_directory import install
                folder = resources.enter_context(install(bundle, lock_dir))
                child_env["CORED_CONTEXT_DIR"] = str(folder)
            token = payload.pop("contextToken", None)
            if token:
                if not child_env.get("CORED_CONTEXT_ADDR"):
                    raise ValueError("missing context callback address")
                child_env["CORED_CONTEXT_TOKEN"] = token
            if token or bundle is not None:
                raw = json.dumps(envelope, ensure_ascii=False).encode()
            with subprocess.Popen([program, *sys.argv[1:]], cwd=root, env=child_env,
                                  pass_fds=(lock.fileno(),), stdin=subprocess.PIPE, stdout=subprocess.PIPE) as child:
                post(observe(origin, "running", "held"))
                with ThreadPoolExecutor(max_workers=1) as pool:
                    reader = pool.submit(read_reply, child, envelope.get("sessionEvents") is True, result)
                    with child.stdin:
                        child.stdin.write(raw)
                    while True:
                        try:
                            stdout = reader.result(timeout=30)
                            child.wait(timeout=30)
                            break
                        except (TimeoutError, subprocess.TimeoutExpired):
                            post(observe(origin, "running", "held"))
                if child.returncode:
                    raise ValueError("worker failed")
            reply = json.loads(stdout)
            if not reply.get("ok") or not reply["result"].get("sessionId"):
                raise ValueError("worker did not return a session receipt")
            if result["sessionId"] != fallback_id and result["sessionId"] != reply["result"]["sessionId"]:
                raise ValueError("session receipt mismatch")
            result = reply["result"]
            result.pop("contextDirectorySHA256", None)
            if bundle is not None:
                result["contextDirectorySHA256"] = bundle["sha256"]
            paths = changed_paths(root, base)
            check_paths(unit, paths)
            result["writeSet"] = {"repo": unit["repo"], "inputDigest": assignment["digest"], "paths": paths}
        except (OSError, KeyError, TypeError, AttributeError, ImportError, ValueError, subprocess.SubprocessError):
            result.update(status="failed", decision="blocked", summary="Worker or checkout verification failed")
    # The foreground worker has exited and flock is released before this observation.
    result["worker"] = observe(origin, "exited", "released", result["sessionId"])
    post(result["worker"])
    return {"ok": True, "result": result}


if __name__ == "__main__":
    try:
        print(json.dumps(run()))
    except (IndexError, KeyError, ValueError, OSError, subprocess.SubprocessError):
        print(json.dumps({"ok": False, "error": "Delivery worker could not claim the configured checkout"}))
