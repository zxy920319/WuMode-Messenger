import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
import heartbeat as hb


class Reports(unittest.TestCase):
    def test_isolation(self):
        for role, message in [
            ("pc", {"messenger": "ok", "broker": "ok"}),
            ("pi5", {"deck": "fail", "sample": 4}),
            ("other", {"power": "sleep"}),
            ("pc", {"deck": "ok", "sample": 200}),
            ("pc", {"deck": "ok", "sample": True}),
            ("pc", {"deck": "ok", "sample": 15, "../wrong": "ok"}),
        ]:
            with self.assertRaises(ValueError):
                hb.signals(role, message, 20)

    def test_sleep_recovery(self):
        with tempfile.TemporaryDirectory() as d:
            root = Path(d)
            hb.save(root, hb.signals("pc", {"power": "sleep"}, 50))
            self.assertEqual(json.loads((root / "sleep.json").read_text())["state"], "sleep")
            hb.save(root, hb.signals("pc", {"deck": "fail", "sample": 20}, 100))
            self.assertFalse((root / "sleep.json").exists())
            for key, at, state in [("agent", 100, "ok"), ("sample", 20, "ok"),
                                    ("deck", 100, "fail")]:
                self.assertEqual(json.loads((root / (key + ".json")).read_text()),
                                 {"at": at, "state": state})

    def test_pi(self):
        with patch("heartbeat.subprocess.run") as run:
            run.return_value.stdout = "service\nbroker-previous\n"
            data = hb.containers({"messenger": "service", "broker": "broker"})
            self.assertEqual(data, {"messenger": "ok", "broker": "fail"})
            self.assertEqual(set(hb.signals("pi5", data, 70)), {"broker", "messenger"})
