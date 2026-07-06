package protocol

import (
	"errors"
	"reflect"
	"testing"
)

func TestEncodeDecodeRoundTrip(t *testing.T) {
	msg := Message{Type: TypePing, Name: "alice", ClientID: "id-alice", Time: 1234}

	data, err := Encode(msg)
	if err != nil {
		t.Fatal(err)
	}

	got, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if got.Type != msg.Type || got.Name != msg.Name || got.ClientID != msg.ClientID || got.Time != msg.Time {
		t.Fatalf("round trip mismatch: got %+v, want %+v", got, msg)
	}
	if len(got.Payload) != 0 {
		t.Fatalf("ping/pong message should round-trip with no payload, got %q", got.Payload)
	}
}

func TestDecodeRejectsMissingMagicPrefix(t *testing.T) {
	_, err := Decode([]byte("not a beacon message at all"))
	if !errors.Is(err, ErrNotBeaconMessage) {
		t.Fatalf("expected ErrNotBeaconMessage, got %v", err)
	}
}

func TestDecodeSurfacesRealErrorsAfterValidPrefix(t *testing.T) {
	data := append(append([]byte{}, magicPrefix...), []byte("not valid msgpack")...)
	_, err := Decode(data)
	if err == nil {
		t.Fatal("expected a decode error for malformed body after a valid prefix")
	}
	if errors.Is(err, ErrNotBeaconMessage) {
		t.Fatal("a malformed body after a valid prefix should not be reported as ErrNotBeaconMessage")
	}
}

func TestManifestRoundTrip(t *testing.T) {
	want := ManifestPayload{
		Key:        "cpu0",
		SensorType: "cpu",
		Unit:       "load",
		Argument:   "",
		Fixed:      map[string]float64{"ncpu": 4},
	}

	data, err := EncodeManifest("pic3", "id-alice", want)
	if err != nil {
		t.Fatal(err)
	}

	msg, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if msg.Type != TypeManifest || msg.Name != "pic3" || msg.ClientID != "id-alice" {
		t.Fatalf("unexpected envelope: %+v", msg)
	}

	got, err := msg.DecodeManifest()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("manifest round trip mismatch: got %+v, want %+v", got, want)
	}
}

func TestMeasurementRoundTrip(t *testing.T) {
	want := MeasurementPayload{
		"cpu0":  {"l1": 0.2, "l5": 0.3, "l15": 0.1},
		"disk1": {"free": 12000, "pct": 42.5},
	}

	data, err := EncodeMeasurement("pic3", "id-alice", want)
	if err != nil {
		t.Fatal(err)
	}

	msg, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if msg.Type != TypeMeasurement {
		t.Fatalf("unexpected type: %q", msg.Type)
	}

	got, err := msg.DecodeMeasurement()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("measurement round trip mismatch: got %+v, want %+v", got, want)
	}
}

func TestAckRoundTrip(t *testing.T) {
	cases := []AckPayload{
		{OK: []string{"cpu0", "disk1"}, Unknown: []string{"cam1"}},
		{OK: []string{"cpu0"}, Unknown: nil},
		{OK: nil, Unknown: []string{"cam1", "cam2"}},
	}

	for _, want := range cases {
		data, err := EncodeAck("pic3-dashboard", "id-bob", want)
		if err != nil {
			t.Fatal(err)
		}

		msg, err := Decode(data)
		if err != nil {
			t.Fatal(err)
		}
		if msg.Type != TypeAck {
			t.Fatalf("unexpected type: %q", msg.Type)
		}

		got, err := msg.DecodeAck()
		if err != nil {
			t.Fatal(err)
		}
		if len(got.OK) != len(want.OK) || len(got.Unknown) != len(want.Unknown) {
			t.Fatalf("ack round trip mismatch: got %+v, want %+v", got, want)
		}
		if !reflect.DeepEqual(got.OK, want.OK) && !(len(got.OK) == 0 && len(want.OK) == 0) {
			t.Fatalf("ack.OK mismatch: got %+v, want %+v", got.OK, want.OK)
		}
		if !reflect.DeepEqual(got.Unknown, want.Unknown) && !(len(got.Unknown) == 0 && len(want.Unknown) == 0) {
			t.Fatalf("ack.Unknown mismatch: got %+v, want %+v", got.Unknown, want.Unknown)
		}
	}
}

func TestDecodeManifestFailsCleanlyOnEmptyPayload(t *testing.T) {
	msg := Message{Type: TypePing, Name: "alice", ClientID: "id-alice", Time: 1234}
	if _, err := msg.DecodeManifest(); err == nil {
		t.Fatal("expected an error decoding a manifest payload from a ping/pong message with no payload")
	}
}
