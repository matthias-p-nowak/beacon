// Package protocol defines the ping/pong wire message exchanged directly
// between sensor clients and dashboard servers over UDP, once they've
// learned each other's candidate addresses from the rendezvous server. See
// docs/design.md's "Ping/pong (peer rendezvous)" section.
package protocol

import (
	"bytes"
	"errors"

	"github.com/vmihailenco/msgpack/v5"
)

const (
	TypePing = "ping"
	TypePong = "pong"
)

// magicPrefix identifies a payload as beacon ping/pong traffic, so a
// stray/unrelated UDP packet landing on the socket isn't mistaken for a
// real peer message. This is a robustness measure against accidental
// noise, not authentication -- /register's user/password check is the
// actual security boundary.
var magicPrefix = []byte("BCN1")

// ErrNotBeaconMessage is returned by Decode when data doesn't start with
// magicPrefix -- the caller should treat this as "not ours, ignore",
// distinct from a real decode failure on correctly-prefixed data.
var ErrNotBeaconMessage = errors.New("protocol: not a beacon message")

// Message is the MessagePack-encoded ping/pong payload. Both directions use
// the same shape.
type Message struct {
	Type     string `msgpack:"type"`
	Name     string `msgpack:"name"`
	ClientID string `msgpack:"client_id"`
	Time     int64  `msgpack:"time"` // sender's clock, ms since epoch
}

func Encode(m Message) ([]byte, error) {
	body, err := msgpack.Marshal(m)
	if err != nil {
		return nil, err
	}
	return append(append([]byte{}, magicPrefix...), body...), nil
}

func Decode(data []byte) (Message, error) {
	if len(data) < len(magicPrefix) || !bytes.Equal(data[:len(magicPrefix)], magicPrefix) {
		return Message{}, ErrNotBeaconMessage
	}
	var m Message
	err := msgpack.Unmarshal(data[len(magicPrefix):], &m)
	return m, err
}
