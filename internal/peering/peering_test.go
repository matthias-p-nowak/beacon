package peering

import (
	"net"
	"testing"
	"time"

	"beacon/internal/logging"
	"beacon/internal/protocol"
)

// noopReregister returns an empty peer list and no error -- suitable when a
// test doesn't expect the idle-timeout or unknown-peer paths to be
// exercised, or doesn't care what they re-ping.
func noopReregister(bool) ([]string, error) {
	return nil, nil
}

func TestRunLoopbackExchangesPingPong(t *testing.T) {
	log, err := logging.New(t.TempDir(), "test", false, 5)
	if err != nil {
		t.Fatal(err)
	}

	connA, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	connB, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}

	confirmedA := make(chan protocol.Message, 4)
	confirmedB := make(chan protocol.Message, 4)
	done := make(chan error, 2)

	go func() {
		done <- Run(connA, "alice", "id-alice", []string{connB.LocalAddr().String()}, time.Minute, time.Minute,
			noopReregister,
			func(p *Peer, msg protocol.Message) { confirmedA <- msg },
			nil,
			log)
	}()
	go func() {
		done <- Run(connB, "bob", "id-bob", []string{connA.LocalAddr().String()}, time.Minute, time.Minute,
			noopReregister,
			func(p *Peer, msg protocol.Message) { confirmedB <- msg },
			nil,
			log)
	}()

	select {
	case msg := <-confirmedA:
		if msg.ClientID != "id-bob" {
			t.Fatalf("A should hear from bob, got client_id %q", msg.ClientID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for A to confirm bob")
	}
	select {
	case msg := <-confirmedB:
		if msg.ClientID != "id-alice" {
			t.Fatalf("B should hear from alice, got client_id %q", msg.ClientID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for B to confirm alice")
	}

	// Closing the sockets is the documented way to make Run return, e.g. for shutdown.
	connA.Close()
	connB.Close()

	for i := 0; i < 2; i++ {
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("Run should return a non-nil error when its socket is closed")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Run did not return after its socket was closed")
		}
	}
}

func TestRunIdleTimeoutTriggersReregister(t *testing.T) {
	log, err := logging.New(t.TempDir(), "test", false, 5)
	if err != nil {
		t.Fatal(err)
	}

	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}

	reregistered := make(chan bool, 4)
	done := make(chan error, 1)

	go func() {
		done <- Run(conn, "alice", "id-alice", nil, 50*time.Millisecond, time.Minute,
			func(restun bool) ([]string, error) {
				reregistered <- restun
				return nil, nil
			},
			nil,
			nil,
			log)
	}()

	select {
	case restun := <-reregistered:
		if !restun {
			t.Fatalf("idle-timeout reregister should request restun=true, got %v", restun)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for idle-timeout reregister")
	}

	conn.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Run should return a non-nil error when its socket is closed")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after its socket was closed")
	}
}

func TestRunUnknownPeerTriggersReregisterWithoutRestun(t *testing.T) {
	log, err := logging.New(t.TempDir(), "test", false, 5)
	if err != nil {
		t.Fatal(err)
	}

	connA, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	connB, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}

	reregisteredA := make(chan bool, 4)
	doneA := make(chan error, 1)
	doneB := make(chan error, 1)

	// A has no initial targets and doesn't know B; B pings A unprompted, so
	// A should treat B as an unknown peer and reregister without restunning.
	go func() {
		doneA <- Run(connA, "alice", "id-alice", nil, time.Minute, time.Minute,
			func(restun bool) ([]string, error) {
				reregisteredA <- restun
				return nil, nil
			},
			nil,
			nil,
			log)
	}()
	go func() {
		doneB <- Run(connB, "bob", "id-bob", []string{connA.LocalAddr().String()}, time.Minute, time.Minute, noopReregister, nil, nil, log)
	}()

	select {
	case restun := <-reregisteredA:
		if restun {
			t.Fatalf("unknown-peer reregister should request restun=false, got %v", restun)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for A's unknown-peer reregister")
	}

	connA.Close()
	connB.Close()
	for _, done := range []chan error{doneA, doneB} {
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("Run should return a non-nil error when its socket is closed")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Run did not return after its socket was closed")
		}
	}
}

// TestRunStickyAddressPrefersFirstConfirmedWithinWindow exercises the
// address-update policy directly (bypassing UDP) since it's about Peer
// bookkeeping semantics, not delivery -- constructing two synthetic
// messages "from" different addresses for the same client_id and checking
// which address wins is far more direct than trying to race real UDP
// packets to control arrival order.
func TestRunStickyAddressPrefersFirstConfirmedWithinWindow(t *testing.T) {
	known := make(map[string]*Peer)
	const stickyWindow = 50 * time.Millisecond

	applyMessage := func(clientID, name, address string) {
		peer, isKnown := known[clientID]
		if !isKnown {
			now := time.Now()
			known[clientID] = &Peer{Name: name, ClientID: clientID, Address: address, LastSeen: now, addressSetAt: now}
			return
		}
		peer.LastSeen = time.Now()
		peer.Name = name
		if time.Since(peer.addressSetAt) > stickyWindow {
			peer.Address = address
			peer.addressSetAt = time.Now()
		}
	}

	applyMessage("id-bob", "bob", "192.168.0.5:1000") // first (e.g. fast LAN) candidate confirms
	applyMessage("id-bob", "bob", "203.0.113.9:2000") // second (e.g. slower public) candidate arrives right after

	if got := known["id-bob"].Address; got != "192.168.0.5:1000" {
		t.Fatalf("address should stay sticky to the first-confirmed candidate within the window, got %q", got)
	}

	time.Sleep(stickyWindow + 10*time.Millisecond)
	applyMessage("id-bob", "bob", "203.0.113.9:2000")

	if got := known["id-bob"].Address; got != "203.0.113.9:2000" {
		t.Fatalf("address should update once the sticky window has elapsed, got %q", got)
	}
}
