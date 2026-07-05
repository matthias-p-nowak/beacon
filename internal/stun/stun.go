// Package stun implements the minimal subset of RFC 5389 needed to learn a
// UDP socket's public-facing address/port: a Binding Request/Response
// exchange with no authentication or fragmentation support.
//
// Discovery MUST run over the same *net.UDPConn that will later carry the
// application's actual traffic -- the public address a NAT assigns is
// per-socket, so discovering it on one socket and sending data from another
// would break NAT traversal.
package stun

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"net"
	"time"
)

const (
	magicCookie        uint32 = 0x2112A442
	bindingRequest     uint16 = 0x0001
	bindingSuccessResp uint16 = 0x0101

	attrMappedAddress    uint16 = 0x0001
	attrXorMappedAddress uint16 = 0x0020

	familyIPv4 byte = 0x01
)

// Discover sends a STUN Binding Request to server over conn and returns the
// public "ip:port" address the server observed for this socket.
func Discover(conn *net.UDPConn, server string, timeout time.Duration) (string, error) {
	addr, err := net.ResolveUDPAddr("udp4", server)
	if err != nil {
		return "", fmt.Errorf("resolve stun server %q: %w", server, err)
	}

	txID := make([]byte, 12)
	if _, err := rand.Read(txID); err != nil {
		return "", fmt.Errorf("generate transaction id: %w", err)
	}

	req := make([]byte, 20)
	binary.BigEndian.PutUint16(req[0:2], bindingRequest)
	binary.BigEndian.PutUint16(req[2:4], 0) // length: no attributes
	binary.BigEndian.PutUint32(req[4:8], magicCookie)
	copy(req[8:20], txID)

	if _, err := conn.WriteToUDP(req, addr); err != nil {
		return "", fmt.Errorf("send binding request to %q: %w", server, err)
	}

	if err := conn.SetReadDeadline(time.Now().Add(timeout)); err != nil {
		return "", fmt.Errorf("set read deadline: %w", err)
	}
	defer conn.SetReadDeadline(time.Time{})

	buf := make([]byte, 512)
	n, _, err := conn.ReadFromUDP(buf)
	if err != nil {
		return "", fmt.Errorf("read binding response from %q: %w", server, err)
	}

	return parseBindingResponse(buf[:n], txID)
}

func parseBindingResponse(resp []byte, wantTxID []byte) (string, error) {
	if len(resp) < 20 {
		return "", fmt.Errorf("response too short: %d bytes", len(resp))
	}

	msgType := binary.BigEndian.Uint16(resp[0:2])
	msgLen := binary.BigEndian.Uint16(resp[2:4])
	cookie := binary.BigEndian.Uint32(resp[4:8])
	txID := resp[8:20]

	if msgType != bindingSuccessResp {
		return "", fmt.Errorf("unexpected message type: 0x%04x", msgType)
	}
	if cookie != magicCookie {
		return "", fmt.Errorf("unexpected magic cookie: 0x%08x", cookie)
	}
	for i := range wantTxID {
		if txID[i] != wantTxID[i] {
			return "", fmt.Errorf("transaction id mismatch")
		}
	}
	if int(20+msgLen) > len(resp) {
		return "", fmt.Errorf("truncated response: declared %d, got %d", msgLen, len(resp)-20)
	}

	attrs := resp[20 : 20+int(msgLen)]

	var mapped, xorMapped string
	for len(attrs) >= 4 {
		attrType := binary.BigEndian.Uint16(attrs[0:2])
		attrLen := int(binary.BigEndian.Uint16(attrs[2:4]))
		if 4+attrLen > len(attrs) {
			break
		}
		value := attrs[4 : 4+attrLen]

		switch attrType {
		case attrXorMappedAddress:
			if addr, err := decodeXorMappedAddress(value); err == nil {
				xorMapped = addr
			}
		case attrMappedAddress:
			if addr, err := decodeMappedAddress(value); err == nil {
				mapped = addr
			}
		}

		// attributes are padded to a 4-byte boundary
		padded := (attrLen + 3) &^ 3
		attrs = attrs[4+padded:]
	}

	if xorMapped != "" {
		return xorMapped, nil
	}
	if mapped != "" {
		return mapped, nil
	}
	return "", fmt.Errorf("no MAPPED-ADDRESS or XOR-MAPPED-ADDRESS attribute in response")
}

func decodeMappedAddress(value []byte) (string, error) {
	if len(value) < 8 || value[1] != familyIPv4 {
		return "", fmt.Errorf("unsupported MAPPED-ADDRESS")
	}
	port := binary.BigEndian.Uint16(value[2:4])
	ip := net.IP(value[4:8])
	return fmt.Sprintf("%s:%d", ip.String(), port), nil
}

func decodeXorMappedAddress(value []byte) (string, error) {
	if len(value) < 8 || value[1] != familyIPv4 {
		return "", fmt.Errorf("unsupported XOR-MAPPED-ADDRESS")
	}
	xport := binary.BigEndian.Uint16(value[2:4])
	port := xport ^ uint16(magicCookie>>16)

	var xip [4]byte
	copy(xip[:], value[4:8])
	var cookie [4]byte
	binary.BigEndian.PutUint32(cookie[:], magicCookie)
	ip := make(net.IP, 4)
	for i := 0; i < 4; i++ {
		ip[i] = xip[i] ^ cookie[i]
	}

	return fmt.Sprintf("%s:%d", ip.String(), port), nil
}
