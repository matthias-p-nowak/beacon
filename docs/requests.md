# Accepted requirement decisions

- UDP measurement traffic between sensor clients and dashboard servers flows directly peer-to-peer, NAT-traversed via STUN. The rendezvous server is used only for discovery/signaling (STUN server list, registration), not as a traffic relay. See [design.md](design.md#sensor-clients).
