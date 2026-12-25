package server

import (
	"net/netip"
	"testing"

	"github.com/apimgr/citylist/src/config"
)

func TestParseConfiguredIPEntries(t *testing.T) {
	prefixes := parseConfiguredIPEntries([]config.AllowlistEntry{
		{CIDR: "192.0.2.7"},
		{CIDR: "2001:db8::/32"},
		{CIDR: "invalid"},
	})
	if len(prefixes) != 2 {
		t.Fatalf("parsed %d prefixes; want 2", len(prefixes))
	}
	for _, value := range []string{"192.0.2.7", "2001:db8::7"} {
		address := netip.MustParseAddr(value)
		if !containsClientAddress(prefixes, address) {
			t.Errorf("configured entries do not contain %s", value)
		}
	}
	if containsClientAddress(prefixes, netip.MustParseAddr("192.0.2.8")) {
		t.Fatal("single-address entry matched a neighboring address")
	}
}
