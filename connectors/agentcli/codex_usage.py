#!/usr/bin/env python3
"""Optional adapter for legacy Codex connectors that omit usage from receipts."""
import datetime
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import time

FIELDS = ("input_tokens", "cached_input_tokens", "output_tokens", "total_tokens")


def receipt_usage(base, key, session, started):
    if not (re.fullmatch("[0-9a-f]{24}", key) and
            re.fullmatch("[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}", session)):
        return
    root = base / key / "state" / "sessions"
    if root.resolve() != root or root.is_symlink():
        return
    files = list(root.glob("*/*/*/rollout-*-" + session + ".jsonl"))
    if len(files) != 1 or files[0].resolve() != files[0]:
        return
    counts = dict.fromkeys(FIELDS, 0)
    seen, verified, final = set(), False, None
    with files[0].open(encoding="utf-8") as stream:
        for line in stream:
            event = json.loads(line)
            kind = event.get("type")
            payload = event.get("payload") or {}
            if kind == "session_meta":
                ts = datetime.datetime.fromisoformat(event["timestamp"].replace("Z", "+00:00"))
                if payload.get("id") != session or ts.timestamp() < started:
                    return
                verified = True
            elif kind == "token_usage_record":
                rid = payload.get("response_id")
                if not rid:
                    return
                if rid in seen:
                    continue
                seen.add(rid)
                for name in FIELDS:
                    value = payload["usage"][name]
                    if type(value) is not int or value < 0:
                        return
                    counts[name] += value
            elif kind == "event_msg" and payload.get("type") == "token_count":
                final = (payload.get("info") or {}).get("total_token_usage", final)
    if verified and seen and final and all(counts[k] == final.get(k) for k in FIELDS):
        return counts


def enrich(raw, base, started):
    try:
        reply = json.loads(raw)
        result = reply["result"] if reply.get("ok") is True else reply
        if reply.get("ok") is False or "usage" in result:
            return raw
        usage = receipt_usage(base, result["resumeKey"], result["sessionId"], started)
        if usage:
            result["usage"] = usage
            return json.dumps(reply, ensure_ascii=False, separators=(",", ":")).encode()
    except (ValueError, KeyError, AttributeError, OSError, TypeError, OverflowError):
        pass
    return raw


if __name__ == "__main__":
    args = [__file__ + ".connector", *sys.argv[1:]]
    if args[1:2] not in (["codex-exec"], ["codex-prompt"]):
        os.execv(args[0], args)
    started = time.time()
    proc = subprocess.run(args, stdout=subprocess.PIPE, check=False)
    data = proc.stdout
    if proc.returncode == 0:
        data = enrich(data, Path.home() / ".local/share/core-system/agent-sessions", started)
    sys.stdout.buffer.write(data)
    sys.exit(proc.returncode)
