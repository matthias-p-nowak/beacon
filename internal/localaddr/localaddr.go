// Package localaddr discovers this host's local (LAN) IPv4 addresses, used
// as candidate addresses alongside the STUN-discovered public address to
// work around NAT hairpinning between two instances behind the same
// router. See docs/design.md's "NAT hairpinning" section.
package localaddr

import (
	"fmt"
	"net"
)

// Discover returns "ip:port" for every non-loopback IPv4 address on this
// host's network interfaces, paired with port (the local port already
// bound for STUN/ping-pong traffic).
func Discover(port int) ([]string, error) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil, fmt.Errorf("list network interfaces: %w", err)
	}

	var out []string
	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip4 := ipNet.IP.To4()
		if ip4 == nil || ip4.IsLoopback() {
			continue
		}
		out = append(out, fmt.Sprintf("%s:%d", ip4.String(), port))
	}
	return out, nil
}
