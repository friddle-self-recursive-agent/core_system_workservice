"""Guarded recovery for a single test Deployment. Credentials only arrive over stdin."""
import base64
import hashlib
import json
import os
import subprocess
import sys
import tempfile
import time

APP = "codie-coin-service"
SECRET = APP + "-rabbitmq"
KEYS = tuple("RABBITMQ_" + k for k in ("HOST", "PORT", "USERNAME", "PASSWORD", "VHOST", "EXCHANGE"))
ENV = "/spec/template/spec/containers/0/env"


class Blocked(Exception):
    pass


def check(ok, why):
    if not ok:
        raise Blocked(why)


def refs():
    return [{"name": k, "valueFrom": {"secretKeyRef": {"name": SECRET, "key": k}}} for k in KEYS]


def binding_state(dep):
    meta = dep["metadata"]
    containers = dep["spec"]["template"]["spec"]["containers"]
    check(meta["namespace"] == "dev" and meta["name"] == APP and len(containers) == 1 and
          containers[0]["name"] == APP and dep["spec"]["replicas"] == 1, "target-changed")
    c = containers[0]
    check(c["image"].endswith("/" + APP + ":commit-86412c8") and not c.get("envFrom"), "unexpected-revision")
    env = c["env"]
    values = {v["name"]: v.get("value") for v in env}
    check(values.get("PAYMENT_EVENT_ENABLED") in ("true", "1") and
          values.get("PAYMENT_EVENT_QUEUE") == APP + ".payment_event", "unexpected-consumer")
    existing = [v for v in env if v["name"] in KEYS]
    check(not existing or existing == refs(), "conflicting-settings")
    return bool(existing)


def checked_patch(dep, restoring):
    meta = dep["metadata"]
    changes = [{"op": "test", "path": "/metadata/resourceVersion", "value": meta["resourceVersion"]},
               {"op": "test", "path": "/metadata/uid", "value": meta["uid"]}]
    if restoring:
        check(not binding_state(dep), "already-bound")
        return changes + [{"op": "add", "path": ENV + "/-", "value": item} for item in refs()]
    check(binding_state(dep), "not-bound")
    env = dep["spec"]["template"]["spec"]["containers"][0]["env"]
    for i in reversed(range(len(env))):
        if env[i] in refs():
            changes += [{"op": "test", "path": ENV + "/" + str(i), "value": env[i]},
                        {"op": "remove", "path": ENV + "/" + str(i)}]
    return changes


def recover(config, credentials, apply):
    cluster = config["clusters"][0]["cluster"]
    check(cluster["server"] == "https://10.10.32.12:6446" and cluster.get("certificate-authority-data") and
          cluster.get("tls-server-name") == "172.17.0.17" and not cluster.get("insecure-skip-tls-verify") and
          not cluster.get("proxy-url") and set(config["users"][0]["user"]) == {"client-certificate-data", "client-key-data"}
          and len(config["contexts"]) == len(config["users"]) == len(config["clusters"]) == 1, "wrong-cluster")
    check(set(credentials) == set(KEYS) and all(credentials.values()) and credentials["RABBITMQ_HOST"] == "rabbitmq.middleware"
          and credentials["RABBITMQ_PORT"] == "5672" and credentials["RABBITMQ_VHOST"] == "codie_backend_event", "wrong-binding")
    with tempfile.TemporaryDirectory(dir="/dev/shm") as tmp:
        path = tmp + "/config"
        with open(path, "x") as f:
            json.dump(config, f)

        def k(*args, payload=None, wait=9):
            res = subprocess.run(["kubectl", "--kubeconfig", path, "--cache-dir", tmp, "--request-timeout=" + str(wait) + "s",
                                  "-n", "dev", *args], input=json.dumps(payload).encode() if payload else None,
                                 capture_output=True, timeout=wait + 2)
            check(res.returncode == 0, "kubernetes-" + args[0] + "-failed")
            return res.stdout

        def current():
            return json.loads(k("get", "deployment", APP, "-o", "json"))

        def patch(dep, restoring, dry=False):
            data = json.dumps(checked_patch(dep, restoring), separators=(",", ":"))
            return json.loads(k("patch", "deployment", APP, "--type=json", "-p", data,
                                "--dry-run=" + ("server" if dry else "none"), "-o", "json"))

        uid = k("get", "namespace", "dev", "-o", "jsonpath={.metadata.uid}")
        check(hashlib.sha256(uid).hexdigest()[:14] == "b80a1311400471", "wrong-namespace")
        dep = current()
        bound = binding_state(dep)
        data = {key: base64.b64encode(val.encode()).decode() for key, val in credentials.items()}
        old = k("get", "secret", SECRET, "--ignore-not-found", "-o", "json")
        if old:
            stored = json.loads(old)
            check(stored["data"] == data and stored["metadata"].get("labels", {}).get("app") == APP, "secret-conflict")
        check(not bound or old, "binding-drift")
        result = dict(workload="dev/" + APP, keys=len(KEYS), changed=False, bound=bound)
        logs = k("logs", "deployment/" + APP, "--since=5m", "--tail=1000").lower().splitlines()
        hits = sum(b"rabbitmq" in line and b"403" in line and b"password not allowed" in line for line in logs)
        if bound:
            check(hits == 0, "binding-still-rejected")
            result["status"] = "already-bound"
            return result
        check(hits > 0, "no-current-login-failure")
        result["before"] = hits
        secret = {"apiVersion": "v1", "kind": "Secret", "type": "Opaque", "data": data,
                  "metadata": {"name": SECRET, "namespace": "dev", "labels": {"app": APP, "managed-by": "cored"}}}
        if not old:
            k("create", "--dry-run=server", "-f", "-", "-o", "name", payload=secret)
        check(binding_state(patch(dep, True, dry=True)), "dry-run-mismatch")
        if not apply:
            return dict(result, status="validated")
        if not old:
            k("create", "-f", "-", "-o", "name", payload=secret)
        updated = patch(dep, True)
        try:
            check(binding_state(updated), "patch-mismatch")
            k("rollout", "status", "deployment/" + APP, "--timeout=45s", wait=49)
            latest = current()
            check(latest["metadata"]["generation"] == updated["metadata"]["generation"] and
                  latest["status"].get("readyReplicas") == 1 and binding_state(latest), "workload-changed")
            pods = json.loads(k("get", "pods", "-l", "app=" + APP, "-o", "json"))["items"]
            active = [p for p in pods if not p["metadata"].get("deletionTimestamp") and
                      p["status"]["phase"] == "Running" and p["status"]["containerStatuses"][0]["ready"]]
            check(len(active) == 1 and [e for e in active[0]["spec"]["containers"][0]["env"] if e["name"] in KEYS] == refs(), "pod-mismatch")
            time.sleep(8)
            tail = k("logs", active[0]["metadata"]["name"], "--tail=1500").decode(errors="replace")
            check("监听已启动" in tail and not any(w in tail for w in ("消费循环异常", "password not allowed", "ACCESS_REFUSED")), "listener-not-ready")
            return dict(result, status="listener-ready", changed=True, bound=True, readyReplicas=1, after=0)
        except Exception:
            try:
                latest = current()
                check(latest["metadata"]["generation"] == updated["metadata"]["generation"] and
                      latest["metadata"]["uid"] == dep["metadata"]["uid"], "concurrent-change")
                patch(latest, False)
            except Exception:
                raise Blocked("rollback-needs-review")
            raise Blocked("verification-failed-binding-reverted")


if __name__ == "__main__":
    try:
        req = json.load(sys.stdin)
        print(json.dumps(recover(req["cluster"], req["broker"], req["apply"])))
    except Blocked as err:
        print(json.dumps({"blocked": str(err)}))
    except Exception:
        print(json.dumps({"blocked": "binding-check-failed"}))
