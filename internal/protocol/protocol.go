// Package protocol defines the ping/pong wire message exchanged directly
// between sensor clients and dashboard servers over UDP, once they've
// learned each other's candidate addresses from the rendezvous server. See
// docs/design.md's "Ping/pong (peer rendezvous)" section.
package protocol

import (
	"bytes"
	"errors"
	"time"

	"github.com/vmihailenco/msgpack/v5"
)

const (
	TypePing        = "ping"
	TypePong        = "pong"
	TypeManifest    = "manifest"
	TypeMeasurement = "measurement"
	TypeAck         = "ack"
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

// Message is the shared envelope for every message kind. Type selects which
// kind: "ping"/"pong" carry no Payload; "manifest"/"measurement"/"ack" do.
type Message struct {
	Type     string             `msgpack:"type"`
	Name     string             `msgpack:"name"`
	ClientID string             `msgpack:"client_id"`
	Time     int64              `msgpack:"time"` // sender's clock, ms since epoch
	Payload  msgpack.RawMessage `msgpack:"payload,omitempty"`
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

// ManifestPayload describes one sensor: its config key, type, unit,
// optional type-specific argument, and one-time "fixed" context values
// (e.g. ncpu, total). See docs/design.md's "Measurement protocol" section.
type ManifestPayload struct {
	Key        string             `msgpack:"key"`
	SensorType string             `msgpack:"type"`
	Unit       string             `msgpack:"unit"`
	Argument   string             `msgpack:"argument,omitempty"`
	Fixed      map[string]float64 `msgpack:"fixed,omitempty"`
}

// MeasurementPayload maps a sensor's config key to that sensor's current
// named values, e.g. {"cpu0": {"l1": 0.2, "l5": 0.3, "l15": 0.1}}.
type MeasurementPayload map[string]map[string]float64

// AckPayload lists, from the measurement just processed, which sensor keys
// the dashboard already had a manifest for (Ok) and which it didn't
// (Unknown) -- the sender re-sends manifests for exactly the Unknown keys.
type AckPayload struct {
	OK      []string `msgpack:"ok"`
	Unknown []string `msgpack:"unknown"`
}

// EncodeManifest builds and encodes a "manifest" message.
func EncodeManifest(name, clientID string, p ManifestPayload) ([]byte, error) {
	return encodeWithPayload(TypeManifest, name, clientID, p)
}

// EncodeMeasurement builds and encodes a "measurement" message.
func EncodeMeasurement(name, clientID string, p MeasurementPayload) ([]byte, error) {
	return encodeWithPayload(TypeMeasurement, name, clientID, p)
}

// EncodeAck builds and encodes an "ack" message.
func EncodeAck(name, clientID string, p AckPayload) ([]byte, error) {
	return encodeWithPayload(TypeAck, name, clientID, p)
}

func encodeWithPayload(msgType, name, clientID string, payload any) ([]byte, error) {
	raw, err := msgpack.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return Encode(Message{
		Type:     msgType,
		Name:     name,
		ClientID: clientID,
		Time:     time.Now().UnixMilli(),
		Payload:  raw,
	})
}

// DecodeManifest decodes m's Payload as a ManifestPayload. Call only when
// m.Type == TypeManifest.
func (m Message) DecodeManifest() (ManifestPayload, error) {
	var p ManifestPayload
	err := msgpack.Unmarshal(m.Payload, &p)
	return p, err
}

// DecodeMeasurement decodes m's Payload as a MeasurementPayload. Call only
// when m.Type == TypeMeasurement.
func (m Message) DecodeMeasurement() (MeasurementPayload, error) {
	var p MeasurementPayload
	err := msgpack.Unmarshal(m.Payload, &p)
	return p, err
}

// DecodeAck decodes m's Payload as an AckPayload. Call only when
// m.Type == TypeAck.
func (m Message) DecodeAck() (AckPayload, error) {
	var p AckPayload
	err := msgpack.Unmarshal(m.Payload, &p)
	return p, err
}
