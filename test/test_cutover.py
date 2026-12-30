import json
import sqlite3
from contextlib import closing

from messenger.policy import Forbidden
from messenger.store import Store
from production.cutover import NEW, OLD, stage
from test_store import Fixture, notice, terminal


class Transition(Fixture):
    def setUp(self):
        super().setUp()
        self.hub["id"] = OLD
        self.config["routes"]["mobile"]["sources"] = [OLD, "other"]
        self.service = self.root / "service.json"
        self.service.write_text(json.dumps(self.config))
        self.acl = self.root / "acl"
        self.acl.write_text("topic read witchup/v1/users/owner/notices")
        self.src = self.root / "test.sqlite"
        self.out = self.root / "new"

    def test_receipts_and_rollback(self):
        a = self.submit(source=OLD)
        b = self.submit(source=OLD, key="other")
        self.store.submit(self.hub, dict(terminal(), source=OLD))
        self.store.db.execute("INSERT INTO preferences VALUES(?, ?)", ("alex", '{"digest":60}'))
        self.store.db.commit()
        stage(self.src, self.service, self.acl, self.out)
        cfg = json.loads((self.out / "service.json").read_text())
        self.assertEqual(cfg["routes"]["mobile"]["sources"], [NEW, "other"])
        self.assertEqual(cfg["credentials"].keys(), self.config["credentials"].keys())
        self.assertEqual((self.out / "acl").read_text(), "topic read wumode/v1/users/owner/notices")
        with closing(Store(self.out / "notices.sqlite", cfg, lambda: self.now).db) as db:
            self.assertEqual(db.execute("SELECT COUNT(*) FROM notices").fetchone()[0], 2)
        s = Store(self.out / "notices.sqlite", cfg, lambda: self.now)
        self.addCleanup(s.db.close)
        p = cfg["credentials"]["demo-hub"]
        before = list(s.db.execute("SELECT * FROM work"))
        self.assertEqual(s.submit(p, terminal()), {"id": a, "revision": 2, "state": "cancelled"})
        self.assertEqual(s.submit(p, notice(key="other"))["id"], b)
        self.assertEqual(s.settings("alex")["digest_zone"], "UTC")
        self.assertEqual(before, list(s.db.execute("SELECT * FROM work")))
        with self.assertRaises(Forbidden):
            s.submit(p, notice(source=OLD))
        stage(self.out / "notices.sqlite", self.out / "service.json", self.out / "acl", self.root / "again")
        self.assertEqual(self.store.submit(self.hub, dict(terminal(), source=OLD))["id"], a)
        self.assertEqual(json.loads(self.service.read_text()), self.config)

    def test_reject_conflicting_identity(self):
        self.submit(source=OLD)
        self.hub["id"] = NEW
        self.submit()
        with self.assertRaises(sqlite3.IntegrityError):
            stage(self.src, self.service, self.acl, self.out)
        self.assertFalse((self.out / "READY").exists())

    def test_reject_damaged_receipt(self):
        self.submit(source=OLD)
        self.store.db.execute("UPDATE notices SET digest='damaged'")
        self.store.db.commit()
        with self.assertRaises(ValueError):
            stage(self.src, self.service, self.acl, self.out)
        self.assertFalse((self.out / "READY").exists())
