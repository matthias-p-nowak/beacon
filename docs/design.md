# Purpose

This project provides the infrastructure for monitoring a system of machines behind firewalls.

Participants:
- rendezvous server, for peer discovery
- sensor clients, sending measurement values
- dashboard servers, receiving measurements and creating dashboards
- dashboard clients, single webpage in browser, updated via SSE

# Sensor clients and dashboard servers

- share a single binary, programmed in Go
- optional argument is a JSON config file, otherwise a fixed `beacon.json` is used
  - specifies mode
  - specifies rendezvous server
  - contains user credentials
  - a mandatory `name` identifying this instance (distinct from the rendezvous `user` account, which can run multiple instances) — used to keep each instance's log files separate
  - for sensors, a dictionary keyed by sensor name (used by the dashboard server to group measurements and let the user identify which machine is reporting), each value giving the type (cpu load, mem usage, harddisk utilization, ping latency) and an optional type-specific argument (e.g. which harddisk, which ping target)
  - for dashboard servers, a list with type (matching sensor types) and a piecewise linear projection `[lb, up] -> [rgb1, rgb2]` of measurement values to color values
- the client's LUID (`client_id`) lives directly in the config file, generated once the first time it's found missing and persisted there from then on (no separate client-id file)
- if the config file doesn't exist, the binary creates it with placeholder values for the mandatory fields it cannot guess (mode, rendezvous server, user credentials) and sensible defaults for the rest (logging), then exits with an error telling the user to edit the file and rerun — it does not proceed with placeholder credentials
- if the config file exists, only the fields that genuinely can't be guessed (mode, rendezvous server, `name`, user credentials) are checked for presence and non-placeholder values; the binary refuses to start if any are still at their auto-generated placeholder
- everything else is filled in automatically if missing — `client_id`, measure interval, logging settings, and the mode-specific sensor/dashboard-type list (an absent list defaults to empty rather than blocking startup) — and the corrected values are written back into the config file, since the config file should stay self-documenting
- any JSON key the binary doesn't recognize, at any nesting level (root, inside `logging`, inside a sensor entry, etc.), is renamed with an `X_` prefix (unless already prefixed) and kept in the file rather than silently dropped — this also means renaming a field (like the old client-id-file path) shows up automatically as a visible `X_`-prefixed leftover on the next run
- corrections are never encoded as comments or throwaway keys inside the JSON; they are reported to stderr and to the log

## Common client/server implementation outline

Package layout (Go module, `cmd/` + `internal/`):
```
internal/
  config/     # load beacon.json, mode dispatch, credentials, per-mode lists
  clientid/   # generate-once LUID, persisted alongside config; loaded at startup
  stun/       # discover public IP:port via STUN, over the shared UDP socket
  rendezvous/ # HTTP client for /stun and /register, request/response types
  logging/    # hourly-rollover file logger + retention trim
  protocol/   # MessagePack ping/pong wire message, shared by both modes
  peering/    # sends ping to peers, replies pong, records confirmed peers
cmd/
  beacon/     # main package: parses optional config path arg, dispatches to
              # sensor or dashboard mode per config's "mode" field
```

Startup sequence (shared by both modes):
1. Load config file (arg path or fixed `beacon.json`).
2. Load-or-generate `client_id` (LUID) — generated once on the very first run, persisted next to config; every subsequent run reuses it.
3. Init logger (hourly rollover, retention from config's logging section).
4. Fetch STUN server list from rendezvous `/stun`.
5. Bind the one local UDP socket that will be used for all subsequent traffic; pick a random STUN entry and discover the public IP/port **over that same socket**; retry a different entry (same socket) on failure; log the result.
6. Call rendezvous `/register` with `user`, `password`, `mode`, `client_id`, `address`; store the returned opposite-mode peer list.
7. Hand off into the mode-specific loop (sensor measure/send loop, or dashboard receive/SSE loop).

STUN discovery must run over the same local UDP socket that later carries actual sensor↔dashboard measurement traffic: the public `ip:port` a NAT assigns is per-socket, so discovering it on one socket and then sending application data from a different one would break NAT traversal. The socket is bound once at startup and kept open for the process's lifetime — reused for the `/register` address and for all subsequent measurement/ack UDP traffic.

The logging module matches the rendezvous server's PHP logger (`www/lib/Logger.php`) for consistency: JSON-line entries with `ts_ms`, one file per hour, retention trimmed via directory listing sorted by filename.

The registration module is a thin HTTP client for the two rendezvous endpoints; re-registration is event-triggered (idle timeout, or a hello from an unknown peer — see the state diagram below), not interval-based.

### Ping/pong (peer rendezvous)

After registering, each instance has a list of opposite-mode peers from the rendezvous server, each with a list of **candidate addresses** (see "NAT hairpinning" below) rather than a single address. It sends a `ping` to every candidate address of every peer over the shared UDP socket; a peer replies with a `pong`. Both directions use the same MessagePack-encoded payload: `type` (`"ping"` or `"pong"`), `name`, `client_id`, and `time` (sender's clock, ms since epoch), prefixed with a fixed magic marker (see below) identifying it as beacon traffic. Receiving either a ping or a pong from an address confirms that peer as reachable via that address.

After the initial ping burst, the instance enters an indefinite loop: it waits for incoming ping/pong messages, replying pong to any ping. If no message arrives within an idle timeout (5 minutes) — a possible sign the public IP/NAT mapping changed — it re-runs STUN discovery and re-registers, then proactively pings every candidate address in the freshly returned peer list. If a message arrives from a `client_id` not yet known, it re-registers (without re-running STUN, since the addresses likely haven't changed) and likewise pings the freshly returned list. A known peer's message updates its last-seen time; reacting to the message's content beyond that (the "do specific task" step) is a placeholder hook for future mode-specific behavior (measurement send/ack, SSE), since sensor/dashboard modes aren't implemented yet.

Discovered addresses and every ping/pong sent or received are printed to stdout (in addition to the log file) — these are infrequent enough that per-event console output is useful rather than noisy.

### NAT hairpinning

Two instances behind the same NAT/firewall often can't reach each other via their STUN-discovered public addresses: that requires the router to hairpin traffic back in through itself, which most consumer routers don't support. The fix (the same technique WebRTC/ICE uses) is to never rely on a single address per instance: each instance also discovers its own local LAN address(es) and includes them, alongside its public address, as a list of **candidate addresses** sent to `/register`. The rendezvous server just stores and relays this list — it's still discovery/signaling only, never a traffic relay. Every candidate for every peer gets pinged; whichever address a pong actually arrives from is the one that's used, so two instances on the same LAN succeed via their local addresses without the public path ever needing to hairpin.

If more than one candidate for a peer succeeds at once, the first address confirmed "sticks" for 10 seconds before a different address for the same peer is allowed to replace it — otherwise a slower path's reply arriving after a faster one's would overwrite the faster, already-working address purely due to receive-order timing, biasing towards the *slowest* successful route instead of the fastest.

### Beacon traffic marker

Ping/pong messages are prefixed with a fixed magic byte marker before the MessagePack body, so a stray/unrelated UDP packet landing on the socket (port scanner, some other application) isn't mistaken for a real peer message and doesn't trigger a spurious re-register. This is a robustness measure against accidental noise, not an authentication mechanism — `/register`'s user/password check is the actual security boundary; ping/pong only ever runs between addresses that already came from an authenticated registration.

## Sensor types

Sensor implementations are OS-dependent (separate Linux/Windows source, conditional compilation). Two principles apply across all types:

- **Value scale**: each type reports in whatever unit is natural for it (load-average, kB, MB, ms, seconds) — not normalized to a uniform 0-100 scale. A dashboard type's `projection` bounds are interpreted per-type accordingly.
- **Raw values, dashboard normalizes**: a sensor sends raw/absolute measured values, plus a small set of "fixed" context values once (not on every measurement) — e.g. CPU sends `num_cpu` once, harddisk sends total size once. Percentage/utilization math is the dashboard's responsibility, not precomputed sensor-side. Two exceptions: the `log` type (see below) — a keyword count is meaningless without a time window baked in somewhere, and that window lives in the sensor, not the dashboard — and `harddisk utilization`, which also sends a precomputed used-percentage alongside its raw values, since the underlying system-stats library already computes it for free.

Each sensor's config `type` has a short form and, on Linux/Windows, an internal implementation identifier (Linux: `-l` suffix, Windows: `-w` suffix, e.g. `cpu-l`/`cpu-w`) and sends a general description of itself alongside the configured server's OS and fixed values.

### cpu load — `"cpu"`
- Linux: the three standard load averages (1/5/15-minute).
- Windows: via `GetSystemTimes()` — idle, kernel, and user time (kernel time **includes** idle time, it's not a separate exclusive category); total = kernel + user, busy % = `1 - idle / (kernel + user)`.
- Fixed value: `num_cpu`.

### mem usage — `"mem"`
- Linux: `memfree`, `memavailable`, `buffers`, `cached` (unit kB), the same set `xosview` uses.
- Fixed value: `memtotal`.

### harddisk utilization — `"hd"`
- `argument`: path to the mount point or drive.
- Measures disk **space** usage, not I/O activity/busy-time — simpler, stable, matches an "alert at 90% full" use case; I/O `%util` would need interval-sampled `/proc/diskstats`, and a single instantaneous read isn't meaningful there.
- Reports free/available space (unit MB), plus a precomputed used-percentage (exception to the raw-values-only principle above). Fixed value: total size.

### ping latency — `"ping"`
- `argument`: target IP or DNS name, plus a human-friendly description of the host.
- Measured via real ICMP echo, not a TCP connect probe — some target devices (e.g. GigE Vision cameras) are UDP-only with no TCP service to connect to; ICMP works at the IP layer regardless of what the target speaks above it.
- Unprivileged ICMP requires a one-time host config, not a binary capability — see `README.md`'s "System requirements for `ping latency` sensors" (`net.ipv4.ping_group_range` sysctl). No change needed to the `beacon` binary or its deployment artifact.
- Reports response time (unit ms).

### uptime — `"uptime"`
- No argument, no fixed values.
- Reports system uptime in seconds (not days — dashboard formats as needed). Linux: `/proc/uptime`'s first field. Windows: `GetTickCount64()` converted to seconds — not the older 32-bit `GetTickCount()`, which wraps around after ~49.7 days.

### log — `"log"`
- `argument`: a file glob pattern (may match several files, e.g. `app.log`, `app-2026-07-04.log`, `app-2026-07-05.log`), a human-friendly description, and a configurable list of keywords to count (not fixed to "error"/"warning" — lets users watch for app-specific tags).
- Windowing: among files matching the glob, only the **newest** one (highest mtime) is "current" — older matches are ignored, not aggregated. The sensor incrementally reads only newly-appended lines from the current file (tracked by byte offset, not re-scanned from the start each pass) and keeps a running per-keyword count. When a *different* file becomes the newest match (rotation), that's a new current file: counts reset to 0 and reading starts fresh from its beginning. Net effect: the count is "matches since this file became active," so the effective window rides along with whatever rotation policy is already in place (daily rotation → up to ~24h, hourly → up to ~1h, size-based → variable) — no artificial fixed clock window or timestamp bucketing needed.
- Matching: case-insensitive substring match per line against each keyword — log formats aren't consistent about capitalization, so case-insensitive avoids silently under-counting.

## Sensor implementation

How each sensor type above actually reads its value on Linux/Windows.

**`cpu`/`mem`/`hd`/`uptime` — `github.com/shirou/gopsutil`**, chosen over hand-rolled `/proc`-parsing + `golang.org/x/sys/windows` syscalls after confirming it exposes the raw values these types need, not just precomputed percentages: `load.Avg()` (Linux) returns `Load1`/`Load5`/`Load15` straight from `/proc/loadavg`; `mem.VirtualMemory()` returns `Total`/`Free`/`Available`/`Buffers`/`Cached`, the same raw `/proc/meminfo` fields hand-parsing would produce; `disk.Usage(path)` returns raw `Free`/`Total` alongside a precomputed `UsedPercent`; `host.Uptime()` returns seconds directly. This removes essentially all per-OS conditional-compilation code for these four types — it's the project's first real dependency beyond `msgpack` (a step away from the hand-rolled-everything style used for STUN), so pin a specific version given `gopsutil`'s history of breaking changes across v2→v3→v4.
- `cpu`: Linux via `load.Avg()`; Windows via `cpu.Times()` (idle/kernel/user, matching the `GetSystemTimes`-derived fields in Sensor types above). `ncpu` (fixed) is `runtime.NumCPU()` — Go stdlib, no OS-specific call at all.
- `mem`: `mem.VirtualMemory()` on both platforms; `Buffers`/`Cached` are Linux-only fields (zero/absent on Windows, matching the Linux-specific field list above). Fixed: `Total` from the same call.
- `hd`: `disk.Usage(path)` on both platforms, including its `UsedPercent` (per the exception noted in Sensor types).
- `uptime`: `host.Uptime()` on both platforms.

**`ping` — `golang.org/x/net/icmp`** unprivileged ping socket: matches the `net.ipv4.ping_group_range` sysctl approach on Linux (see README.md's "System requirements for `ping latency` sensors"); on Windows, ICMP echo via `IcmpSendEcho`/`IcmpSendEcho2` is unprivileged by default, no equivalent host setup needed there. Rejected: shelling out to the system `ping` binary and parsing its stdout — output format varies across OS/locale/implementation (busybox vs. iputils vs. Windows' `ping.exe`), fragile for no benefit over a proper library call.

**`log` — hand-rolled tailer, polling on `measure_interval_seconds`** (not event-driven): when the interval elapses, find the current (newest-by-mtime) matching file, scan from the last known byte offset to end-of-file, case-insensitive substring-match each configured keyword against the new lines, then update the stored offset (and mtime/size, to detect rotation — a different newest file or the size going backwards resets the offset to 0). No dependency; matches the `tail -F`-style behavior in Sensor types exactly, since the multi-glob "pick newest" + reset-on-rotation policy isn't something an off-the-shelf tailer does out of the box anyway. Rejected: `github.com/hpcloud/tail` (would still need the same custom glob/pick-newest/reset-on-rotation logic on top, only saving the trivial "read new lines since last offset" part) and `fsnotify`-driven watching (overkill given the measurement is only reported once per interval regardless, so reacting to file changes immediately buys nothing).

## Measurement protocol

Wire message design for carrying sensor values from sensor clients to dashboard servers, once ping/pong (above) has confirmed a peer reachable. Extends the existing ping/pong envelope (MessagePack, magic-prefixed) rather than inventing a separate wire format, so there's one dispatch point on the receiving end instead of trial-decoding against multiple formats.

**Envelope** (shared by all message kinds, including ping/pong): `type` (`"ping"` | `"pong"` | `"manifest"` | `"measurement"` | `"ack"`), `name`, `client_id`, `time` — unchanged from ping/pong's existing shape — plus a type-specific payload for `manifest`/`measurement`/`ack` (ping/pong carry none).

**`manifest`** — one message *per sensor* (not batched — see sizing note below), sent once per confirmed dashboard peer and re-sent on the same trigger as re-registration (peer becomes unknown again), plus on-demand (see `ack` below). Payload: `key` (the sensor's config key — distinct from the envelope's `name`, which identifies the instance, not the sensor), `type`, `unit`, `argument` (if the type has one), and `fixed` (a small map of one-time context values, e.g. `ncpu`, `total` — see field-key table below). Sizing: a single batched manifest covering many sensors (e.g. 12 `ping` + several `hd` entries) was estimated at ~1400-1500 bytes — at or over a standard 1500-byte Ethernet MTU, risking IP fragmentation on a message with no independent-packet-loss tolerance, over paths (embedded/camera devices) where fragmented UDP is often unreliable. Since `manifest` is sent rarely (not every report cycle, unlike `measurement`), the "batch to cut packet count" tradeoff doesn't apply, so it's split one-per-sensor instead.

**`measurement`** — one combined message per report cycle: all of an instance's configured sensors' current readings batched into a single message per `measure_interval_seconds` tick (they already share one interval, and batching here — unlike `manifest` — actually cuts UDP traffic without a sizing risk, since a full measurement payload across many sensors was estimated at only ~700-900 bytes). Payload: a map from sensor `key` to that sensor's current named values, e.g. `{"cpu0": {"l1": 0.2, "l5": 0.3, "l15": 0.1}, "disk1": {"free": 12000}}` — generic named-value maps rather than a rigid per-type struct.

Field keys are shortened on the wire (short but still unique/derivable from the long name, not opaque codes needing a lookup table) — `manifest`'s `unit`/`fixed` entries use the same keys, so a manifest and the measurements it describes always share one vocabulary:
- `cpu`: `l1`/`l5`/`l15` (Linux 1/5/15-minute load); `idle`/`kern`/`user` (Windows); fixed: `ncpu`
- `mem`: `free`/`avail`/`buf`/`cache`; fixed: `total`
- `hd`: `free`/`avail`/`pct` (`pct` is the exception noted in Sensor types above — a precomputed used-percentage sent alongside the raw values); fixed: `total`
- `ping`: `rtt`
- `uptime`: `secs`
- `log`: **not** abbreviated — its keys are the user's own configured keywords (e.g. `"error"`, `"panic"`), meaningful labels chosen by the user rather than internal field names, so shortening them would destroy their meaning

**`ack`** — dashboard's reply to a received `measurement`. Primarily a liveness signal (matches the existing "checks the latest received acknowledgement per server; evicts a server when its last ack was too old" control flow), same role pong plays for ping/pong. It also doubles as the recovery signal for a missing `manifest`: payload is two lists of sensor keys from the just-processed measurement — `ok` (already had a manifest, recorded) and `unknown` (no manifest on file, value dropped for this cycle, not buffered). On receiving `unknown` keys, the sensor client re-sends `manifest` for exactly those keys — targeted, on-demand retransmission rather than blind periodic resending or dashboard-side buffering. This is how a lost one-shot `manifest` packet self-heals, within roughly two round trips: measurement (unknown) → ack flags it → manifest resent → next measurement recognized → ack moves it to `ok`.

**Eviction threshold**: default 5 missed acks/measurements before eviction (configurable, per the sensor control-flow's existing "a configurable number of tries"/"too old" wording), applied symmetrically — a sensor drops a dashboard after 5 consecutive un-acked measurements, and a dashboard drops a sensor after 5 consecutive report intervals with no measurement received.

## Sensor clients

- maintain a list of registered dashboard servers
- obtain measurements and send them via UDP directly to all registered dashboard servers (peer-to-peer, NAT-traversed via STUN; the rendezvous server only handles discovery/signaling, not traffic relay)
- dashboard servers acknowledge receipt via UDP
- messages are encoded using MessagePack
- except during initialization, the sensor client waits for the measure interval to elapse or reacts to incoming UDP messages
- the measure interval is configurable
- when a dashboard server does not acknowledge measurements for a configurable number of tries, it gets removed from the registered list

### States

```mermaid
graph TB

init(Initialization)
stun(Get Stun list)
stunning(Discover public IP/port)
register(Register with Rendezvous Server)
w{{wait}}
m[[Measure and send]]
d(done)
r[[Receive ack]]
idle(Idle too long)
hello[[Receive a hello]]
known{{Known server?}}

init --> stun --> stunning --> register --> w
d --> w
w -- interval elapsed --> m --> d
w --> r --> d
w --> idle --> stun
w --> hello --> known 
known -- yes -->  w
known -- no --> register
```

### Communication with rendezvous and dashboard server

```mermaid
%%{init: {"sequence": {"mirrorActors": false}}}%%
sequenceDiagram
participant R as Rendezvous server
participant C as Client
participant S as Dashboard server

C ->>+ R: register
R ->>- C: list of servers

loop
alt hello from unknown server
S ->> C: hello
C ->>+ R: register
R ->>- C: list of servers
C ->> S: hello
C ->> S: measurement
S ->> C: ack
else known server
C ->>+ S: measurement
S ->> C: ack
end
end
```

### Control flow

- on very first start ever, generates a unique LUID (`client_id`) and persists it locally; reused on every subsequent start and included in every `/register` call
- initialization: reads JSON config file
- contacts rendezvous server, retrieves list of STUN servers
- uses a random entry from the list to try to obtain public IP and port for the UDP access port
  - retries with a different entry when this one fails
  - logs the result
- registers itself with the rendezvous server
- obtains list of dashboard servers
- sends a hello to servers, including the list of measurement items (name, type from the known list of measurement types, unit e.g. ms/%)
- when the interval has elapsed:
  - sends measurement in a MessagePack-encoded message to the UDP port of the dashboard server
  - checks the latest received acknowledgement per server; evicts a server when its last ack was too old

## Dashboard servers

- maintain a list of registered sensor clients
- receive measurements, update the dashboard, and send update messages to dashboard clients
- sensor clients contact the dashboard server directly over UDP
- users can retrieve the dashboard UI at any time, and many concurrent users may be connected
- new measurements are forwarded to connected users via SSE and acknowledged back to the sensor client
- when a hello arrives from an unknown sensor client, the dashboard server re-registers with the rendezvous server and refreshes its sensor list

### Communication with rendezvous, sensors, and users

```mermaid
%%{init: {"sequence": {"mirrorActors": false}}}%%
sequenceDiagram
participant R as Rendezvous
participant S as Sensor
participant D as Dashboard
actor U as User
D ->>+ R: get `/stun`
R ->>- D: list of stun servers
D ->>+ R: register
R ->>- D: list of sensors
D ->> S: hello
U ->>+ D: get '/'
D ->> U: `index.html`
loop
S ->> D: UDP measurement package
D ->> U: SSE update
D ->> S: Ack
end
```

## Logging

- both dashboard server and sensor client log to files
- timestamps in ms
- rollover each hour
- max kept number of files: default 5, configurable

# Rendezvous server

- programmed in PHP, hosted by a provider
- located inside `www`, split into a visible `index.php` and a part outside the served area
- config is read and written to a JSON file `config.json`:
  - list of STUN servers
  - list of users
  - timezone
  - logging settings
- first time a valid user connects and presents a password, that password is saved in `config.json` and used to authenticate the user on subsequent connections (trust-on-first-use)
- `$_SESSION` maintains the registered dashboard server and sensor client lists
- Endpoints:
  - `/stun`: GET, returns JSON list of STUN servers
  - `/register`: POST, body is JSON with `user`, `password`, `mode` (`sensor` | `server`), `client_id` (a LUID generated once by the Go binary at its very first start and persisted locally, identifying this specific sensor/dashboard instance so multiple instances under the same user don't collide), and `addresses` (a non-empty list of candidate UDP addresses for this instance — its local LAN address(es) plus its STUN-identified public address, see "NAT hairpinning" above)
- registrations are upserted keyed by `(user, mode, client_id)` and expire after a configurable TTL (default 1800s) if not refreshed

## Communication

A client can be a sensor client or a dashboard server.

```mermaid
%%{init: {"sequence": {"mirrorActors": false}}}%%
sequenceDiagram
participant R as Rendezvous server
participant C as Client

C ->>+ R: get /stun
R ->>- C: returns json list of stun servers
loop register
C ->>+ R: `/register`
R ->>- C: returns current list
end
```
