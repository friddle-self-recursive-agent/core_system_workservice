import json
from pathlib import Path
import tempfile
import unittest
from codex_usage import enrich


class TestCodexMeter(unittest.TestCase):
    def test_usage(self):
        with tempfile.TemporaryDirectory() as home:
            base = Path(home)
            key, sid = "a"*24, "abcd1234-1234-1234-1234-123456789abc"
            root = base / key / "state/sessions/2026/01/02"
            root.mkdir(parents=True)
            path = root / ("rollout-test-" + sid + ".jsonl")
            counts = dict(input_tokens=9, cached_input_tokens=5, output_tokens=3, total_tokens=12)
            event = dict(type="token_usage_record", payload=dict(response_id="r", usage=counts))
            rows = [dict(type="session_meta", timestamp="2026-01-02T00:00:00Z", payload=dict(id=sid)),
                    event, event, dict(type="event_msg", payload=dict(type="token_count",
                    info=dict(total_token_usage=counts)))]
            path.write_text("".join(json.dumps(r) + "\n" for r in rows))
            raw = json.dumps(dict(ok=True, result=dict(sessionId=sid, resumeKey=key))).encode()
            self.assertEqual(json.loads(enrich(raw, base, 0))["result"]["usage"], counts)
            self.assertEqual(enrich(raw, base, 2000000000), raw)
            path.write_text(path.read_text().replace('"input_tokens": 9', '"input_tokens": 11', 1))
            self.assertEqual(enrich(raw, base, 0), raw)
            for data in [b"bad", b'{"ok":false}', b'{"sessionId":"../../","resumeKey":"x"}']:
                self.assertEqual(enrich(data, base, 0), data)
