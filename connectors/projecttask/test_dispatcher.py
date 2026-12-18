import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

from dispatcher import Receiver, authorize, tasks, validate_proof
from test_workspace import fixture


class ReceiverTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.path = Path(tmp.name)
        self.cfg = dict(
            state=str(self.path),
            console="https://console.example",
            session="s",
            workflow="project",
            firstSeq=17,
            approvers=["user/editor"],
            binding=dict(
                service="ServiceInstance/sample/main",
                repo="a/b",
                branch="main",
                project=3,
                verify=["test"],
                release="ship",
            ),
            tests=[["test"]],
            target="cluster/namespace",
            probe="probe",
            releaseAdapter="release",
        )
        self.receiver = Receiver(self.cfg)
        self.trace = fixture()
        self.trace["run"].update(status="converged", phase="Reporting")
        header = self.trace["artifacts"][0]
        self.plan = dict(
            json.loads(header["summary"]),
            **self.cfg["binding"],
            base="a" * 40,
            docs={"core/" + str(i): "r" for i in range(4)},
        )
        header["summary"] = json.dumps(self.plan)
        design = {k: k for k in ("goal", "desc", "impl", "verify", "workOrder")}
        self.trace["artifacts"].append(dict(role="result", summary=json.dumps(design)))

    def test_filter_and_authority(self):
        event = dict(
            type="assistant/task",
            seq=17,
            data=dict(workflow="project", run=1, eventId="e"),
        )
        events = [
            dict(event, seq=16),
            dict(event, data=dict(event["data"], dryRun=True)),
            dict(event, data=dict(event["data"], blocked=True)),
            dict(event, type="user/message"),
            event,
        ]
        self.assertEqual(list(tasks(events, self.cfg)), [(1, "e")])
        self.assertEqual(authorize(self.trace, 1, "e", self.cfg)[0], self.plan)
        for settings in [
            dict(binding=dict(self.cfg["binding"], branch="other")),
            dict(approvers=[]),
        ]:
            with self.assertRaises(ValueError):
                authorize(self.trace, 1, "e", dict(self.cfg, **settings))
        with self.assertRaises(ValueError):
            authorize(self.trace, 1, "forged", self.cfg)

    def test_converged_only_and_revision_drift(self):
        with patch.object(
            self.receiver, "api", side_effect=[self.trace, dict(sha="changed")]
        ):
            with self.assertRaisesRegex(ValueError, "revision"):
                self.receiver.snapshot(1, "e")
        self.trace["run"]["status"] = "failed"
        with patch.object(self.receiver, "api", return_value=self.trace):
            self.assertIsNone(self.receiver.snapshot(1, "e"))

    def test_no_publish_before_review(self):
        r = dict(stage="implemented", preflight="stamp", run=1)
        with (
            patch.object(self.receiver, "candidate", return_value="tree"),
            patch.object(self.receiver, "verify", return_value="tests"),
            patch.object(self.receiver, "confirm") as confirm,
        ):
            self.receiver.progress(r, self.path, None)
            digest = r["digest"]
            self.assertEqual(r["stage"], "review")
            self.receiver.progress(r, self.path, "wrong")
            self.receiver.cfg["target"] = "other"
            with self.assertRaisesRegex(ValueError, "review"):
                self.receiver.progress(r, self.path, digest)
            confirm.assert_not_called()

    def test_recovery_never_republishes(self):
        sha = "b" * 40
        proof = dict(
            commit=sha,
            version=sha[:12],
            image="sha256:" + "3" * 64,
            rolledOut=True,
            healthy=True,
            target=self.cfg["target"],
        )
        for invalid in [
            dict(healthy=False),
            dict(rolledOut=False),
            dict(commit="x"),
            dict(image="latest"),
            dict(version="old"),
            dict(target="wrong"),
        ]:
            with self.assertRaises(ValueError):
                validate_proof(dict(proof, **invalid), sha, self.cfg["target"])
        r = dict(stage="publishing", commit=sha, base="a" * 40)
        with (
            patch("dispatcher.remote", return_value=sha),
            patch(
                "dispatcher.invoke", return_value=json.dumps(proof).encode()
            ) as invoke,
            patch.object(self.receiver, "report") as report,
        ):
            self.receiver.progress(r, self.path, None)
            self.receiver.progress(r, self.path, None)
            self.assertEqual(r["stage"], "reported")
            self.assertEqual(invoke.call_count, 1)
            self.assertEqual(invoke.call_args.args[0][0], "probe")
            report.assert_called_once()

    def test_uncertain_report_recheck(self):
        report = dict(
            service="service",
            run=2,
            approver="editor",
            preflight="stamp",
            sessionId="cli",
            tests="hash",
            commit="sha",
            base="base",
            target="target",
            image="image",
            version="version",
        )
        events = []

        def fake_api(path, body=None):
            if body:
                events.append(
                    dict(
                        type="user/message",
                        data=dict(content=[dict(text=body["text"])]),
                    )
                )
                raise TimeoutError
            return dict(events=events)

        with patch.object(self.receiver, "api", side_effect=fake_api):
            with self.assertRaises(TimeoutError):
                self.receiver.report(report)
            self.receiver.report(report)
            self.assertEqual(len(events), 1)


class DeploymentTest(unittest.TestCase):
    def test_match_runtime_id_not_image_alias(self):
        from evidence import rollout

        digest = "sha256:" + "a" * 64
        image = "registry/app@" + digest
        spec = dict(containers=[dict(name="main", image=image)])
        deploy = dict(
            metadata=dict(generation=4),
            status=dict(
                observedGeneration=4,
                updatedReplicas=1,
                availableReplicas=1,
                readyReplicas=1,
            ),
            spec=dict(replicas=1, template=dict(spec=spec)),
        )
        status = dict(name="main", ready=True, image="runtime-alias", imageID=image)
        pod = dict(metadata={}, spec=spec, status=dict(containerStatuses=[status]))
        self.assertEqual(rollout(deploy, [pod], "main", digest)["podImageID"], digest)
        for override in [dict(ready=False), dict(imageID=image + "x")]:
            bad = dict(pod, status=dict(containerStatuses=[dict(status, **override)]))
            with self.assertRaises(ValueError):
                rollout(deploy, [bad], "main", digest)
        with self.assertRaises(ValueError):
            rollout(deploy, [], "main", digest)
        deploy["metadata"]["generation"] += 1
        with self.assertRaises(ValueError):
            rollout(deploy, [pod], "main", digest)

    def test_only_observe_reported_release(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        receiver = Receiver(
            dict(
                state=tmp.name,
                console="https://example.invalid",
                session="s",
                binding=dict(branch="main"),
                evidence=dict(namespace="ns"),
            )
        )
        r = dict(stage="reported", commit="c", run=7)
        with (
            patch("dispatcher.remote", return_value="c"),
            patch("evidence.refresh") as refresh,
            patch("dispatcher.invoke") as publish,
        ):
            receiver.progress(r, Path(tmp.name), None)
            receiver.progress(r, Path(tmp.name), None)
            refresh.assert_called_once()
            publish.assert_not_called()


class AmendmentTest(unittest.TestCase):
    def test_amendment_binds_export_and_content(self):
        import hashlib
        from dispatcher import integrate_review, git

        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            git(repo, "init", "--quiet")
            (repo / "source").write_text("original\n")
            git(repo, "add", "source")
            patch = repo / "change.diff"
            patch.write_bytes(
                b"--- a/source\n+++ b/source\n@@ -1 +1 @@\n-original\n+checked\n"
            )
            record = dict(run=8, source="accepted")
            amend = dict(
                **record,
                path=str(patch),
                sha256=hashlib.sha256(patch.read_bytes()).hexdigest(),
            )
            for bad in (
                dict(amend, run=9),
                dict(amend, source="other"),
                dict(amend, sha256="other"),
            ):
                with self.assertRaises(ValueError):
                    integrate_review(repo, record, bad)
            integrate_review(repo, record, amend)
            self.assertEqual(git(repo, "show", ":source"), "checked")
