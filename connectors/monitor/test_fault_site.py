import json
import unittest
from unittest.mock import patch

import collect


class FaultSiteTest(unittest.TestCase):
    def test_digest_stability_and_scope(self):
        def site(**fields):
            return collect.fault_site(json.dumps(fields), "server-error")
        first = site(msg="login failed", trace_id="abc", user_id=82, error="reject requestId=x")
        self.assertRegex(first, r"^sig-v1:[a-f0-9]{32}$")
        self.assertEqual(first, site(user_id=99, trace_id="xyz", msg="login failed", error="reject requestId=y"))
        self.assertNotEqual(first, site(msg="query failed", error="record not found"))
        self.assertNotEqual(site(event="missing"), site(event="failure"))
        self.assertNotEqual(site(msg="error", code=403), site(msg="error", code=500))
        self.assertEqual(site(status="401"), site(status=401))
        self.assertNotEqual(site(msg="HTTP 401"), site(msg="HTTP 503"))
        self.assertEqual(site(msg="db", sql="select private"), site(sql="select other", msg="db"))
        self.assertEqual(site(msg="denied", error={"message":"rejected", "token":"a"}),
                         site(msg="denied", error={"message":"rejected", "token":"b"}))
        self.assertEqual(collect.fault_site("ERROR internal/x.go:9", "server-error"), "internal/x.go:9")
        self.assertEqual(collect.fault_site("connection refused", "network"), "")

    def test_group_before_count(self):
        binding = dict(Database="logs", Table="data", Timestamp="ts", Message="body", Level="severity",
                       Namespace="ns", Service="app", Minutes=3, MaxRows=5)
        config = {"collectorNamespaces": ["lab"], "collectorLogTable": binding}
        cols = {"data": [{"name": col} for col in ["app", "ns", "ts", "body", "severity"]]}
        rows = [dict(ns_="lab", app_="svc", level_="ERROR", at_=1780000000000+i,
                     message_=json.dumps({"msg":msg, "trace_id":str(i), "token":"secret"}))
                for i, msg in enumerate(["auth failed", "no rows", "auth failed"])]
        with patch.object(collect, "request", side_effect=[cols, {"data":[{"n":3}]}, {"data":rows}]):
            _, items = collect.clickhouse("lab", config)
        self.assertEqual(sorted(item["count"] for item in items), [1,2])
        self.assertEqual(len({item["frame"] for item in items}), 2)
        self.assertNotIn("secret", str(items))
        self.assertNotIn("auth failed", str(items))

    def test_statement_shape(self):
        def site(sql):
            return collect.fault_site(json.dumps({"msg": "lookup", "error": "missing", "sql": sql}), "server-error")
        base = site("SELECT * FROM catalog WHERE code='abc' and id=11")
        self.assertEqual(base, site("select * FROM catalog WHERE code='d''ef' and id=22"))
        self.assertNotEqual(base, site("SELECT * FROM orders WHERE code='abc' and id=11"))
        self.assertNotEqual(base, site("SELECT * FROM catalog WHERE status='abc' and id=11"))
