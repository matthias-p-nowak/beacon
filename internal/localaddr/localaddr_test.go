package localaddr

import (
	"strings"
	"testing"
)

func TestDiscoverReturnsPortedNonLoopbackAddresses(t *testing.T) {
	addrs, err := Discover(4242)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range addrs {
		if strings.HasPrefix(a, "127.") {
			t.Fatalf("Discover should not return loopback addresses, got %q", a)
		}
		if !strings.HasSuffix(a, ":4242") {
			t.Fatalf("Discover should pair every address with the given port, got %q", a)
		}
	}
}
