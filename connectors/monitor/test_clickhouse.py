import unittest
from unittest.mock import patch
import collect


class ClickHouseSource(unittest.TestCase):
    def setUp(self):
        self.binding = dict(Database="telemetry", Table="rows", Service="app", Namespace="scope",
                            Timestamp="ts", Message="body", Level="severity", Minutes=3, MaxRows=2)
        self.config = {"collectorNamespaces": ["lab"], "collectorLogTable": self.binding}
        self.cols = {"data": [{"name": col} for col in ["app", "scope", "ts", "body", "severity"]]}

    def test_evidence_with_no_raw_log(self):
        def query(c, _, sql):
            if b"system.columns" in sql:
                return self.cols
            self.assertIn(b"FROM `telemetry`.`rows`", sql)
            self.assertIn(b"IN ('lab')", sql)
            if b"count()" in sql:
                return {"data": [{"n": 4}]}
            return {"data": [dict(ns_="lab", app_="worker", message_="panic: sensitive",
                                  level_="ERROR", at_="1780000000111")]}
        with patch.object(collect, "request", query):
            _, stats, rows = collect.probe(("clickhouse-staging", self.config))
        self.assertEqual(stats["status"], "ok")
        self.assertEqual(rows[0]["rule"], "panic")
        self.assertTrue(rows[0]["observedAt"].endswith("+00:00"))
        self.assertNotIn("sensitive", str(rows))

    def test_invalid_identifier_or_empty_window_is_not_success(self):
        with patch.object(collect, "request", side_effect=[self.cols, {"data":[{"n":0}]}]):
            self.assertEqual(collect.probe(("clickhouse-staging", self.config))[1]["status"], "empty-log-window")
        self.binding["Table"] = "suffix; DROP"
        with patch.object(collect,"request") as query:
            self.assertEqual(collect.probe(("clickhouse-staging", self.config))[1]["status"], "unsupported-log-binding")
            query.assert_not_called()

    def test_timeout_and_filter(self):
        for message in ("context deadline exceeded", "i/o timeout", "upstream timed out",
                        "Client.Timeout exceeded", "请求超时", "request timeout"):
            self.assertEqual(collect.classify(message, "ERROR"), "network")
            self.assertEqual(collect.classify(message, "INFO"), "unclassified")
        self.assertEqual(collect.classify("timeoutSeconds=15", "INFO"), "unclassified")

    def test_scoped_adapter(self):
        import json
        from io import BytesIO
        binding = dict(transport="observations-v1", url="https://logs.invalid/reader",
                       username="source", password="test", collectorNamespaces=["lab"])
        item = dict(environment="lab", namespace="lab", service="svc", frame="",
                    count=1, observedAt="2026-01-01T00:01:00Z", rule="network", raw="private")
        result = dict(source="source", environment="lab", namespaces=["lab"],
                      stats=dict(status="ok", logs=3, sampled=1), items=[item])
        def read():
            with patch.object(collect.urllib.request, "build_opener") as client:
                client.return_value.open.return_value = BytesIO(json.dumps(result).encode())
                return collect.clickhouse("lab", binding)
        self.assertNotIn("private", str(read()))
        self.assertEqual(len(read()[1]), 1)
        item["namespace"] = "elsewhere"
        self.assertEqual(read()[1], [])
        result["source"] = "different"
        self.assertEqual(read()[0]["status"], "provider-mismatch")
        binding["url"] = "http://logs.invalid/"
        self.assertEqual(read()[0]["status"], "unsupported-log-binding")

    def test_access_logs_require_real_scope_and_structured_status(self):
        self.binding["http"] = dict(service="proxy", namespaceField="ns", statusField="code", upstreamField="backend")
        self.cols["data"].append({"name": "payload"})
        with patch.object(collect, "request", return_value=self.cols):
            self.assertEqual(collect.probe(("clickhouse-east", self.config))[1]["status"], "unsupported-http-binding")
        self.binding["selector"] = dict(column="payload", path=["node"], values=["edge-a"])
        def query(c, _, sql):
            if b"system.columns" in sql:
                return self.cols
            for part in (b"JSONExtractString(`payload`,'ns')", b"IN ('lab')", b"`app` = 'proxy'",
                         b"JSONExtractString(`payload`,'node') IN ('edge-a')", b"BETWEEN 500 AND 599"):
                self.assertIn(part, sql)
            return {"data": [dict(ns_="lab", upstream_="svc-a", status_="502", n_="13", at_="1780000000111")]}
        with patch.object(collect, "request", side_effect=query):
            _, stats, rows = collect.probe(("clickhouse-east", self.config))
        self.assertEqual(stats["matched"], 13)
        self.assertEqual(rows[0]["frame"], "http-502:svc-a")
        self.binding["http"]["statusField"] = "id) UNION SELECT"
        with patch.object(collect, "request", return_value=self.cols) as reader:
            self.assertEqual(collect.probe(("clickhouse-east", self.config))[1]["status"], "unsupported-http-binding")
            self.assertEqual(reader.call_count, 1)

    def test_application_routes_and_expected_rejection(self):
        import json
        self.binding.update(services=["worker"], exclude=["expected rejection"])
        def row(code, path):
            return dict(ns_="lab", app_="worker", level_="ERROR", at_=1780000000111,
                        message_=json.dumps(dict(msg="expected rejection", status=code, method="GET", path=path)))
        with patch.object(collect, "request", side_effect=[self.cols, {"data":[{"n":2}]},
                          {"data":[row(401,"/auth"), row(500,"/auth")]}]) as req:
            _, stats, rows = collect.probe(("clickhouse-east", self.config))
            self.assertIn(b"`app` IN ('worker')", req.call_args.args[2])
        self.assertEqual(len(rows), 1)
        site = lambda path: collect.fault_site(row(500,path)["message_"], "server-error")
        self.assertEqual(rows[0]["frame"], site("/auth?x=1"))
        self.assertNotEqual(site("/items"), site("/auth"))
        with patch.object(collect, "request", side_effect=TimeoutError()):
            self.assertEqual(collect.probe(("clickhouse-east", self.config))[1]["status"], "read-timeout")
