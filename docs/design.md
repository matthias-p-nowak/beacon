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
  - for sensors, a list with each sensor's name and type (cpu load, mem usage, harddisk utilization, ping latency)
  - for dashboard servers, a list with type (matching sensor types) and a piecewise linear projection `[lb, up] -> [rgb1, rgb2]` of measurement values to color values

## Common client/server implementation outline

Package layout (Go module, `cmd/` + `internal/`):
```
internal/
  config/     # load beacon.json, mode dispatch, credentials, per-mode lists
  clientid/   # generate-once LUID, persisted alongside config; loaded at startup
  stun/       # discover public IP:port via STUN, over the shared UDP socket
  rendezvous/ # HTTP client for /stun and /register, request/response types
  logging/    # hourly-rollover file logger + retention trim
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
  - `/register`: POST, body is JSON with `user`, `password`, `mode` (`sensor` | `server`), `client_id` (a LUID generated once by the Go binary at its very first start and persisted locally, identifying this specific sensor/dashboard instance so multiple instances under the same user don't collide), and `address` (STUN-identified UDP address)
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
