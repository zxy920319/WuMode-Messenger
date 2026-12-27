import json
import os
import time
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
import heartbeat as hb


class Reports(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.sync = self.root / "sync.json"

    def send(self, data, now=100):
        hb.accept_report(self.root, "pc", json.dumps(data).encode() + b"\n", now)

    def test_strict_packet_and_atomic_rejection(self):
        pc = dict(deck="ok", sample=90, sync=dict(at=105, state="ok"))
        self.send(pc)
        before = {p.name: p.read_bytes() for p in self.root.iterdir()}
        for sync in (False, [], {}, {"at": 1}, {"at": 1, "state": "unknown"},
                     {"at": 1, "state": "ok", "extra": 1},
                     *(dict(at=at, state="ok") for at in (0, -1, True, 1.0, "90", 106))):
            with self.subTest(sync=sync), self.assertRaises(ValueError):
                self.send(dict(pc, sync=sync, sample=99))
        for role, line in [
                ("pc", b'{"deck":"fail","deck":"ok","sample":1}\n'),
                ("pc", b'{"power":"sleep","sync":null}\n'),
                ("pc", b'{"power":"sleep"}'.ljust(256) + b"\n"),
                ("pc", b'{"power":"sleep"}'),
                ("pi5", b'{"messenger":"ok","broker":"ok","sync":null}\n'),
                ("other", json.dumps(pc).encode() + b"\n")]:
            with self.assertRaises(ValueError):
                hb.accept_report(self.root, role, line, 101)
        with self.assertRaises(ValueError):
            hb.save(self.root, {"deck": None, "../other": None})
        self.assertEqual(before, {p.name: p.read_bytes() for p in self.root.iterdir()})
        hb.accept_report(self.root, "pc", b'{"deck":"ok","sample":90}'.ljust(255) + b"\n", 102)
        self.assertFalse(self.sync.exists())

    def test_independent_clocks_order_and_clear(self):
        pc = dict(deck="ok", sample=90, sync=dict(at=95, state="ok"))
        self.send(pc)
        original = self.sync.stat().st_mtime_ns
        for now in (115, 130, 205):
            self.send(pc, now)
            for key, at in (("agent", now), ("sample", 90), ("sync", 95)):
                self.assertEqual(json.loads((self.root / (key+".json")).read_bytes())["at"], at)
            self.assertEqual(self.sync.stat().st_mtime_ns, original)
        failure = dict(at=210, state="fail")
        self.send(dict(pc, sync=failure), 210)
        for at in (95, 209, 210):
            self.send(dict(pc, sync=dict(at=at, state="ok")), 211)
            self.assertEqual(json.loads(self.sync.read_bytes()), failure)
        self.send(dict(pc, sync=None), 212)
        self.send(dict(pc, sync=dict(at=210, state="ok")), 213)
        self.assertFalse(self.sync.exists())
        self.send(dict(pc, sync=failure), 214)
        self.assertEqual(json.loads(self.sync.read_bytes()), failure)
        for index, msg in enumerate((dict(deck="ok", sample=0), dict(pc, sync=None),
                                     dict(pc, deck="unknown"), dict(pc, deck="fail"),
                                     {"power": "sleep"})):
            self.send(dict(pc, sync=dict(at=220+index, state="ok")), 220+index)
            self.assertTrue(self.sync.exists())
            self.send(msg, 220+index)
            self.assertFalse(self.sync.exists())
        self.send(pc, 230)
        self.send(pc, 245)
        self.assertFalse(self.sync.exists())
        self.send(dict(pc, sync=dict(at=240, state="ok")), 245)
        self.assertTrue(self.sync.exists())

    @unittest.skipUnless(os.name == "nt", "Windows process timestamps")
    def test_process_owner_and_creation(self):
        self.assertTrue(0 < hb.process_start(os.getpid()) <= time.time())

    @patch("heartbeat.process_start", return_value=80)
    @patch("heartbeat.deck_pids", return_value=[1])
    def test_pc_falls_back_without_losing_sample(self, pids, started):
        pc = hb.PC.__new__(hb.PC)
        pc.path, pc.sample, pc.woke = self.sync, 71, 0
        legacy = dict(deck="ok", sample=71)
        self.assertEqual(pc.read(), legacy)
        for raw in (b"{", b"\xff", b" " * 257, b"false", b'{"at":80,"state":"ok"}',
                    b'{"at":81,"state":"ok","x":1}', b'{"at":true,"state":"ok"}'):
            self.sync.write_bytes(raw)
            self.assertEqual(pc.read(), legacy)
        self.sync.write_bytes(b'{"at":81,"state":"ok"}')
        self.assertEqual(pc.read(), dict(legacy, sync=dict(at=81, state="ok")))
        pc.woke = 81
        self.assertEqual(pc.read(), legacy)
        pc.woke = 0
        started.side_effect = OSError()
        self.assertEqual(pc.read(), legacy)
        pids.return_value = [1, 2]
        self.assertEqual(pc.read(), legacy)
        pids.return_value = []
        self.assertEqual(pc.read(), dict(legacy, deck="fail"))
        pids.side_effect = OSError()
        self.assertEqual(pc.read(), dict(legacy, deck="unknown"))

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
