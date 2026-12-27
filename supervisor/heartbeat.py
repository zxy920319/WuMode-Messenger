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


def signals(role, data, now):
    if not isinstance(data, dict):
        raise ValueError("invalid report")
    if role == "pi5" and set(data) == {"messenger", "broker"}:
        if all(v in ("ok", "fail", "unknown") for v in data.values()):
            return {k: timestamp(v, now) for k, v in data.items()}
    if role == "pc" and data == {"power": "sleep"}:
        return {name: timestamp("sleep", now) for name in ("sleep","agent","deck","sample")}
    if role == "pc" and set(data) == {"deck", "sample"}:
        sample = data["sample"]
        if (type(sample) is int and 0 <= sample <= now + 5
                and data["deck"] in ("ok", "fail", "unknown")):
            return {"sleep": None, "agent": timestamp("ok", now),
                    "deck": timestamp(data["deck"], now),
                    "sample": timestamp("ok", sample)}
    raise ValueError("unexpected fields or source")


def save(folder, values):
    for name, value in values.items():
        dest = folder / (name + ".json")
        if value is None:
            dest.unlink(missing_ok=True)
            continue
        if dest.exists() and dest.read_bytes() == json.dumps(value).encode():
            continue
        with tempfile.NamedTemporaryFile(dir=folder, delete=False) as tmp:
            tmp.write(json.dumps(value).encode())
        os.replace(tmp.name, dest)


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
                    if len(line) > 256 or not line.endswith(b"\n"):
                        continue
                    save(Path("signals"), signals(role, json.loads(line), int(time.time())))
                    conn.sendall(b"+")
                except (ValueError, OSError, RecursionError):
                    LOG.warning("Report unavailable for %s", role)


def containers(names):
    result = subprocess.run(["docker", "ps", "--filter", "status=running",
                             "--format", "{{.Names}}"], capture_output=True,
                            timeout=8, text=True, check=True)
    running = set(result.stdout.splitlines())
    return {k: "ok" if names[k] in running else "fail" for k in ("broker", "messenger")}


def deck_state():
    result = subprocess.run(["tasklist.exe", "/FI", "IMAGENAME eq WuMode.exe",
                             "/FO", "CSV", "/NH"], capture_output=True, timeout=5,
                            creationflags=subprocess.CREATE_NO_WINDOW, check=True)
    rows = csv.reader(result.stdout.decode("utf-8", "replace").splitlines())
    return "ok" if any(r and r[0].lower() == "wumode.exe" for r in rows) else "fail"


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
                    data = self.read()
                    if not self.asleep:
                        report(self.host, data)
            except OSError as exc:
                LOG.warning("Supervisor unavailable: %s", type(exc).__name__)
            time.sleep(15)

    def __init__(self, host):
        self.sample = 0
        self.host = host
        self.asleep = False
        try:
            self.subscribe()
        except (AttributeError, OSError):
            LOG.warning("Power events unavailable")
        threading.Thread(target=self.send, daemon=True).start()

    def read(self):
        try:
            deck = deck_state()
        except (OSError, subprocess.SubprocessError):
            deck = "unknown"
        return {"deck": deck, "sample": self.sample}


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
