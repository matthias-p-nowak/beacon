# Rendezvous server (implemented)

PHP implementation under `www/`, matching [design.md](design.md#rendezvous-server).

## Layout

```
www/
  public/                # web-served document root
    index.php            # front controller / dispatch
    .htaccess            # Apache rewrite-to-index.php (optional; query-string fallback also works)
  lib/                    # private, never web-served (.htaccess denies all)
    bootstrap.php         # loads config, sets timezone, inits logger
    Router.php            # resolves request path (PATH_INFO / REQUEST_URI / ?r= fallback)
    Http.php              # JSON request/response helpers, error responses
    Config.php            # config.json load + trust-on-first-use password write (flock-guarded)
    State.php             # state.json load, upsert-and-prune, active-peer query (flock-guarded)
    Auth.php              # authenticate(): unknown_user / trust-on-first-use / bad_password
    Logger.php            # hourly-rollover JSON-line file logger with retention trim
    handlers/
      StunHandler.php      # GET /stun
      RegisterHandler.php  # POST /register
    data/
      config.json          # admin-seeded (not committed; see config.example.json)
      state.json            # runtime registration state (not committed)
      logs/                 # rendezvous-YYYY-MM-DD-HH.log
    config.example.json    # template for data/config.json
```

## Data formats

`config.json`: `stun_servers` (list), `users` (list of `{username, password}`, password empty until trust-on-first-use fills it with a `password_hash()` bcrypt hash), `timezone`, `logging` (`enabled`, `level`, `max_files`), `registration_ttl_seconds` (default 1800).

`state.json`: flat `entries` array of `{user, mode, client_id, addresses, last_seen}` (ms epoch), unique per `(user, mode, client_id)`. `addresses` is the caller's full candidate-address list (local LAN + public), not a single address — see "NAT hairpinning" below.

## Endpoint behavior

- `GET /stun` — no auth, returns `{"stun_servers": [...]}`.
- `POST /register` — validates `user`, `password`, `mode` (`sensor`|`server`), `client_id`, `addresses` (non-empty array of non-empty strings); authenticates (401 `unknown_user`/`bad_password`, or trust-on-first-use if the stored password is empty); upserts into `state.json` keyed by `(user, mode, client_id)` while pruning entries older than `registration_ttl_seconds`; returns `{"peers": [...]}` for the opposite mode, each peer carrying its own `addresses` array.

All errors are `{"error": "<code>"}`; see `Http.php`/`RegisterHandler.php` for the full status/code table.

## Notes

- `data/config.json` and `data/state.json` are runtime-writable and intentionally not committed; deploy from `config.example.json`.
- Verified manually via `php -S` + `curl`: TOFU registration, wrong/unknown-user auth failures, opposite-mode peer exchange, multiple `client_id`s under one user coexisting, TTL-based expiry/pruning, malformed-input error paths, and concurrent registrations (20 parallel requests) leaving `state.json` valid with one entry per `(user, mode, client_id)`.

# Shared Go binary — common functionality (implemented)

Go module `beacon` (`go.mod` at repo root), matching [design.md](design.md#common-clientserver-implementation-outline). Implements startup, STUN discovery, logging, and rendezvous registration; sensor/dashboard mode-specific loops are not yet implemented.

## Layout

```
go.mod
cmd/
  beacon/
    main.go              # startup sequence, mode dispatch stub
internal/
  config/
    config.go             # beacon.json load, validation, schema-driven self-healing + unknown-key renaming
  clientid/
    clientid.go           # Generate(): new random LUID, called by config.Load() when client_id is missing
  stun/
    stun.go               # minimal RFC 5389 Binding Request/Response over a caller-supplied *net.UDPConn
  localaddr/
    localaddr.go           # Discover(): non-loopback local IPv4 addresses, for NAT-hairpinning candidates
  rendezvous/
    rendezvous.go          # HTTP client: GetStunServers() / Register(), mirrors www/lib/handlers
  logging/
    logging.go            # hourly-rollover JSON-line file logger, mirrors www/lib/Logger.php
  protocol/
    protocol.go           # MessagePack ping/pong message, magic-prefixed as beacon traffic
  peering/
    peering.go            # indefinite ping/pong rendezvous loop, sticky-address bookkeeping
```

## Data formats

`beacon.json`: `mode` (`sensor`|`server`), `rendezvous_url`, `user`, `password`, `name` (mandatory, identifies this instance and namespaces its log files — distinct from `user`, since one rendezvous account can run multiple instances), `sensors` (sensor mode: a dictionary keyed by sensor name, e.g. `{"example-sensor": {"type": "cpu load", "argument": "..."}}` — `argument` is optional and type-specific, e.g. which harddisk or ping target), `dashboard_types` (dashboard mode: `[{type, projection: [{lower, upper, rgb1, rgb2}]}]`), `measure_interval_seconds`, `logging` (`enabled`, `max_files`), `client_id` (the instance's LUID, generated in place — see below).

Log files are named `logs/beacon-<name>-<hour>.log`, so multiple instances (e.g. a sensor and a dashboard) sharing the same log directory don't write to the same file or race on retention trimming.

If the config file doesn't exist, `config.Load()` writes one with placeholder values (`mode: sensor`, `rendezvous_url: http://localhost:8080`, `user`/`password`/`name: changeme`, one example sensor, defaults for the rest) and returns an error asking the user to edit it and rerun — it never starts with placeholder credentials.

If the file exists, `Load()` rejects it (no auto-fill) only when: `mode` isn't `sensor`/`server`, `rendezvous_url` is empty, or `user`/`password`/`name` are empty or still equal to the `"changeme"` placeholder — these genuinely can't be guessed. Everything else is self-healed via a schema-driven normalization pass (`internal/config/config.go`'s `fixup`, walking a `fieldSchema` tree that mirrors `Config`'s shape recursively — root object, `logging`, each `sensors` entry, each `dashboard_types`/`projection` entry):

- Missing fields with a static default (`measure_interval_seconds`, `logging.enabled`, `logging.max_files`, `sensors`, `dashboard_types` — the latter two default to an empty collection rather than blocking startup) are filled in. Presence is checked against the raw JSON via `map[string]json.RawMessage`, not Go zero-value, since e.g. `0`/`false` is ambiguous with "absent".
- `client_id` has no static default — it's dynamic. If empty/absent after normalization, `Load()` generates one (`internal/clientid.Generate()`, a 32-hex-char LUID) and embeds it directly into the config.
- Any JSON object key not recognized by the schema, **at any nesting level**, is renamed with an `X_` prefix (e.g. an old `client_id_file` key becomes `X_client_id_file`) and kept in the file rather than dropped; a key already prefixed is left alone. Map keys that are user data (sensor names in `sensors`) are never renamed — only the fixed keys inside each entry's value are schema-checked.

Corrections are filled in and the config is rewritten to disk (map-based, so key order is alphabetical rather than struct-field order) so the file stays self-documenting. `Load()` returns the list of corrections instead of embedding them as comments/throwaway keys in the JSON; `cmd/beacon/main.go` prints each to stderr immediately and logs each as `config_corrected` once the logger is up. Rerunning against an already-corrected file produces zero corrections.

## Startup sequence (`cmd/beacon/main.go`)

Load config (resolves `client_id` as part of loading) → init logger → fetch STUN server list from rendezvous `/stun` → bind one local UDP socket (`net.ListenUDP`) → discover local candidate addresses (`internal/localaddr.Discover`, using the bound socket's local port) → run STUN discovery over the same socket → print discovered addresses to stdout → call rendezvous `/register` with the full candidate list (`myAddresses` = local addresses + public STUN address, public always last) → log and print the returned peer list → register a `SIGINT`/`SIGTERM` handler that closes the socket → run `peering.Run` (indefinite ping/pong loop, below) as the final, blocking step. The socket is kept open for the process's lifetime (not yet handed off to a mode-specific loop, since sensor/dashboard behavior isn't implemented).

## NAT hairpinning fix: candidate addresses (`internal/localaddr`, `/register`'s `addresses`)

Two instances behind the same NAT/router can't generally reach each other via their STUN-discovered public addresses, since that requires the router to hairpin traffic back in through itself — most consumer routers don't support this (confirmed via manual testing, see below). The fix mirrors WebRTC/ICE: each instance advertises multiple **candidate addresses** instead of one.

`internal/localaddr.Discover(port int) ([]string, error)` enumerates non-loopback IPv4 addresses from `net.InterfaceAddrs()`, paired with the given local port. `cmd/beacon/main.go` builds `myAddresses := append(localAddrs, publicAddr)` and sends the whole list as `/register`'s `addresses` field (previously a single `address` string — see the rendezvous server's `POST /register` entry above, which now requires a non-empty array). The `/register` response's `peers[].addresses` mirrors this on the way back. `internal/rendezvous.Peer.Addresses []string` replaces the old single `Address string`.

`cmd/beacon/main.go`'s `flattenPeerAddresses` concatenates every returned peer's `Addresses` into one flat ping-target list — `internal/peering.PingAll`/`Run` needed no structural change for this, since they already just operate on a flat `[]string` of targets; a peer's multiple candidates are simply multiple entries in that list. Whichever candidate address a pong actually arrives from is the one used, so two instances on the same LAN succeed via their local candidates without the public path ever needing to hairpin.

## Sticky address (`internal/peering.Peer.addressSetAt`)

If more than one of a peer's candidates succeeds at once, always taking the most-recently-received message's source address would let a slower path's reply (arriving after a faster one purely due to receive-order timing) clobber an already-working fast address. `Peer` gains an unexported `addressSetAt time.Time`; `Run` takes a new `addressStickyWindow time.Duration` parameter (`10 * time.Second` in `main.go`, alongside `idleTimeout`). On each message, `LastSeen` (and `Name`) always update, but the recorded `Address` only changes if `time.Since(addressSetAt) > addressStickyWindow` — the first address confirmed for a peer "sticks" for that window before a different one can replace it.

## Beacon traffic marker (`internal/protocol`)

`Encode`/`Decode` prepend/strip a fixed 4-byte magic prefix (`"BCN1"`) before the MessagePack body. `Decode` returns the sentinel `ErrNotBeaconMessage` when the prefix doesn't match; `peering.Run` treats that as "not ours" and silently ignores the packet (not logged as a decode failure, sender not treated as an unknown peer), versus a real `ping_pong_decode_failed` for a correctly-prefixed-but-malformed body. This guards against stray/unrelated UDP traffic on the socket being mistaken for a peer message and triggering a spurious reregister — it's a robustness measure against accidental noise, not authentication (`/register`'s user/password check is the actual security boundary).

## Ping/pong rendezvous (`internal/protocol`, `internal/peering`)

`internal/protocol.Message` is the MessagePack-encoded (`vmihailenco/msgpack/v5`), magic-prefixed wire payload: `type` (`"ping"`/`"pong"`), `name`, `client_id`, `time` (ms since epoch).

`internal/peering.Run(conn, name, clientID, initialTargets, idleTimeout, addressStickyWindow, reregister, onMessage, onSend, log)` is the indefinite loop: it pings every address in `initialTargets`, then loops forever reading from `conn`.
- **Message received**: decode (silently ignoring `ErrNotBeaconMessage`, see above); if `client_id` isn't in the loop's `known` map, log `unknown_peer` and call `reregister(false)` (no re-STUN — the addresses likely haven't changed), then `PingAll` the returned addresses, and insert a new `Peer`. If it is known, update `LastSeen`/`Name` and apply the sticky-address rule to `Address` (above). Either way, call `onMessage(peer, msg)` if non-nil, and reply pong if the message was a ping.
- **Read times out** (`idleTimeout` elapsed with nothing received): log `idle_timeout`, call `reregister(true)` (re-runs STUN via the caller's closure), `PingAll` the returned addresses.
- **Any other read error** (including the socket being closed): `Run` returns that error — this is the only way `Run` exits, and it's how `cmd/beacon/main.go` implements shutdown: a `SIGINT`/`SIGTERM` handler goroutine calls `conn.Close()`, `Run`'s blocked `ReadFromUDP` unblocks with `net.ErrClosed`, and `main.go` treats that specific error as a clean exit (logs `shutdown_complete`, returns `nil`) rather than a failure.

`cmd/beacon/main.go` supplies `reregister` as a closure over the rendezvous client, config credentials, and `myAddresses` (its last, public-address entry is replaced in place on a restun; local entries never change). `onMessage` logs `known_peer_message` and prints a `received <type> from ...` line to stdout; `onSend` (new — called from `PingAll`/`sendMessageTo` on every successful send) prints a `sent <type> to ip:port` line to stdout — both satisfy printing every ping/pong to the console, not just the log file, since they're infrequent enough for that to be useful rather than noisy. `idleTimeout` is 5 minutes, `addressStickyWindow` is 10 seconds (both consts in `main.go`).

Every send also logs `ping_sent`/`pong_sent` with the destination `ip`/`port` on success, in addition to the existing `*_send_failed` warnings on failure — so an outbound attempt is always visible in the log, independent of whether a reply ever arrives.

Verified with automated tests: three loopback tests in `internal/peering/peering_test.go` (basic ping/pong exchange + `onMessage` delivery, idle-timeout firing `reregister(true)`, unprompted-ping-from-unknown-peer firing `reregister(false)`) plus a sticky-address bookkeeping test and three `internal/protocol` tests (encode/decode round-trip, missing-prefix rejection, malformed-body-after-valid-prefix still surfaces a real error) — all pass. Manually verified end-to-end: `POST /register` with `addresses: [...]` accepted, `state.json`/response both carry `addresses` arrays, old singular `address` now rejected as `missing_field:addresses`. Ran two real `beacon` processes (sensor + dashboard) concurrently against the local rendezvous server on this machine (which has a real non-loopback interface) — **both sides successfully exchanged ping/pong over their local LAN candidate address**, confirming the NAT-hairpinning fix actually restores connectivity between instances behind the same router; the public-address path still doesn't hairpin in this environment (unchanged, expected), but is no longer needed when a local path exists.

## Notes

- STUN implementation supports IPv4 `MAPPED-ADDRESS`/`XOR-MAPPED-ADDRESS` only, no authentication/fragmentation — sufficient for public-address discovery against standard STUN servers (e.g. Google's).
- Verified end-to-end against the real rendezvous server (`php -S` + this binary): config load, client_id generation and reuse across runs, live STUN discovery against `stun.l.google.com:19302`, and successful `/register` with the discovered address reflected in `state.json`.
- Not yet implemented: sensor measurement collection/send loop, dashboard receive/SSE loop, MessagePack encoding, hello/re-registration event handling.
