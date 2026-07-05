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
