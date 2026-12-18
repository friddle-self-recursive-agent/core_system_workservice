import hashlib
import json
import unittest

from workspace import work_order


def fixture():
    req = "request"
    digest = hashlib.sha256(req.encode()).hexdigest()
    run = dict(
        run=1,
        workflow="project",
        involved="Session/cored/s",
        eventId="e",
        status="suspended",
        type="ChatTaskSubmitted",
        phase="Planning",
        suspendWhy="agent-cli",
        history=[
            {
                "on": "ApprovalGranted",
                "actor": "user/editor",
                "from": "AwaitingApproval",
            }
        ],
        replayOf=0,
        dedupKey="chattask:s:" + digest[:8],
    )
    plan = dict(
        session="s",
        eventId="e",
        runner="connectops-codex",
        preflight=digest,
        request=req,
    )
    evt = dict(
        eventId="e", source="system", note="header preflight=" + digest + "\n" + req
    )
    return dict(
        run=run,
        events=[evt],
        artifacts=[
            dict(role="planItem", summary=json.dumps(plan)),
            dict(role="result", summary=json.dumps(dict(preflight=digest))),
        ],
    )


class HandoffTest(unittest.TestCase):
    def test_approved_candidate_has_no_design(self):
        d = fixture()
        self.assertEqual(work_order(d, 1, "s", "project", True)[1], {})
        with self.assertRaises(ValueError):
            work_order(d, 1, "s", "project")

    def test_requires_source_and_approval(self):
        for key, bad in [
            ("history", []),
            ("involved", "Session/cored/other"),
            ("dedupKey", "other"),
            ("replayOf", 1),
            ("status", "failed"),
            ("phase", "AwaitingApproval"),
        ]:
            d = fixture()
            d["run"][key] = bad
            with self.assertRaises(ValueError):
                work_order(d, 1, "s", "project", True)
        d = fixture()
        d["events"][0]["note"] += "changed"
        with self.assertRaises(ValueError):
            work_order(d, 1, "s", "project", True)

    def test_completed_requires_design(self):
        d = fixture()
        d["run"]["status"] = "converged"
        with self.assertRaises(ValueError):
            work_order(d, 1, "s", "project")
        design = {key: key for key in ("goal", "desc", "impl", "verify", "workOrder")}
        d["artifacts"].append(dict(role="result", summary=json.dumps(design)))
        self.assertEqual(work_order(d, 1, "s", "project")[1], design)

    def test_clipped_summary_uses_matching_full_response(self):
        d = fixture()
        d["run"].update(status="converged", sessionId="returned")
        design = {key: key for key in ("goal", "desc", "impl", "verify", "workOrder")}
        full = json.dumps(dict(result=design)) + "\n[decision:advance]"
        receipt = dict(
            status="completed",
            sessionId="returned",
            decision="advance",
            summary=full[:23],
        )
        d["artifacts"].append(
            dict(role="result", node="planning", summary=json.dumps(receipt))
        )
        d["run"]["llmSnapshots"] = [
            dict(
                node="planning",
                response=full,
                responseHash=hashlib.sha256(full.encode()).hexdigest(),
            )
        ]
        self.assertEqual(work_order(d, 1, "s", "project")[1], design)
        d["run"]["llmSnapshots"][0]["response"] += "!"
        with self.assertRaises(ValueError):
            work_order(d, 1, "s", "project")
