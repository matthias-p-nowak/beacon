# beacon

Shared Go binary for sensor clients and dashboard servers. See [docs/design.md](docs/design.md) and [docs/architecture.md](docs/architecture.md) for the full system design; this file focuses on writing a correct `beacon.json`.

## Quick start

```
just build
./beacon path/to/beacon.json
```

If the config path doesn't exist, `beacon` creates it with placeholder values and exits — edit the file and rerun. If no path is given, it looks for `beacon.json` in the current directory.

## System requirements for `ping latency` sensors

A `ping latency` sensor (see the `sensors` field below) sends real ICMP echo requests, which normally requires root or `CAP_NET_RAW`. Rather than granting that to the `beacon` binary itself, this project relies on Linux's unprivileged "ping socket" support: a one-time host configuration change, not a per-binary/per-deploy step.

On the host(s) running sensors with a `ping latency` type, allow unprivileged ICMP echo for the user/group `beacon` runs as:

```
sudo sysctl -w net.ipv4.ping_group_range="<gid> <gid>"
```

Replace `<gid> <gid>` with the numeric group ID `beacon` runs as (repeated), or widen the range to cover more groups as needed. To persist across reboots, add it to `/etc/sysctl.d/`:

```
echo 'net.ipv4.ping_group_range = <gid> <gid>' | sudo tee /etc/sysctl.d/99-beacon-ping.conf
sudo sysctl --system
```

Why this over `setcap cap_net_raw+ep ./beacon`: the sysctl is a one-time system setting, whereas a file capability is attached to the binary itself and has to be reapplied after every rebuild/redeploy. This only matters if you actually configure a `ping latency` sensor — `cpu load`, `mem usage`, and `harddisk utilization` sensors, and dashboard mode, need no special privileges.

## Config file fields

| Field | Required | Notes |
|---|---|---|
| `mode` | yes | `"sensor"` or `"server"`. No other value is accepted. |
| `rendezvous_url` | yes | Base URL of the rendezvous server, e.g. `"http://localhost:8080"`. |
| `user` | yes | Rendezvous account username. One account can run multiple instances (see `name`). |
| `password` | yes | Rendezvous account password. |
| `name` | yes | Identifies *this instance*, distinct from `user`. Used to namespace this instance's log files (`logs/beacon-<name>-<hour>.log`) so a sensor and a dashboard (or two sensors under the same account) don't collide. |
| `sensors` | sensor mode | Dictionary keyed by sensor name, e.g. `{"cpu0": {"type": "cpu load"}}`. The name is what the dashboard groups measurements by and shows to the user. Each entry has a `type` (`cpu load`, `mem usage`, `harddisk utilization`, `ping latency`) and an optional `argument` for type-specific detail (e.g. which harddisk, which ping target). |
| `dashboard_types` | server mode | List of `{type, projection}`, where `projection` is a piecewise-linear mapping of measurement value ranges to colors: `[{"lower": 0, "upper": 50, "rgb1": [0,255,0], "rgb2": [255,255,0]}, ...]`. |
| `measure_interval_seconds` | no | How often a sensor measures/sends. Defaults to `60`. |
| `logging.enabled` | no | Defaults to `true`. |
| `logging.max_files` | no | Hourly log files kept before the oldest is deleted. Defaults to `5`. |
| `client_id` | no | This instance's LUID. Generated once, the first time this field is found missing, and persisted directly in this file from then on — don't copy a `client_id` value between instances. |

## What counts as "correct"

- `mode`, `rendezvous_url`, `user`, `password`, and `name` must all be present and **not left at the auto-generated placeholder value `"changeme"`** — the binary refuses to start otherwise, since these can't be guessed.
- Everything else is self-healing: if `sensors`/`dashboard_types`, `client_id`, or any of the optional fields above are missing, `beacon` fills in a sensible default (an empty list for the measurement config, a freshly generated LUID for `client_id`, the defaults noted in the table for the rest), **writes the corrected file back to disk**, and reports every correction it made — once to stderr immediately, and once to its own log after the logger starts.
- Any JSON key `beacon` doesn't recognize — at the top level, inside `logging`, inside a sensor entry, inside a `dashboard_types`/`projection` entry, anywhere — gets renamed with an `X_` prefix (e.g. a leftover `client_id_file` from an older version becomes `X_client_id_file`) and kept in the file rather than silently dropped. A key already prefixed is left alone.
- Nothing is ever silently guessed without telling you; nothing is encoded as a comment inside the JSON itself, since plain JSON has no comment syntax — corrections are reported as plain messages (stderr + log), and the file itself only ever contains real, valid JSON keys/values (including the renamed ones).
- Rerunning against an already-corrected file produces zero corrections — the process is idempotent. Note the rewritten file's keys end up in alphabetical order (a side effect of the normalization pass), not the original field order.

## Example: minimal sensor config

Write only what can't be guessed; let the rest self-heal on first run:

```json
{
  "mode": "sensor",
  "rendezvous_url": "http://localhost:8080",
  "user": "me",
  "password": "s3cret",
  "name": "pic3",
  "sensors": {
    "cpu0": { "type": "cpu load" }
  }
}
```

After the first run, `beacon` rewrites this file to also include `measure_interval_seconds`, `logging`, and a freshly generated `client_id`.

## Example: minimal dashboard config

```json
{
  "mode": "server",
  "rendezvous_url": "http://localhost:8080",
  "user": "me",
  "password": "s3cret",
  "name": "pic3-dashboard",
  "dashboard_types": [
    {
      "type": "cpu load",
      "projection": [
        { "lower": 0, "upper": 100, "rgb1": [0, 255, 0], "rgb2": [255, 0, 0] }
      ]
    }
  ]
}
```

## Common mistakes

- Leaving `user`/`password`/`name` as `"changeme"` after the file is auto-created — the binary will name exactly which field is still a placeholder.
- Using `mode: "dashboard"` — the only valid values are `"sensor"` and `"server"`.
- Copying one instance's `beacon.json` (including its `client_id`) to run a second instance — delete the `client_id` field (or the whole file) on the copy so it generates its own; it's how the rendezvous server tells multiple instances under the same `user` apart.
