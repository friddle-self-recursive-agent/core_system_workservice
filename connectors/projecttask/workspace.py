"""Consume one reviewed service delivery from a trusted Console. Produce a source
export for review, never execute release commands or publish unreviewed files."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
from urllib.parse import urlsplit


def check(ok, why):
    if not ok:
        raise ValueError(why)


def work_order(trace, run_id, session, workflow, candidate=False):
    run = trace["run"]
    check(
        run["run"] == run_id
        and run["workflow"] == workflow
        and run["involved"] == "Session/cored/" + session,
        "wrong source",
    )
    check(
        run["type"] == "ChatTaskSubmitted"
        and (
            run["status"] == "converged"
            or (
                candidate
                and run["status"] == "suspended"
                and run["phase"] == "Planning"
                and run["suspendWhy"] == "agent-cli"
            )
        )
        and not run["replayOf"],
        "not a completed task handoff",
    )
    check(
        any(
            h["on"] == "ApprovalGranted"
            and h["from"] == "AwaitingApproval"
            and h.get("actor", "").startswith("user/")
            for h in run["history"]
        ),
        "no approval",
    )
    plans = [
        json.loads(a["summary"]) for a in trace["artifacts"] if a["role"] == "planItem"
    ]
    check(len(plans) == 1, "ambiguous plan")
    plan = plans[0]
    check(
        plan["session"] == session
        and plan["eventId"] == run["eventId"]
        and plan["runner"] == "connectops-codex",
        "unbound plan",
    )
    event = next(e for e in trace["events"] if e["eventId"] == run["eventId"])
    header, _, body = event["note"].partition("\n")
    check(
        event["source"] == "system"
        and body == plan["request"]
        and header.endswith(" preflight=" + plan["preflight"])
        and re.fullmatch("[0-9a-f]{64}", plan["preflight"]),
        "preflight mismatch",
    )
    check(
        run["dedupKey"]
        == "chattask:" + session + ":" + hashlib.sha256(body.encode()).hexdigest()[:8],
        "request mismatch",
    )
    results = [
        json.loads(a["summary"]) for a in trace["artifacts"] if a["role"] == "result"
    ]
    check(results and results[0]["preflight"] == plan["preflight"], "missing preflight")
    if candidate and run["status"] == "suspended":
        # May prepare an isolated, unpublished proposal against the approved
        # request while the design node is pending. No release capability.
        return plan, {}
    check(len(results) > 1, "missing handoff")
    design = results[-1]
    if design.get("status") == "completed" and design.get("sessionId"):
        # Connector summaries can be clipped in the middle of a JSON value.
        # Bind the complete response to this run, node and receipt before use.
        check(
            design["sessionId"] == run.get("sessionId")
            and design.get("decision") == "advance",
            "unmatched session",
        )
        node = next(
            a["node"] for a in reversed(trace["artifacts"]) if a["role"] == "result"
        )
        snapshots = [s for s in run.get("llmSnapshots", []) if s.get("node") == node]
        check(snapshots, "missing handoff transcript")
        snapshot = snapshots[-1]
        full = snapshot["response"]
        check(
            design["summary"]
            and full.startswith(design["summary"])
            and hashlib.sha256(full.encode()).hexdigest() == snapshot["responseHash"],
            "invalid handoff transcript",
        )
        design = json.loads(full.strip().removesuffix("[decision:advance]").strip())[
            "result"
        ]
    check(
        all(
            isinstance(design.get(k), str) and design[k].strip()
            for k in ("goal", "desc", "impl", "verify", "workOrder")
        ),
        "missing design",
    )
    return plan, design


def source_digest(export):
    digest = hashlib.sha256()
    for path in sorted(export.rglob("*")):
        rel = path.relative_to(export)
        if (
            rel.parts[0] == ".resources"
            or "__pycache__" in rel.parts
            or path.suffix == ".pyc"
        ):
            continue
        check(not path.is_symlink(), "review symlinks separately")
        if path.is_file():
            digest.update(str(rel).encode() + b"\0")
            digest.update(hashlib.sha256(path.read_bytes()).digest())
    return digest.hexdigest()


def main():
    p = argparse.ArgumentParser()
    for key in (
        "console",
        "cookie",
        "session",
        "workflow",
        "checkout",
        "image",
        "export",
        "connector",
        "origin",
    ):
        p.add_argument("--" + key, required=True)
    p.add_argument("--run", type=int, required=True)
    p.add_argument("--resources", type=Path)
    p.add_argument(
        "--scope-file",
        type=Path,
        help="operator restrictions on the service portion of the approved work",
    )
    p.add_argument("--candidate", action="store_true")
    p.add_argument(
        "--reviewed-patch",
        type=Path,
        help="apply a reviewed local diff against the same verified base",
    )
    p.add_argument(
        "--feedback", type=Path, help="local reviewer feedback on the approved scope"
    )
    args = p.parse_args()
    url = args.console.rstrip("/") + f"/v1/workflows/runs/{args.run}/trace"
    check(urlsplit(url).scheme == "https", "HTTPS required")
    trace = json.loads(
        subprocess.check_output(
            ["curl", "-fsS", "--max-time", "20", "-b", args.cookie, "--", url]
        )
    )
    plan, design = work_order(
        trace, args.run, args.session, args.workflow, args.candidate
    )

    def git(*cmd):
        return subprocess.check_output(["git", "-C", args.checkout, *cmd])

    remote = git("remote", "get-url", "origin").decode().strip().removesuffix(".git")
    check(
        remote == args.origin.rstrip("/") + "/" + plan["repo"]
        and urlsplit(remote).scheme == "https",
        "wrong working copy",
    )
    check(
        git("rev-parse", "HEAD").decode().strip() == plan["base"]
        and git("ls-remote", "origin", "refs/heads/" + plan["branch"])
        .decode()
        .split()[0]
        == plan["base"],
        "workspace moved",
    )
    export = Path(args.export).resolve()
    export.mkdir(mode=0o700, parents=True, exist_ok=False)
    subprocess.run(
        ["tar", "-xf", "-", "-C", str(export)],
        input=git("archive", plan["base"]),
        check=True,
    )
    if args.resources:
        shutil.copytree(args.resources, export / ".resources")
    if args.reviewed_patch:
        subprocess.run(
            ["git", "apply", "--whitespace=nowarn", "-"],
            cwd=export,
            check=True,
            input=args.reviewed_patch.read_bytes(),
        )
    initial = source_digest(export)
    prompt = (
        """Implement the approved work order in this source export. Do the actual coding, add tests and run the relevant local tests. Do not access network, credentials, devices, or outside services. Do not commit, publish, or run deployment commands. Files under .resources are provided shared dependencies for reuse; copy the relevant resources into the source tree as needed. Keep existing behavior and existing test assertions. Use file and shell tools. Report actual changes, test results, and gaps accurately. Request and specification follow.\n"""
        + json.dumps(
            dict(request=plan["request"], design=design, verify=plan["verify"]),
            ensure_ascii=False,
        )
    )
    if args.scope_file:
        prompt += (
            "\nOperator restrictions apply to the service workspace only. "
            "Never expand the approved scope.\n" + args.scope_file.read_text()
        )
    if args.feedback:
        check(args.reviewed_patch, "feedback requires an existing candidate")
        prompt += (
            "\nReview follow-up for the candidate already in this directory. Limit this pass to the following remaining work only.\n"
            + args.feedback.read_text()
        )
    op = "codex-exec"
    runtime = dict(
        image=args.image,
        auth=json.loads((Path.home() / ".codex/auth.json").read_text()),
    )
    request = dict(op=op, payload=dict(prompt=prompt), runtime=runtime)
    result = subprocess.run(
        [args.connector, op, "--payload-file", "-"],
        input=json.dumps(request).encode(),
        capture_output=True,
        timeout=960,
        env=dict(os.environ, CODEX_SOURCE_EXPORT=str(export)),
    )
    response = json.loads(result.stdout)
    receipt = response.get("result") or {}
    print(
        json.dumps(
            {
                k: receipt.get(k)
                for k in ("sessionId", "status", "summary", "successfulCommands")
            },
            ensure_ascii=False,
        )
    )
    check(
        result.returncode == 0
        and response.get("ok")
        and receipt.get("status") == "completed",
        "connector did not complete",
    )
    check(source_digest(export) != initial, "no source changes, do not publish")


if __name__ == "__main__":
    main()
