# WuMode Supervisor

A standalone, read-only status page for Pi 4. No Messenger container changes, notifications, control actions or dependency on Hub to render. Use Go 1.27.5 or later. Run from this directory.

```sh
go test ./...
go vet ./...
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -o supervisor .
```

Copy the binary and a private copy of config.example.json to a dedicated directory (mode 0700) on a 64-bit Pi. Replace the documentation addresses with your own endpoints. Remove unused checks or set Kind to unknown. The sample sends a periodic HTTPS request to Google's connectivity endpoint. Remove it for LAN-only operation. Linux ping needs iputils-ping. Run as an unprivileged user in this directory.

```sh
umask 077
./supervisor config.json
```

On an already authorized client use SSH local forwarding, e.g. `ssh -N -L 127.0.0.1:19025:127.0.0.1:19025 pi4`. Open http://127.0.0.1:19025/ or GET /api/status. Keep the listener on loopback. Local users can read results. No public proxy, new credentials or SSH keys required. The server rejects nonlocal Host headers and non-GET methods. The API returns 503 during startup and if sampling stalls. The page refreshes every five seconds.

## Reading the results

- Names must be unique and parents listed first. Three consecutive failures confirm an outage. A confirmed failing parent suppresses new downstream failures. Successful downstream checks still count. Only a successful check closes an open incident. Duration runs from confirmation to observed recovery and can include a monitoring gap. SQLite keeps 30 days of events and unresolved incidents across restarts. The page shows the latest 100. Last-success timestamps and debounce counters reset at startup.
- ping tests reachability and tcp tests connection only. A fresh explicit sleep sample in SleepFile can explain a failed ping. Use a short expiry and clear it on wake. Silence alone never means sleep.
- http accepts a 2xx response and optionally checks Expect in the first MiB. No redirects. TokenEnv names an optional environment variable for bearer auth over HTTPS or loopback. The sample checks HA's manifest and Hub readiness, not authenticated API actions. To monitor a business read, configure an authorized read-only endpoint and an expected response fragment.
- signal reads an atomically replaced local JSON file with Unix seconds and state, e.g. `{"at":1790000000,"state":"ok"}`. Use the actual sample time, not the file copy time. Values are ok, sleep or fail. Missing data is unknown. MaxAge defaults to 120 seconds. Stale signals fail while stale observation feeds become unknown. Never infer sync or new samples from process presence.
- Use the direct device reports described below. Do not mix the legacy SSH sampler with these files.
- For optional systemd operation use the sample unit with a dedicated unprivileged service account, binary in /usr/local/bin and private configuration in /etc/wumode-supervisor. Verify SSH access and the API before enabling at boot. Stop the process to end the trial. Preserve events.db if retaining history.

## Device reports

Use Python 3.10+ and existing Tailscale device identities. No new control API or password. The receiver binds TCP 19029 to tailscale0 and the configured local IPv4, accepts only the two configured peer addresses and validates their separate schemas. Only enable it with trusted tailnet nodes. Recheck addresses on device replacement. Reports carry status and sample time only.

1. On the monitor, create a private signals directory in the Supervisor working directory. Run `python3 heartbeat.py receive receiver.json` there as an unprivileged user. Example receiver.json: `{"host":"100.64.0.4","pi5":"100.64.0.5","pc":"100.64.0.10"}`. Use host networking for a container and mount only signals writable. Keep the web listener separate. Restart on failure and boot.
2. On the Docker host run `python3 heartbeat.py pi5 sender.json` under the existing operator with access to docker ps. Example sender.json: `{"host":"100.64.0.4","messenger":"messenger-container","broker":"broker-container"}`. The process checks exact running names every 20 seconds. Missing containers fail. Loss of the observer yields an unknown observation after the expiry window.
3. On Windows, verify the running host agent's user and module path. Install heartbeat.py as supervisor_heartbeat.py beside it. Reuse its one `supervisor_heartbeat.PC(host)` created after the single-instance lock, outside the reconnect loop. Set its sample attribute to the Unix seconds of each completed measurement. A 15-second background loop reports the agent and local WuMode.exe presence independently of HA. Explicit suspend events are best effort. A new report clears sleep. Silence never implies sleep.

## Optional Deck receipt

Upgrade the Pi 4 receiver and Supervisor **before** enabling extended PC reports. An older receiver rejects the entire extended report. Keep the existing check names and events.db. Replace the sync check with the row from config.example.json, keeping the process observation first.

1. In the Deck user's private local app data directory create `supervisor/enabled` as an empty file. This opts into export only. Server monitoring must already have a source and the user must start monitoring in Deck.
2. Set `WUMODE_SUPERVISOR_PROFILE` for the same user's existing PC agent to the exact Deck application identifier (`app.wumode.desktop.preview`, `app.wumode.desktop.localrc` or `app.wumode.desktop.worktree042`). Restart that agent once when authorized. It reads only `%LOCALAPPDATA%\<identifier>\supervisor\sync.json`. An ambiguous process, unreadable start time, other owner, old instance, pre-wake timestamp, missing setting or invalid file leaves the original PC report intact.
3. The extended line can be `{"deck":"ok","sample":1790000015,"sync":{"at":1790000003,"state":"ok"}}`. Only PC may add sync. The receiver accepts at most 256 bytes including newline. The timestamp is positive Unix seconds, up to five seconds ahead. Missing or null sync, a stopped or unknown process, and sleep remove signals/sync.json. A private sync-floor.json preserves the sleep or cleared failure boundary across receiver restarts. Repeated receipts retain their source time. Only an adopted remote sample advances success. A lease, subscription acknowledgement, process or local measurement cannot do so.
4. Verify two distinct source timestamps and an interruption and recovery in an isolated setup. LastOK is the check time. The note gives age at that check. At 45 seconds a sample fails freshness. With the default 30-second cycle, three consecutive failures usually confirm an outage 105–135 seconds after the last sample, plus probe time. Page refresh does not resample. Only this row requires a healthy process observation no older than 45 seconds. Missing evidence, sleep and upstream failures cannot close an incident.

To roll back, disable extended sending first (unset the profile and restart the agent), remove the export marker, then restore the previous receiver and configuration. Keep events.db. No SSH sampler is needed.

## Optional MQTT round trip

Leave the default row unknown until an authorized path and a dedicated identity are available. Replace that row in the private configuration with

```json
{"Name":"MQTT · 消息往返","Kind":"mqtt","Target":"ssl://broker.example:8883","TokenEnv":"SUPERVISOR_MQTT","Parent":"MQTT · 容器"}
```

Set both SUPERVISOR_MQTT (password) and SUPERVISOR_MQTT_USER in the private service environment. Missing credentials yield unknown without connecting. Grant only `topic readwrite wumode/supervisor/probe`. Never reuse admin, Messenger, Deck or Hub credentials. Verify the reachable endpoint, certificate name and trust chain. A TLS tunnel still requires ssl. Use `tcp://127.0.0.1:1883` only for an authorized local plaintext proxy. The Hub subscription adapter cannot publish. Do not expose a new listener.

The probe subscribes before publishing a random QoS 1 nonce. Only its non-retained echo confirms Pi 4 → Broker → Pi 4. A PUBACK alone cannot confirm the return path. Check Messenger's container, Deck consumption and notification delivery separately.

Run `python -m unittest -v test_heartbeat`, `go test ./...` and `go vet ./...`. For cross-repository verification run Deck's `cargo test --locked -p wumode-core --lib monitor::mqtt::tests::subscribes_only_to_state_and_disconnects -- --nocapture`. Pass the JSON after `Supervisor fixture` as SUPERVISOR_DECK_FIXTURE to `go test -count=1 -v -run TestDeckReceipt`. This uses a simulated publisher, local files, a controlled clock, simulated Windows process discovery and a temporary event database.
