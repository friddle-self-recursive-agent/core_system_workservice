"""Trusted, single-host receiver for approved Console work orders.

Profiles live outside the checkout. Neither chat text nor a plan may select
an executable, writable checkout, credentials, image, or target cluster.
"""

import argparse
import fcntl
import hashlib
import json
import os
import re
import shutil
import subprocess
import sys
import time
from pathlib import Path
from urllib.parse import quote, urlsplit

from workspace import check, source_digest, work_order


def invoke(argv, cwd=None, data=None, timeout=60):
    return subprocess.run(
        argv, input=data, cwd=cwd, stdout=subprocess.PIPE, check=True, timeout=timeout
    ).stdout


def git(cwd, *args):
    return (
        invoke(["git", "-c", "core.hooksPath=/dev/null", *args], cwd).decode().strip()
    )


def remote(repo, branch):
    return git(
        repo, "ls-remote", "--exit-code", "origin", "refs/heads/" + branch
    ).split()[0]


def save(path, state):
    tmp = path.with_suffix(".tmp")
    with tmp.open("w") as f:
        json.dump(state, f, ensure_ascii=False, indent=2)
        f.flush()
        os.fsync(f.fileno())
    tmp.replace(path)


def tasks(events, profile):
    for e in events:
        item = e["data"]
        if (
            e["type"] == "assistant/task"
            and e["seq"] >= profile["firstSeq"]
            and item.get("workflow") == profile["workflow"]
            and not item.get("dryRun")
            and not item.get("blocked")
            and int(item.get("run") or 0) > 0
        ):
            yield item["run"], item["eventId"]


def authorize(trace, run, event, cfg):
    plan, design = work_order(trace, run, cfg["session"], cfg["workflow"])
    check(
        plan["eventId"] == event
        and all(
            plan[k] == cfg["binding"][k]
            for k in ("service", "repo", "branch", "project", "verify", "release")
        ),
        "outside service binding",
    )
    approved = [
        h["actor"]
        for h in trace["run"]["history"]
        if h["on"] == "ApprovalGranted" and h["from"] == "AwaitingApproval"
    ]
    check(
        len(approved) == 1 and approved[0] in cfg["approvers"],
        "approval outside trust policy",
    )
    check(
        len(plan["docs"]) == 4 and re.fullmatch("[a-f0-9]{40}", plan["base"]),
        "invalid baseline",
    )
    return plan, approved[0]


def integrate_review(repo, record, review):
    """Bind a host review amendment to a single immutable source export."""
    check(
        review.get("run") == record["run"] and review.get("source") == record["source"],
        "review amendment does not match the implementation",
    )
    patch = Path(review["path"]).read_bytes()
    check(
        patch and hashlib.sha256(patch).hexdigest() == review["sha256"],
        "review amendment changed",
    )
    invoke(["git", "apply", "--index", "--whitespace=error", "-"], repo, data=patch)
    check(
        not git(repo, "diff", "--cached", "--diff-filter=DT", "--name-only"),
        "unsupported review deletion or type change",
    )


class Receiver:
    def __init__(self, cfg):
        self.cfg = cfg
        self.root = Path(cfg["state"]).resolve()
        self.root.mkdir(mode=0o700, parents=True, exist_ok=True)
        self.route = "chat/sessions/" + quote(cfg["session"], safe="")
        check(urlsplit(cfg["console"]).scheme == "https", "HTTPS required")

    def api(self, path, body=None):
        argv = ["curl", "-fsS", "--max-time", "45", "-b", self.cfg["cookie"]]
        if body is not None:
            argv += ["-H", "Content-Type: application/json", "--data-binary", "@-"]
        return json.loads(
            invoke(
                argv + ["--", self.cfg["console"].rstrip("/") + "/v1/" + path],
                data=json.dumps(body).encode() if body is not None else None,
            )
        )

    def snapshot(self, run, event):
        trace = self.api(f"workflows/runs/{run}/trace")
        if trace["run"]["status"] != "converged":
            return None
        plan, actor = authorize(trace, run, event, self.cfg)
        for path, revision in plan["docs"].items():
            check(
                ".." not in path.split("/") and path.startswith("core/"),
                "invalid design path",
            )
            check(
                self.api("design-docs/" + quote(path, safe="/"))["sha"] == revision,
                "design revision changed",
            )
        return plan, actor

    def develop(self, run, folder):
        args = [
            sys.executable,
            str(Path(__file__).with_name("workspace.py")),
            "--run",
            str(run),
            "--export",
            str(folder / "source"),
        ]
        for k in (
            "console",
            "cookie",
            "session",
            "workflow",
            "checkout",
            "image",
            "connector",
            "origin",
            "scope-file",
        ):
            if k in self.cfg:
                args += ["--" + k, str(self.cfg[k])]
        receipt = json.loads(invoke(args, timeout=1000))
        save(folder / "implementation.json", receipt)
        check(
            receipt["status"] == "completed"
            and receipt["sessionId"]
            and receipt["successfulCommands"] > 0,
            "incomplete implementation",
        )
        return receipt["sessionId"]

    def collect(self, run, event, folder):
        path = folder / "state.json"
        if path.exists():
            record = json.loads(path.read_text())
            check(
                record["event"] == event
                and record["service"] == self.cfg["binding"]["service"],
                "state collision",
            )
            return record
        snap = self.snapshot(run, event)
        if snap is None:
            return None
        plan, approver = snap
        record = dict(
            run=run,
            event=event,
            service=plan["service"],
            base=plan["base"],
            preflight=plan["preflight"],
            approver=approver,
            stage="implementing",
        )
        folder.mkdir(mode=0o700, exist_ok=True)
        save(path, record)
        record["sessionId"] = self.develop(run, folder)
        record["source"] = source_digest(folder / "source")
        record["stage"] = "implemented"
        save(path, record)
        return record

    def poll(self, approve=None, hold_report=False):
        with (self.root / "lock").open("w") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            events = self.api(self.route)["events"]
            for run, event in tasks(events, self.cfg):
                folder = self.root / str(run)
                record = self.collect(run, event, folder)
                if record is not None:
                    self.progress(record, folder, approve, hold_report)
                    print(run, record["stage"], record.get("digest", ""), flush=True)

    def candidate(self, record, folder):
        cfg = self.cfg
        src, repo = folder / "source", folder / "checkout"
        check(source_digest(src) == record["source"], "source changed")
        origin = cfg["origin"].rstrip("/") + "/" + cfg["binding"]["repo"] + ".git"
        check(
            urlsplit(origin).scheme == "https" and not urlsplit(origin).username,
            "untrusted origin",
        )
        if not repo.exists():
            invoke(
                [
                    "git",
                    "clone",
                    "--quiet",
                    "--no-checkout",
                    "--single-branch",
                    "--branch",
                    cfg["binding"]["branch"],
                    "--",
                    origin,
                    str(repo),
                ]
            )
        check(git(repo, "remote", "get-url", "origin") == origin, "changed origin")
        check(git(repo, "rev-parse", "HEAD") == record["base"], "branch changed")
        git(repo, "checkout", "--quiet", "--detach", record["base"])
        # No build hooks or tools from the export run on this host. Import only
        # approved ordinary files. Never copy VCS metadata or ignored leftovers.
        allowed = {Path(k) for k in cfg["paths"]}
        check(
            allowed
            and all(
                not k.is_absolute() and ".." not in k.parts and ".git" not in k.parts
                for k in allowed
            ),
            "unsafe paths",
        )
        for path in sorted(src.rglob("*")):
            rel = path.relative_to(src)
            if path.is_dir() or "__pycache__" in rel.parts or path.suffix == ".pyc":
                continue
            check(path.is_file() and ".git" not in rel.parts, "invalid export")
            dest = repo / rel
            check(dest.resolve() == dest, "unsafe target")
            if dest.is_file() and path.read_bytes() == dest.read_bytes():
                continue
            check(rel in allowed, "out-of-policy change: " + str(rel))
            dest.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(path, dest)
        tracked = invoke(["git", "ls-files", "-z"], repo).decode().split("\0")
        check(
            all((src / k).is_file() for k in tracked if k), "deletion requires review"
        )
        git(repo, "add", "--", *[str(k) for k in allowed if (repo / k).is_file()])
        if cfg.get("reviewedPatch"):
            integrate_review(repo, record, cfg["reviewedPatch"])
        git(repo, "diff", "--cached", "--check")
        tree = git(repo, "write-tree")
        diff = invoke(
            ["git", "diff", "--cached", "--binary", "--no-ext-diff", record["base"]],
            repo,
        )
        check(
            diff
            and set(git(repo, "diff", "--cached", "--name-only").splitlines())
            <= set(cfg["paths"]),
            "empty or unapproved changes",
        )
        (folder / "review.patch").write_bytes(diff)
        return tree

    def verify(self, folder, tree):
        import tempfile

        check(self.cfg["tests"], "missing tests")
        with tempfile.TemporaryDirectory(dir=folder) as tmp:
            exported = invoke(["git", "archive", tree], folder / "checkout")
            invoke(["tar", "-xf", "-", "-C", tmp], data=exported)
            mount = ["--mount", f"type=bind,src={tmp},dst=/workspace,readonly"]
            for host, path in self.cfg.get("fixtures", {}).items():
                check(
                    not Path(path).is_absolute()
                    and ".." not in Path(path).parts
                    and not (Path(tmp) / path).exists(),
                    "fixture must not hide source",
                )
                dest = Path(tmp) / path
                check(dest.resolve() == dest, "unsafe fixture path")
                shutil.copy2(host, dest)
            with (folder / "test.log").open("wb") as log:
                for cmd in self.cfg["tests"]:
                    subprocess.run(
                        [
                            "docker",
                            "run",
                            "--rm",
                            "--pull=never",
                            "--network=none",
                            "--read-only",
                            "--cap-drop=ALL",
                            "--security-opt=no-new-privileges",
                            "--pids-limit=256",
                            "--tmpfs",
                            "/tmp:rw,nosuid,nodev,mode=1777",
                            "--user",
                            "node",
                            *mount,
                            "--workdir",
                            "/workspace",
                            "--entrypoint",
                            cmd[0],
                            self.cfg["image"],
                            *cmd[1:],
                        ],
                        stdout=log,
                        stderr=subprocess.STDOUT,
                        check=True,
                        timeout=240,
                    )
        return hashlib.sha256((folder / "test.log").read_bytes()).hexdigest()

    def confirm(self, record, repo):
        plan, actor = self.snapshot(record["run"], record["event"])
        check(
            actor == record["approver"]
            and plan["base"] == record["base"]
            and plan["preflight"] == record["preflight"],
            "authorization changed",
        )
        check(
            git(repo, "write-tree") == record["tree"]
            and not git(repo, "diff", "--name-only"),
            "candidate changed",
        )
        check(
            not git(repo, "ls-files", "--others"),
            "unexpected files in release checkout",
        )
        return plan["branch"]

    def progress(self, r, folder, approve, hold_report=False):
        repo = folder / "checkout"
        path = folder / "state.json"
        if r["stage"] == "implemented":
            tree = self.candidate(r, folder)
            r.update(tree=tree, stage="testing")
            save(path, r)
        if r["stage"] == "testing":
            tests = self.verify(folder, r["tree"])
            r.update(tests=tests, stage="review")
            r["digest"] = self.review_digest(r)
            save(path, r)
        if r["stage"] == "review":
            if approve != r["digest"]:
                return
            check(approve == self.review_digest(r), "review no longer matches")
            check(
                hashlib.sha256((folder / "test.log").read_bytes()).hexdigest()
                == r["tests"],
                "test log changed",
            )
            branch = self.confirm(r, repo)
            check(
                remote(repo, branch) == r["base"] == git(repo, "rev-parse", "HEAD"),
                "stale base",
            )
            sha = git(
                repo,
                "commit-tree",
                r["tree"],
                "-p",
                r["base"],
                "-m",
                f"Implement approved service delivery #{r['run']}",
            )
            r.update(commit=sha, stage="approved")
            save(path, r)
        if r["stage"] == "approved":
            branch = self.confirm(r, repo)
            sha = r["commit"]
            check(
                git(repo, "rev-parse", sha + "^{tree}") == r["tree"]
                and git(repo, "rev-parse", sha + "^") == r["base"],
                "wrong candidate",
            )
            git(repo, "checkout", "--quiet", "--detach", sha)
            if remote(repo, branch) == r["base"]:
                git(repo, "push", "origin", sha + ":refs/heads/" + branch)
            check(remote(repo, branch) == sha, "branch diverged")
            r.update(stage="publishing")
            save(path, r)
            # A crash or an uncertain exit from an external publisher is never
            # an instruction to publish again. Recovery goes through probe only.
            invoke(
                [self.cfg["releaseAdapter"], str(repo), r["base"], sha], timeout=1200
            )
        if r["stage"] == "publishing":
            sha = r["commit"]
            check(
                remote(repo, self.cfg["binding"]["branch"]) == sha,
                "branch moved since release",
            )
            proof = json.loads(invoke([self.cfg["probe"], sha, r["base"]], timeout=180))
            validate_proof(proof, sha, self.cfg["target"])
            r.update(
                stage="verified",
                image=proof["image"],
                target=proof["target"],
                version=proof["version"],
            )
            save(path, r)
        if r["stage"] in ("verified", "reported") and self.cfg.get("evidence"):
            if time.time() - r.get("observedAt", 0) >= 300:
                # The paired host can refresh observations, never republish a
                # superseded commit. Skip historical releases on later scans.
                if remote(repo, self.cfg["binding"]["branch"]) == r["commit"]:
                    from evidence import refresh

                    refresh(self, r["run"])
                    r["observedAt"] = int(time.time())
                    save(path, r)
                else:
                    check(
                        r["stage"] == "reported", "release superseded before reporting"
                    )
        if r["stage"] == "verified" and not hold_report:
            self.report(r)
            r["stage"] = "reported"
            save(path, r)
        check(
            r["stage"] != "implementing",
            "interrupted implementation: inspect the isolated export before recovery",
        )

    def review_digest(self, r):
        return hashlib.sha256(
            json.dumps(
                [self.cfg, r["preflight"], r["run"], r["tree"], r["tests"]],
                sort_keys=True,
            ).encode()
        ).hexdigest()

    def report(self, r):
        msg = (
            f"纯聊天，系统发布验收记录。来源 {self.cfg['session']}，运行 #{r['run']}，实例 {r['service']}，"
            f"审批 {r['approver']}，预检 {r['preflight']}，工作区会话 {r['sessionId']}，"
            f"仓库 {self.cfg['binding']['repo']}，基线及回退点 {r['base']}，"
            f"隔离检查 {len(self.cfg['tests'])} 组通过，日志 SHA256 {r['tests']}，提交 {r['commit']}，"
            f"镜像 {r['image']}，目标 {r['target']}，滚动完成，在线版本 {r['version']}。请仅确认收到。"
        )
        session = self.api(self.route)

        def seen(s):
            return any(
                e["type"] == "user/message"
                and any(p.get("text") == msg for p in e["data"]["content"])
                for e in s["events"]
            )

        if not seen(session):
            check(
                not any(
                    session.get(k) for k in ("workflowAuthoring", "target", "draft")
                ),
                "session busy",
            )
            self.api(self.route + "/messages", dict(text=msg))
        check(seen(self.api(self.route)), "receipt not confirmed")


def validate_proof(proof, sha, target):
    check(
        proof["commit"] == sha
        and proof["version"] == sha[:12]
        and proof["target"] == target
        and re.fullmatch("sha256:[0-9a-f]{64}", proof["image"])
        and proof["healthy"] is True
        and proof["rolledOut"] is True,
        "release not verified",
    )


def main():
    p = argparse.ArgumentParser()
    p.add_argument("profile", type=Path)
    p.add_argument(
        "--approve", help="digest of the reviewed candidate, tests and host policy"
    )
    p.add_argument("--watch", type=int, help="polling interval in seconds")
    p.add_argument(
        "--hold-report",
        action="store_true",
        help="wait for independent acceptance before sending evidence",
    )
    args = p.parse_args()
    os.umask(0o077)
    receiver = Receiver(json.loads(args.profile.read_text()))
    while True:
        try:
            receiver.poll(args.approve, args.hold_report)
        except (
            subprocess.CalledProcessError,
            subprocess.TimeoutExpired,
            ValueError,
            OSError,
        ) as exc:
            if not args.watch:
                raise
            print("delivery paused", type(exc).__name__, file=sys.stderr, flush=True)
        if not args.watch:
            return
        time.sleep(max(10, args.watch))


if __name__ == "__main__":
    main()
