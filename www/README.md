# Rendezvous server — deploy notes

See [../docs/architecture.md](../docs/architecture.md) for the implemented design and [../docs/design.md](../docs/design.md) for the canonical spec.

## Setup

1. Point the web server's document root at `www/public/`. `www/lib/` must stay outside the served area — `www/lib/.htaccess` denies all as defense-in-depth, but the safest setup is a host where `www/lib/` isn't reachable by URL at all (e.g. one level above the public root, as here).
2. Seed the config file:
   ```
   cp www/lib/config.example.json www/lib/data/config.json
   ```
   Edit `data/config.json`: set `stun_servers`, `timezone`, and list each expected `username` with an empty `"password": ""` — the first successful `/register` call for a username fills in its password hash (trust-on-first-use).
3. Ensure the web server's PHP process can write to:
   - `www/lib/data/config.json` (passwords are written on first use)
   - `www/lib/data/state.json` (created automatically on first registration if missing)
   - `www/lib/data/logs/` (log files are created/rotated automatically)

   On shared hosting this typically means these paths need group-writable permissions (e.g. `chmod 664`/`775`) for the PHP-FPM/Apache user, or matching ownership if PHP runs as your own user.
4. `data/config.json` and `data/state.json` are runtime-writable and contain credentials/registration state — they are git-ignored and must not be committed. Only `config.example.json` is tracked.

## Routing

`www/public/.htaccess` rewrites all requests to `index.php` under Apache with `mod_rewrite`. If rewrites aren't available on your host, requests still work via `index.php?r=/stun` / `index.php?r=/register`.

## Local testing

```
php -S localhost:8080 -t www/public www/public/index.php
curl http://localhost:8080/stun
```

See `docs/architecture.md` for the full manual verification checklist (TOFU auth, TTL expiry, concurrent registrations, etc).
