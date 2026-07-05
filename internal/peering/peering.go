// Package peering implements the indefinite ping/pong rendezvous loop run
// after registration: ping every candidate address of every known peer,
// reply pong to any ping received, re-register (optionally re-running
// STUN) when idle too long or when a message arrives from an unrecognized
// peer, and proactively ping any newly returned peer addresses. See
// docs/design.md's "Ping/pong (peer rendezvous)" and "NAT hairpinning"
// sections.
package peering

import (
	"errors"
	"net"
	"time"

	"beacon/internal/logging"
	"beacon/internal/protocol"
)

// Peer is a remote instance confirmed reachable via ping or pong.
type Peer struct {
	Name     string
	ClientID string
	Address  string
	LastSeen time.Time

	// addressSetAt tracks when Address was last updated, for the sticky-
	// address window in Run: a peer confirmed reachable on multiple
	// candidate addresses at once shouldn't have its (fast, working)
	// recorded address clobbered by a slower candidate's reply arriving
	// later, purely due to receive-order timing.
	addressSetAt time.Time
}

// Run pings every address in initialTargets, then loops forever: waiting
// for an incoming ping/pong, replying pong to pings, and calling onMessage
// (if non-nil) after recording the sender as a known peer.
//
// If idleTimeout elapses with nothing received, or a message arrives from
// a client_id not yet in the known-peers set, Run calls reregister (true
// for the idle-timeout case, so the caller can re-run STUN discovery in
// case the public address changed; false for the unknown-peer case, where
// the addresses likely haven't changed) and proactively pings every
// address it returns.
//
// A known peer's recorded Address only changes if the last change was more
// than addressStickyWindow ago -- see the Peer.addressSetAt comment. This
// only affects which address is recorded as confirmed; every message is
// still replied to (pong) and reported via onMessage regardless of which
// candidate address it arrived from.
//
// onSend, if non-nil, is called for every successfully sent ping/pong with
// its type ("ping"/"pong"), destination ip, and port.
//
// Run only returns when conn hits a fatal error, including because the
// caller closed it -- closing conn from another goroutine is the intended
// way to make Run return for a graceful shutdown.
func Run(
	conn *net.UDPConn,
	name, clientID string,
	initialTargets []string,
	idleTimeout time.Duration,
	addressStickyWindow time.Duration,
	reregister func(restun bool) ([]string, error),
	onMessage func(peer *Peer, msg protocol.Message),
	onSend func(msgType, ip string, port int),
	log *logging.Logger,
) error {
	known := make(map[string]*Peer)
	PingAll(conn, name, clientID, initialTargets, onSend, log)

	buf := make([]byte, 2048)
	for {
		if err := conn.SetReadDeadline(time.Now().Add(idleTimeout)); err != nil {
			return err
		}

		n, raddr, err := conn.ReadFromUDP(buf)
		if err != nil {
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				log.Info("idle_timeout", map[string]any{"after": idleTimeout.String()})
				targets, rerr := reregister(true)
				if rerr != nil {
					log.Error("idle_timeout_reregister_failed", map[string]any{"error": rerr.Error()})
					continue
				}
				PingAll(conn, name, clientID, targets, onSend, log)
				continue
			}
			return err // fatal: real socket error, or conn was closed for shutdown
		}

		msg, err := protocol.Decode(buf[:n])
		if err != nil {
			if errors.Is(err, protocol.ErrNotBeaconMessage) {
				continue // not ours: stray/unrelated UDP traffic on the socket, ignore silently
			}
			log.Warn("ping_pong_decode_failed", map[string]any{"address": raddr.String(), "error": err.Error()})
			continue
		}

		peer, isKnown := known[msg.ClientID]
		if !isKnown {
			log.Info("unknown_peer", map[string]any{"client_id": msg.ClientID, "address": raddr.String()})
			targets, rerr := reregister(false)
			if rerr != nil {
				log.Error("unknown_peer_reregister_failed", map[string]any{"error": rerr.Error()})
			} else {
				PingAll(conn, name, clientID, targets, onSend, log)
			}

			now := time.Now()
			peer = &Peer{Name: msg.Name, ClientID: msg.ClientID, Address: raddr.String(), LastSeen: now, addressSetAt: now}
			known[msg.ClientID] = peer
		} else {
			peer.LastSeen = time.Now()
			peer.Name = msg.Name
			if time.Since(peer.addressSetAt) > addressStickyWindow {
				peer.Address = raddr.String()
				peer.addressSetAt = time.Now()
			}
		}

		if onMessage != nil {
			onMessage(peer, msg)
		}

		if msg.Type == protocol.TypePing {
			if err := sendMessageTo(conn, name, clientID, raddr, protocol.TypePong, onSend, log); err != nil {
				log.Warn("pong_send_failed", map[string]any{"address": raddr.String(), "error": err.Error()})
			}
		}
	}
}

// PingAll sends a ping to every address in targets over conn.
func PingAll(conn *net.UDPConn, name, clientID string, targets []string, onSend func(msgType, ip string, port int), log *logging.Logger) {
	for _, addr := range targets {
		if err := sendMessage(conn, name, clientID, addr, protocol.TypePing, onSend, log); err != nil {
			log.Warn("ping_send_failed", map[string]any{"address": addr, "error": err.Error()})
		}
	}
}

func sendMessage(conn *net.UDPConn, name, clientID, addrStr, msgType string, onSend func(msgType, ip string, port int), log *logging.Logger) error {
	addr, err := net.ResolveUDPAddr("udp4", addrStr)
	if err != nil {
		return err
	}
	return sendMessageTo(conn, name, clientID, addr, msgType, onSend, log)
}

func sendMessageTo(conn *net.UDPConn, name, clientID string, addr *net.UDPAddr, msgType string, onSend func(msgType, ip string, port int), log *logging.Logger) error {
	data, err := protocol.Encode(protocol.Message{
		Type:     msgType,
		Name:     name,
		ClientID: clientID,
		Time:     time.Now().UnixMilli(),
	})
	if err != nil {
		return err
	}
	if _, err := conn.WriteToUDP(data, addr); err != nil {
		return err
	}
	log.Info(msgType+"_sent", map[string]any{"ip": addr.IP.String(), "port": addr.Port})
	if onSend != nil {
		onSend(msgType, addr.IP.String(), addr.Port)
	}
	return nil
}
