"""Device-side Supervisor reports. Standard library only, no SSH or browser."""
import argparse
import csv
import ipaddress
import json
import logging
import os
import atexit
import ctypes
from pathlib import Path
import socket
import subprocess
import tempfile
import threading
import time

PORT = 19029
LOG = logging.getLogger("rp4_host_monitor")


def report(host, values, timeout=3):
    with socket.create_connection((host, PORT), timeout=timeout) as sock:
        sock.sendall(json.dumps(values).encode() + b"\n")
        if sock.recv(1) != b"+":
            raise OSError("Supervisor rejected report")


def timestamp(state, at):
    return {"at": at, "state": state}


def unique_fields(pairs):
    fields = dict(pairs)
    if len(fields) != len(pairs):
        raise ValueError("duplicate key")
    return fields


def summary(value, now):
    if (not isinstance(value, dict) or set(value) != {"at", "state"}
            or type(value["at"]) is not int or not 0 < value["at"] <= now + 5
            or value["state"] not in ("ok", "fail")):
        raise ValueError("invalid sync")
    return timestamp(value["state"], value["at"])


def signals(role, data, now):
    if not isinstance(data, dict):
        raise ValueError("invalid report")
    if role == "pi5" and set(data) == {"messenger", "broker"}:
        if all(v in ("ok", "fail", "unknown") for v in data.values()):
            return {k: timestamp(v, now) for k, v in data.items()}
    if role == "pc" and data == {"power": "sleep"}:
        return {"sync": None,
                **{name: timestamp("sleep", now) for name in ("sleep","agent","deck","sample")}}
    if role == "pc" and set(data) in ({"deck", "sample"}, {"deck", "sample", "sync"}):
        sample = data["sample"]
        sync = data.get("sync")
        if sync is not None:
            sync = summary(sync, now)
        if (type(sample) is int and 0 <= sample <= now + 5
                and data["deck"] in ("ok", "fail", "unknown")):
            return {"sync": sync if data["deck"] == "ok" else None,
                    "sleep": None, "agent": timestamp("ok", now),
                    "deck": timestamp(data["deck"], now),
                    "sample": timestamp("ok", sample)}
    raise ValueError("unexpected fields or source")


def ordered_sync(folder, values):
    # Keep a lower bound across wake, downgrade and receiver restarts.
    try:
        bound = json.loads((folder / "sync-floor.json").read_bytes())
        if (not isinstance(bound, dict) or type(bound.get("at")) is not int
                or bound.get("state") not in ("sleep", "fail")):
            raise ValueError("invalid boundary")
    except (FileNotFoundError, ValueError):
        bound = timestamp("sleep", 0)
    try:
        previous = summary(json.loads((folder / "sync.json").read_bytes()),
                           values["agent"]["at"])
    except (FileNotFoundError, ValueError):
        previous = None
    sync = values["sync"]
    if sync is None:
        if values["sleep"]:
            at = max(bound["at"], values["sleep"]["at"], previous["at"] if previous else 0)
            return {"sync-floor": timestamp("sleep", at), **values}
        if previous and previous["state"] == "fail" and previous["at"] > bound["at"]:
            return {"sync-floor": previous, **values}
    else:
        for last in (bound, previous):
            if not last:
                continue
            older = sync["at"] < last["at"]
            blocked = sync["at"] == last["at"] and last["state"] != "ok" and sync != last
            if older or blocked:
                return {key: value for key, value in values.items() if key != "sync"}
    return values


def save(folder, values):
    if values.keys() - {"sleep", "agent", "deck", "sample", "sync", "messenger", "broker"}:
        raise ValueError("unexpected signal")
    if "sync" in values:
        values = ordered_sync(folder, values)
    for name, value in values.items():
        dest = folder / (name + ".json")
        if value is None:
            dest.unlink(missing_ok=True)
            continue
        encoded = json.dumps(value).encode()
        if dest.exists() and dest.read_bytes() == encoded:
            continue
        tmp = tempfile.NamedTemporaryFile(dir=folder, delete=False)
        try:
            with tmp:
                tmp.write(encoded)
            os.replace(tmp.name, dest)
        finally:
            Path(tmp.name).unlink(missing_ok=True)


def accept_report(folder, role, line, now):
    if len(line) > 256 or not line.endswith(b"\n"):
        raise ValueError("invalid framing")
    data = json.loads(line.decode("utf-8"), object_pairs_hook=unique_fields)
    save(folder, signals(role, data, now))


def receive(config):
    sources = {config[k]: k for k in ("pc", "pi5")}
    network = ipaddress.ip_network("100.64.0.0/10")
    if len(sources) != 2 or not all(ipaddress.ip_address(a) in network
                                    for a in [*sources, config["host"]]):
        raise ValueError("require two distinct Tailscale IPv4 senders")
    with socket.socket() as server:
        server.setsockopt(socket.SOL_SOCKET, socket.SO_BINDTODEVICE, b"tailscale0\0")
        server.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        server.bind((config["host"], PORT))
        server.listen(8)
        while True:
            conn, (ip, _) = server.accept()
            with conn:
                role = sources.get(ip)
                if not role:
                    continue
                try:
                    conn.settimeout(2)
                    with conn.makefile("rb") as stream:
                        line = stream.readline(257)
                    accept_report(Path("signals"), role, line, int(time.time()))
                    conn.sendall(b"+")
                except (ValueError, OSError, RecursionError):
                    LOG.warning("Report unavailable for %s", role)


def containers(names):
    result = subprocess.run(["docker", "ps", "--filter", "status=running",
                             "--format", "{{.Names}}"], capture_output=True,
                            timeout=8, text=True, check=True)
    running = set(result.stdout.splitlines())
    return {k: "ok" if names[k] in running else "fail" for k in ("broker", "messenger")}


def deck_pids():
    result = subprocess.run(["tasklist.exe", "/FI", "IMAGENAME eq WuMode.exe",
                             "/FO", "CSV", "/NH"], capture_output=True, timeout=5,
                            creationflags=subprocess.CREATE_NO_WINDOW, check=True)
    rows = csv.reader(result.stdout.decode("utf-8", "replace").splitlines())
    return [int(r[1]) for r in rows if len(r) >= 2 and r[0].lower() == "wumode.exe"]


def process_start(pid):
    # Never infer the instance age from the snapshot's modification time.
    kernel = ctypes.WinDLL("kernel32")
    kernel.OpenProcess.restype = ctypes.c_void_p
    handle = ctypes.c_void_p(kernel.OpenProcess(0x1000, False, pid))
    if not handle:
        raise OSError("process unavailable")
    try:
        # Compare TokenUser SIDs. Another logged-in user's Deck cannot vouch
        # for a file in this agent's LocalAppData.
        api = ctypes.WinDLL("advapi32")
        token = ctypes.c_void_p()
        if not api.OpenProcessToken(handle, 8, ctypes.byref(token)):
            raise OSError("process owner unavailable")
        try:
            owner, current = ctypes.create_string_buffer(256), ctypes.create_string_buffer(256)
            size = ctypes.c_ulong()
            for source, buf in ((token, owner), (ctypes.c_void_p(-4), current)):
                if not api.GetTokenInformation(source, 1, buf, len(buf), ctypes.byref(size)):
                    raise OSError("token unavailable")
            if not api.EqualSid(ctypes.c_void_p.from_buffer(owner),
                                ctypes.c_void_p.from_buffer(current)):
                raise OSError("process owner mismatch")
        finally:
            kernel.CloseHandle(token)
        created, exited, system, user = (ctypes.c_ulonglong() for _ in range(4))
        if not kernel.GetProcessTimes(handle, ctypes.byref(created), ctypes.byref(exited),
                                      ctypes.byref(system), ctypes.byref(user)) or exited.value:
            raise OSError("process time unavailable")
        return created.value // 10_000_000 - 11644473600
    finally:
        kernel.CloseHandle(handle)


def sync_path():
    profile = os.environ.get("WUMODE_SUPERVISOR_PROFILE")
    if profile in ("app.wumode.desktop.preview", "app.wumode.desktop.localrc",
                   "app.wumode.desktop.worktree042") and os.environ.get("LOCALAPPDATA"):
        return Path(os.environ["LOCALAPPDATA"]) / profile / "supervisor" / "sync.json"
    return None


def run(read, host, delay):
    while True:
        try:
            report(host, read())
        except (OSError, ValueError, subprocess.SubprocessError) as exc:
            LOG.warning("Supervisor unavailable: %s", type(exc).__name__)
        time.sleep(delay)


class PC:
    """The host agent owns this reporter for the lifetime of its sampling loop."""

    def subscribe(self):
        callback = ctypes.WINFUNCTYPE(ctypes.c_ulong, ctypes.c_void_p,
                                      ctypes.c_ulong, ctypes.c_void_p)

        class Subscription(ctypes.Structure):
            _fields_ = [("callback", callback), ("context", ctypes.c_void_p)]

        def power(_, event, __):
            if event == 4:  # PBT_APMSUSPEND, best effort before network suspension
                self.asleep = True
                try:
                    report(self.host, {"power": "sleep"}, timeout=0.4)
                except OSError:
                    pass
            elif event in (7, 18):  # PBT_APMRESUMESUSPEND / AUTOMATIC
                self.woke = int(time.time())
                self.asleep = False
            return 0

        self.subscription = Subscription(callback(power), None)
        api = ctypes.windll.powrprof
        handle = ctypes.c_void_p()
        status = api.PowerRegisterSuspendResumeNotification(
            2, ctypes.byref(self.subscription), ctypes.byref(handle))
        if status:
            raise OSError(status, "power subscription")
        atexit.register(api.PowerUnregisterSuspendResumeNotification, handle)

    def send(self):
        while True:
            try:
                if not self.asleep:
                    woke = self.woke
                    data = self.read()
                    if not self.asleep and woke == self.woke:
                        report(self.host, data)
            except OSError as exc:
                LOG.warning("Supervisor unavailable: %s", type(exc).__name__)
            time.sleep(15)

    def __init__(self, host):
        self.sample = 0
        self.host = host
        self.asleep = False
        self.woke = 0
        self.path = sync_path()
        try:
            self.subscribe()
        except (AttributeError, OSError):
            LOG.warning("Power events unavailable")
            self.path = None
        threading.Thread(target=self.send, daemon=True).start()

    def read(self):
        try:
            pids = deck_pids()
        except (OSError, ValueError, subprocess.SubprocessError):
            return {"deck": "unknown", "sample": self.sample}
        data = {"deck": "ok" if pids else "fail", "sample": self.sample}
        if self.path is not None and len(pids) == 1:
            try:
                with self.path.open("rb") as f:
                    raw = f.read(257)
                if len(raw) > 256:
                    return data
                sync = summary(json.loads(raw.decode("utf-8"), object_pairs_hook=unique_fields),
                               int(time.time()))
                started = process_start(pids[0])
                if started > 0 and sync["at"] > max(started, self.woke):
                    data["sync"] = sync
            except (OSError, ValueError, RecursionError, AttributeError):
                pass
        return data


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("mode", choices=["receive", "pi5"])
    parser.add_argument("config", type=Path)
    args = parser.parse_args()
    settings = json.loads(args.config.read_text())
    if args.mode == "receive":
        receive(settings)
    else:
        run(lambda: containers(settings), settings["host"], 20)
