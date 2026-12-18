"""Pair a live Kubernetes observation with an independently tested release.

Run on a trusted host only. Cluster credentials, origins, selectors and the
destination come exclusively from the reviewed operator profile.
"""

import argparse
import hashlib
import json
import os
import time
from pathlib import Path
from urllib.parse import quote, urlsplit

from dispatcher import (
    Receiver,
    authorize,
    check,
    git,
    invoke,
    remote,
    save,
    validate_proof,
)


def rollout(deploy, pods, name, digest):
    status = deploy["status"]
    spec = deploy["spec"]
    check(
        status["observedGeneration"] == deploy["metadata"]["generation"],
        "generation pending",
    )
    replicas = spec["replicas"]
    check(
        replicas > 0
        and replicas
        == status["updatedReplicas"]
        == status["readyReplicas"]
        == status["availableReplicas"],
        "rollout pending",
    )
    (image,) = [
        c["image"] for c in spec["template"]["spec"]["containers"] if c["name"] == name
    ]
    check(image.endswith("@" + digest), "image drift")
    live = [p for p in pods if not p["metadata"].get("deletionTimestamp")]
    check(len(live) == replicas, "replica count changed")
    for pod in live:
        (declared,) = [
            c["image"] for c in pod["spec"]["containers"] if c["name"] == name
        ]
        (current,) = [
            c for c in pod["status"]["containerStatuses"] if c["name"] == name
        ]
        check(
            current["ready"]
            and declared == image
            and current["imageID"].removeprefix("docker-pullable://") == image,
            "unexpected running image",
        )
    return dict(
        replicas=replicas,
        updated=status["updatedReplicas"],
        ready=status["readyReplicas"],
        deploymentImage=image.split("@")[-1],
        podImageID=current["imageID"].split("@")[-1],
    )


# The operator already has write access to this deployment. The process serving
# Chat only needs to read the resulting file, never a cluster admin credential.
STORE = """
import os, sys, tempfile, pathlib, json
p=pathlib.Path(os.environ["CORE_SYSTEM_DELIVERY_EVIDENCE"])
raw=sys.stdin.buffer.read(32769)
v=json.loads(raw)
if not p.is_absolute() or len(raw)>32768 or type(v['run']) is not int or v["run"]<=0:
    raise ValueError('invalid record')
p.mkdir(mode=0o700,parents=True,exist_ok=True)
with tempfile.NamedTemporaryFile(dir=p,delete=False) as f:
    f.write(raw)
    f.flush()
    os.fsync(f.fileno())
os.replace(f.name,p/(str(v["run"])+".json"))
"""


def refresh(receiver, run):
    cfg = receiver.cfg
    profile = cfg["evidence"]
    folder = receiver.root / str(run)
    r = json.loads((folder / "state.json").read_text())
    check(
        r["run"] == run and r["stage"] in ("verified", "reported"),
        "missing verified release",
    )
    trace = receiver.api(f"workflows/runs/{run}/trace")
    plan, actor = authorize(trace, run, r["event"], cfg)
    check(
        actor == r["approver"]
        and plan["preflight"] == r["preflight"]
        and plan["base"] == r["base"],
        "wrong approval",
    )
    repo = folder / "checkout"
    sha = r["commit"]
    check(
        git(repo, "rev-parse", sha + "^{tree}") == r["tree"]
        and git(repo, "rev-parse", sha + "^") == r["base"]
        and remote(repo, plan["branch"]) == sha,
        "wrong source",
    )
    check(
        hashlib.sha256((folder / "test.log").read_bytes()).hexdigest() == r["tests"],
        "test evidence changed",
    )
    proof = json.loads(invoke([cfg["probe"], sha, r["base"]], timeout=180))
    validate_proof(proof, sha, cfg["target"])
    check(proof["image"] == r["image"], "release changed")
    origin = profile["origin"]
    url = urlsplit(origin)
    check(
        url.scheme == "https"
        and url.hostname
        and not url.username
        and origin == "https://" + url.netloc,
        "invalid service origin",
    )
    revisions = {
        p: receiver.api("design-docs/" + quote(p, safe="/"))["sha"]
        for p in plan["docs"]
    }
    check(
        revisions == profile.get("reviewedDocs", plan["docs"]),
        "design revision not reviewed",
    )
    client = ["kubectl", "--kubeconfig", profile["kubeconfig"]]
    ns = profile["namespace"]
    check(profile["cluster"] + "/" + ns == r["target"], "wrong deployment environment")

    def get(kind, *args):
        return json.loads(invoke(client + ["-n", ns, "get", kind, *args, "-o", "json"]))

    d = get("deployment", profile["deployment"])
    labels = d["spec"]["selector"]["matchLabels"]
    selector = ",".join(k + "=" + v for k, v in labels.items())
    check(selector, "empty selector")
    replicas = rollout(
        d, get("pods", "-l", selector)["items"], profile["container"], r["image"]
    )
    record = {
        k: r[k]
        for k in (
            "run",
            "event",
            "service",
            "base",
            "preflight",
            "approver",
            "tests",
            "commit",
            "version",
            "target",
            "image",
        )
    }
    record.update(
        replicas,
        origin=origin,
        observedAt=int(time.time()),
        docs=revisions,
        testGroups=len(cfg["tests"]),
        session=cfg["session"],
        repo=plan["repo"],
        branch=plan["branch"],
    )
    save(folder / "observation.json", record)
    invoke(
        client
        + [
            "-n",
            profile["consoleNamespace"],
            "exec",
            "-i",
            "deployment/" + profile["consoleDeployment"],
            "-c",
            profile["consoleContainer"],
            "--",
            "python3",
            "-c",
            STORE,
        ],
        data=json.dumps(record).encode(),
    )
    print("Recorded", run, r["version"], replicas["ready"])


if __name__ == "__main__":
    p = argparse.ArgumentParser()
    p.add_argument("profile", type=Path)
    p.add_argument("run", type=int)
    args = p.parse_args()
    os.umask(0o077)
    refresh(Receiver(json.loads(args.profile.read_text())), args.run)
