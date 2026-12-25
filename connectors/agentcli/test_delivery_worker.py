"""Exercise the installed worker protocol with a real temporary Git checkout."""
import hashlib
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

WORKER = Path(__file__).with_name("delivery-worker.py")


class DeliveryWorkerTest(unittest.TestCase):
    def test_synced_files_are_private_and_removed_even_after_failure(self):
        import runpy
        install = runpy.run_path(str(WORKER.with_name('context_directory.py')))['install']
        def bundle(*names):
            files = []
            digest = hashlib.sha256()
            for ref in names:
                data = '正文 · '+ref
                sha = hashlib.sha256(data.encode()).hexdigest()
                files.append({'ref':ref, 'sha256':sha, 'content':data})
                digest.update((ref+'\0'+sha+'\n').encode())
            return dict(files=files, sha256=digest.hexdigest(), version=1)
        with tempfile.TemporaryDirectory() as tmp:
            valid = bundle('Doc/global/common', 'DesignDoc/example/a/ui.md', 'DesignDoc/example/b/ui.md')
            with self.assertRaises(RuntimeError):
                with install(valid, tmp) as folder:
                    index=json.loads((folder/'INDEX.json').read_text())
                    self.assertEqual(len(index), 3)
                    self.assertNotIn('content',index[0])
                    for entry in valid['files']:
                        path=folder/entry['ref']
                        self.assertEqual(path.stat().st_mode & 0o777,0o400)
                        self.assertEqual(path.read_text(), entry['content'])
                    raise RuntimeError('worker stopped')
            bad=bundle('Rule/global/check')
            bad['files'][0]['content']+='changed'
            for packet in [bad,dict(valid,sha256=''),bundle('Doc/../outside'),bundle('/tmp/example'),
                           bundle('Doc/demo/a','Doc/demo/a'),bundle('Secret/global/x')]:
                with self.assertRaises((ValueError,OSError)):
                    with install(packet, tmp):
                        self.fail('untrusted snapshot installed')
            self.assertEqual(list(Path(tmp).iterdir()), [])

    def test_machine_write_set_and_failed_boundary(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo = root / "repo"
            subprocess.run(["git", "init", "-q", repo], check=True)
            subprocess.run(["git", "-C", repo, "-c", "user.name=fixture", "-c", "user.email=fixture@localhost",
                            "commit", "--allow-empty", "-qm", "base"], check=True)
            program = root / "worker"
            program.write_text("#!/bin/sh\ncat >/dev/null\nmkdir -p account\ntouch account/result\nprintf '%s' " +
                               """'{"ok":true,"result":{"status":"completed","decision":"advance","sessionId":"s1"}}'\n""")
            program.chmod(0o700)
            config = root / "bindings.json"
            config.write_text(json.dumps({"repos": {"platform": str(repo)}, "operations": {"develop": str(program)},
                                          "lockDirectory": str(root)}))
            packet = {"op": "develop", "payload": {"delivery": {"digest": "d", "unit": {"repo": "platform",
                      "writePaths": ["account/"]}}, "execution": {"run": 1, "node": "build", "plan": "plan", "attempt": "first"}}}
            def invoke():
                run = subprocess.run([WORKER, "develop", "--payload-file", "-"], input=json.dumps(packet),
                                     env={**os.environ, "CORED_DELIVERY_CONFIG": str(config),
                                          "CORED_WORKER_REPORT_URL": ""}, capture_output=True, check=True, text=True)
                body = run.stdout
                if packet.get("sessionEvents"):
                    line, body = body.split("\n", 1)
                    self.assertEqual(line[0], "\x1e")
                    self.assertEqual(json.loads(line[1:]), {"sessionId": "s1"})
                return json.loads(body)["result"]

            receipt = invoke()
            self.assertEqual(receipt["writeSet"]["paths"], ["account/result"])
            self.assertEqual(receipt["worker"]["workspaceLock"], "released")
            self.assertEqual(receipt["worker"]["attempt"], "first")
            packet["sessionEvents"] = True
            program.write_text(program.read_text().replace("mkdir -p", "printf '\\036{\"sessionId\":\"s1\"}\\n'\nmkdir -p"))
            self.assertEqual(invoke()["sessionId"], "s1")
            del packet["sessionEvents"]
            (repo / "other-unit").touch()
            receipt = invoke()
            self.assertEqual(receipt["decision"], "blocked")
            self.assertEqual(receipt["worker"]["process"], "exited")
            self.assertNotIn("writeSet", receipt)


if __name__ == "__main__":
    unittest.main()
