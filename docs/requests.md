# Accepted requirement decisions

- UDP measurement traffic between sensor clients and dashboard servers flows directly peer-to-peer, NAT-traversed via STUN. The rendezvous server is used only for discovery/signaling (STUN server list, registration), not as a traffic relay. See [design.md](design.md#sensor-clients).
- A single user account can run multiple sensor clients and/or dashboard servers concurrently. Each instance is distinguished by a `client_id` (LUID), generated once by the Go binary on its very first start and persisted locally. Registrations are keyed by `(user, mode, client_id)` with a default TTL of 1800s. See [design.md](design.md#rendezvous-server).
