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

`state.json`: flat `entries` array of `{user, mode, client_id, address, last_seen}` (ms epoch), unique per `(user, mode, client_id)`.

## Endpoint behavior

- `GET /stun` — no auth, returns `{"stun_servers": [...]}`.
- `POST /register` — validates `user`, `password`, `mode` (`sensor`|`server`), `client_id`, `address`; authenticates (401 `unknown_user`/`bad_password`, or trust-on-first-use if the stored password is empty); upserts into `state.json` keyed by `(user, mode, client_id)` while pruning entries older than `registration_ttl_seconds`; returns `{"peers": [...]}` for the opposite mode.

All errors are `{"error": "<code>"}`; see `Http.php`/`RegisterHandler.php` for the full status/code table.

## Notes

- `data/config.json` and `data/state.json` are runtime-writable and intentionally not committed; deploy from `config.example.json`.
- Verified manually via `php -S` + `curl`: TOFU registration, wrong/unknown-user auth failures, opposite-mode peer exchange, multiple `client_id`s under one user coexisting, TTL-based expiry/pruning, malformed-input error paths, and concurrent registrations (20 parallel requests) leaving `state.json` valid with one entry per `(user, mode, client_id)`.
