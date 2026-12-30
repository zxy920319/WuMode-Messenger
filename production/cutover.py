"""Offline only. Stage from stopped writers, leave source files intact."""
import argparse
import hashlib
import json
import os
import sqlite3
from contextlib import closing
from pathlib import Path

from messenger.store import encode
from messenger.policy import preferences

OLD, NEW = "witchup-hub", "wumode-hub"


def digest(body):
    return hashlib.sha256(encode(body).encode()).hexdigest()


def migrate(db):
    db.row_factory = sqlite3.Row
    with db:
        db.execute("BEGIN IMMEDIATE")
        for row in db.execute("SELECT * FROM notices WHERE source=?", (OLD,)).fetchall():
            body = json.loads(row["body"]) if row["body"] else None
            identity = {k: row[k] for k in ("key", "audience", "source")}
            if body and any(body.get(k) != v for k, v in identity.items()):
                raise ValueError("inconsistent notice")
            op = {"cancelled": "cancel", "resolved": "resolve"}.get(row["state"])
            event = dict(identity, version=1, revision=row["revision"], operation=op) if op else body
            if event is None and row["state"] not in ("expired", "decided"):
                raise ValueError("missing notice body")
            # A retention tombstone has no recoverable body. Its existing
            # digest still rejects replay of an equal or older revision.
            fingerprint = row["digest"]
            if event is not None:
                if digest(event) != fingerprint or event["revision"] != row["revision"]:
                    raise ValueError("unverified revision")
                fingerprint = digest(dict(event, source=NEW))
            db.execute("UPDATE notices SET source=?,digest=?,body=? WHERE id=?",
                       (NEW, fingerprint, encode(dict(body, source=NEW)) if body else None, row["id"]))
        for user, raw in db.execute("SELECT user,settings FROM preferences").fetchall():
            value = json.loads(raw)
            if "digest" in value and "digest_zone" not in value:
                value["digest_zone"] = "UTC"
                preferences(value)
                db.execute("UPDATE preferences SET settings=? WHERE user=?", (encode(value), user))
        if db.execute("PRAGMA integrity_check").fetchone()[0] != "ok" or db.execute("PRAGMA foreign_key_check").fetchone():
            raise ValueError("database validation failed")


def stage(database, service, acl, out):
    if any(not f.is_file() or f.is_symlink() for f in (database, service, acl)):
        raise ValueError("require regular input files")
    cfg = json.loads(service.read_text())
    producers = [p for p in cfg["credentials"].values()
                 if p["role"] == "producer" and p["id"] in (OLD, NEW)]
    if not producers or len({p["id"] for p in producers}) != 1:
        raise ValueError("missing or ambiguous producer")
    for p in producers:
        p["id"] = NEW
    for route in cfg["routes"].values():
        sources = route.get("sources", [])
        if OLD in sources:
            if NEW in sources:
                raise ValueError("conflicting route")
            route["sources"] = [NEW if s == OLD else s for s in sources]
    rules = acl.read_text()
    if "witchup/v1/" in rules and "wumode/v1/" in rules:
        raise ValueError("conflicting ACL")
    if not any(topic in rules for topic in ("witchup/v1/", "wumode/v1/")):
        raise ValueError("missing ACL")
    out.mkdir(mode=0o700)
    with closing(sqlite3.connect(database.resolve().as_uri() + "?mode=ro", uri=True)) as src:
        with closing(sqlite3.connect(out / "notices.sqlite")) as dst:
            src.backup(dst)
            migrate(dst)
            dst.execute("PRAGMA journal_mode=DELETE")
    (out / "service.json").write_text(encode(cfg))
    (out / "acl").write_text(rules.replace("witchup/v1/", "wumode/v1/"))
    (out / "READY").touch(exist_ok=False)


if __name__ == "__main__":
    os.umask(0o077)
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("database", "service", "acl", "out"):
        parser.add_argument(name, type=Path)
    stage(**vars(parser.parse_args()))
