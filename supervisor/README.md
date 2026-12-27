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
- For an authorized MQTT test, change the unknown row to kind mqtt with Target ssl://broker.example:8883 or a forwarded tcp://127.0.0.1:1883. Set TokenEnv to the password variable name and append _USER for its username variable. Grant the test identity publish/subscribe only on wumode/supervisor/probe. Each test sends one non-retained random nonce and requires its own reply. Never reuse an admin account. Without this optional configuration no message is sent.
- For optional systemd operation use the sample unit with a dedicated unprivileged service account, binary in /usr/local/bin and private configuration in /etc/wumode-supervisor. Verify SSH access and the API before enabling at boot. Stop the process to end the trial. Preserve events.db if retaining history.

## Device reports

Use Python 3.10+ and existing Tailscale device identities. No new control API or password. The receiver binds TCP 19029 to tailscale0 and the configured local IPv4, accepts only the two configured peer addresses and validates their separate schemas. Only enable it with trusted tailnet nodes. Recheck addresses on device replacement. Reports carry status and sample time only.

1. On the monitor, create a private signals directory in the Supervisor working directory. Run `python3 heartbeat.py receive receiver.json` there as an unprivileged user. Example receiver.json: `{"host":"100.64.0.4","pi5":"100.64.0.5","pc":"100.64.0.10"}`. Use host networking for a container and mount only signals writable. Keep the web listener separate. Restart on failure and boot.
2. On the Docker host run `python3 heartbeat.py pi5 sender.json` under the existing operator with access to docker ps. Example sender.json: `{"host":"100.64.0.4","messenger":"messenger-container","broker":"broker-container"}`. The process checks exact running names every 20 seconds. Missing containers fail. Loss of the observer yields an unknown observation after the expiry window.
3. On Windows, install heartbeat.py as supervisor_heartbeat.py beside the PC host agent. After acquiring its single-instance lock create one `supervisor_heartbeat.PC(host)`. Set its sample attribute to the Unix seconds of each completed measurement. Do not advance it in the heartbeat thread. A 15-second background loop reports the agent and local WuMode.exe presence independently of HA. This does not verify Deck sync. Explicit suspend events are best effort. A new report clears sleep. A missing power signal is never inferred from silence.
4. Verify advancing timestamps on both senders before switching the check targets. Stop any previous observation job. For rollback restore the prior checks and sampler, stop the senders and receiver, and keep the event database. Test using `python -m unittest test_heartbeat`.
