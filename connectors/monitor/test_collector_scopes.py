import unittest
from unittest.mock import patch
import collect


class CollectorScopeTest(unittest.TestCase):
    def response(self, c, path, *args):
        if path == "/api/health":
            return {"database": "ok"}
        if path == "/api/datasources":
            return [{"uid": "example", "type": "prometheus"}]
        rows = [{"metric": {"namespace": ns, "service": "app", "alertname": "Offline"}}
                for ns in ("first", "second")]
        return {"status": "success", "data": {"result": rows}}

    def test_namespaces_are_per_invocation(self):
        with patch.object(collect, "request", side_effect=self.response):
            for ns in ("first", "second"):
                _, stats, rows = collect.probe(("grafana-east", {"collectorNamespaces": [ns]}))
                self.assertEqual(stats["actionable"], 1)
                self.assertEqual(rows[0]["namespace"], ns)
                self.assertEqual(rows[0]["observedAt"], "")
        self.assertFalse(collect.allowed("east", "second"))

    def test_empty_binding_does_not_query_all_namespaces(self):
        with patch.object(collect, "request") as request:
            _, stats, _ = collect.probe(("grafana-east", {"collectorNamespaces": []}))
            self.assertEqual(stats["status"], "unsupported-binding")
            request.assert_not_called()
