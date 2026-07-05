// Command beacon is the shared sensor-client / dashboard-server binary.
// This entry point implements the common startup sequence (config load,
// client_id, logging, STUN discovery, rendezvous registration) followed by
// the indefinite ping/pong peer rendezvous loop, described in
// docs/design.md. Mode-specific behavior (sensor measure/send loop,
// dashboard receive/SSE loop) is not yet implemented -- see the onMessage
// hook below.
package main

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"beacon/internal/config"
	"beacon/internal/localaddr"
	"beacon/internal/logging"
	"beacon/internal/peering"
	"beacon/internal/protocol"
	"beacon/internal/rendezvous"
	"beacon/internal/stun"
)

const (
	stunTimeout         = 3 * time.Second
	idleTimeout         = 5 * time.Minute
	addressStickyWindow = 10 * time.Second
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "beacon:", err)
		os.Exit(1)
	}
}

func run() error {
	configPath := config.DefaultPath
	if len(os.Args) > 1 {
		configPath = os.Args[1]
	}

	cfg, corrections, err := config.Load(configPath)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	for _, c := range corrections {
		fmt.Fprintln(os.Stderr, "beacon: config corrected:", c)
	}

	log, err := logging.New("logs", cfg.Name, cfg.Logging.Enabled, cfg.Logging.MaxFiles)
	if err != nil {
		return fmt.Errorf("init logger: %w", err)
	}
	log.Info("startup", map[string]any{"mode": string(cfg.Mode), "name": cfg.Name, "client_id": cfg.ClientID})
	for _, c := range corrections {
		log.Info("config_corrected", map[string]any{"detail": c})
	}

	rzClient := rendezvous.NewClient(cfg.RendezvousURL)

	stunServers, err := rzClient.GetStunServers()
	if err != nil {
		log.Error("fetch_stun_servers_failed", map[string]any{"error": err.Error()})
		return fmt.Errorf("fetch stun servers: %w", err)
	}
	if len(stunServers) == 0 {
		log.Error("no_stun_servers", nil)
		return fmt.Errorf("rendezvous server returned no stun servers")
	}

	// Bind the one local UDP socket used for STUN discovery and, later, all
	// application traffic -- the NAT-assigned public address is per-socket,
	// so discovery and data must share this exact connection.
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{Port: 0})
	if err != nil {
		log.Error("bind_udp_socket_failed", map[string]any{"error": err.Error()})
		return fmt.Errorf("bind udp socket: %w", err)
	}
	defer conn.Close()

	localPort := conn.LocalAddr().(*net.UDPAddr).Port
	localAddrs, err := localaddr.Discover(localPort)
	if err != nil {
		log.Warn("local_address_discovery_failed", map[string]any{"error": err.Error()})
	}

	publicAddr, err := discoverPublicAddress(conn, stunServers, log)
	if err != nil {
		log.Error("stun_discovery_failed", map[string]any{"error": err.Error()})
		return fmt.Errorf("stun discovery: %w", err)
	}
	log.Info("stun_discovery_ok", map[string]any{"public_address": publicAddr})

	// myAddresses is this instance's full candidate list (NAT-hairpinning
	// workaround, see docs/design.md's "NAT hairpinning" section): local
	// LAN address(es) plus the STUN-discovered public address. The public
	// entry is always last, so reregister (below) can replace just it on a
	// restun without disturbing the local candidates.
	myAddresses := append(append([]string{}, localAddrs...), publicAddr)

	fmt.Println("discovered addresses:")
	for _, a := range localAddrs {
		fmt.Printf("  - local:  %s\n", a)
	}
	fmt.Printf("  - public: %s (via STUN)\n", publicAddr)

	peers, err := rzClient.Register(cfg.User, cfg.Password, string(cfg.Mode), cfg.ClientID, myAddresses)
	if err != nil {
		log.Error("register_failed", map[string]any{"error": err.Error()})
		return fmt.Errorf("register: %w", err)
	}
	log.Info("register_ok", map[string]any{"peer_count": len(peers)})

	fmt.Printf("registered as %s (%s), client_id=%s\n", cfg.User, cfg.Mode, cfg.ClientID)
	fmt.Printf("%d peer(s) returned by rendezvous server:\n", len(peers))
	for _, p := range peers {
		fmt.Printf("  - %s (client_id=%s) %v\n", p.User, p.ClientID, p.Addresses)
	}

	reregister := func(restun bool) ([]string, error) {
		if restun {
			newPublicAddr, err := discoverPublicAddress(conn, stunServers, log)
			if err != nil {
				return nil, fmt.Errorf("restun: %w", err)
			}
			myAddresses[len(myAddresses)-1] = newPublicAddr
		}
		peers, err := rzClient.Register(cfg.User, cfg.Password, string(cfg.Mode), cfg.ClientID, myAddresses)
		if err != nil {
			return nil, fmt.Errorf("register: %w", err)
		}
		return flattenPeerAddresses(peers), nil
	}

	onMessage := func(peer *peering.Peer, msg protocol.Message) {
		// Placeholder hook for mode-specific behavior (measurement
		// send/ack, SSE update) once sensor/dashboard modes exist.
		log.Info("known_peer_message", map[string]any{"client_id": peer.ClientID, "name": peer.Name, "type": msg.Type})
		fmt.Printf("received %s from %s (client_id=%s) %s\n", msg.Type, peer.Name, peer.ClientID, peer.Address)
	}

	onSend := func(msgType, ip string, port int) {
		fmt.Printf("sent %s to %s:%d\n", msgType, ip, port)
	}

	initialTargets := flattenPeerAddresses(peers)

	// Closing conn from the signal handler unblocks peering.Run's read and
	// makes it return, since a long-running process wouldn't otherwise stop
	// on its own -- Go doesn't wait for goroutines when main() exits, but
	// here run() itself would just block forever without this.
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		sig := <-sigCh
		log.Info("shutdown_signal", map[string]any{"signal": sig.String()})
		conn.Close()
	}()

	err = peering.Run(conn, cfg.Name, cfg.ClientID, initialTargets, idleTimeout, addressStickyWindow, reregister, onMessage, onSend, log)
	if err != nil && errors.Is(err, net.ErrClosed) {
		log.Info("shutdown_complete", nil)
		return nil
	}
	return err
}

// flattenPeerAddresses concatenates every peer's candidate addresses into a
// single flat ping-target list.
func flattenPeerAddresses(peers []rendezvous.Peer) []string {
	var targets []string
	for _, p := range peers {
		targets = append(targets, p.Addresses...)
	}
	return targets
}

// discoverPublicAddress tries STUN servers in random order, over the same
// socket, until one succeeds -- matches docs/design.md's control flow
// ("uses a random entry from the list ... retries with a different entry").
func discoverPublicAddress(conn *net.UDPConn, servers []string, log *logging.Logger) (string, error) {
	shuffled := make([]string, len(servers))
	copy(shuffled, servers)
	rand.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })

	var lastErr error
	for _, server := range shuffled {
		addr, err := stun.Discover(conn, server, stunTimeout)
		if err != nil {
			log.Warn("stun_server_failed", map[string]any{"server": server, "error": err.Error()})
			lastErr = err
			continue
		}
		return addr, nil
	}
	return "", fmt.Errorf("all stun servers failed, last error: %w", lastErr)
}
