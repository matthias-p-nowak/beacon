package protocol

import (
	"errors"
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
	if got != msg {
		t.Fatalf("round trip mismatch: got %+v, want %+v", got, msg)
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
