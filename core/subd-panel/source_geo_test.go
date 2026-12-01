package main

import (
	"strings"
	"testing"
	"time"
)

func TestSourceIdentityAndGeographyAreSeparate(t *testing.T) {
	geo := sourceGeo{Status: "ok", Country: "Example", Region: "Region", City: "City", ASN: "AS123", ISP: "ISP", Provider: "ipwho.is", Updated: time.Now().Format(time.RFC3339)}
	out := agentTableHTML([]ipRow{{IP: "198.51.100.123", Conns: 4, Geo: geo, Inbounds: map[string]int{"SOCKS5": 4}}})
	if !strings.Contains(out, "198.51.100.123") || strings.Contains(out, "198.51.100.x") || !strings.Contains(out, "City") || !strings.Contains(out, "AS123") || !strings.Contains(out, "SOCKS5") {
		t.Fatal("missing full source or attribution")
	}
	if strings.Contains(sourceGeoHTML("192.168.1.5", geo), "City") {
		t.Fatal("private address acquired public geolocation")
	}
	if !strings.Contains(sourceGeoHTML("198.51.100.7", sourceGeo{}), "尚未查询") {
		t.Fatal("unknown source should remain unknown")
	}
	geo.City = "<script>"
	if strings.Contains(sourceGeoHTML("198.51.100.7", geo), "<script>") {
		t.Fatal("geo HTML injection")
	}
	if sourceAddressFamily("2001:db8::123") != "IPv6" || sourceAddressFamily("198.51.100.7") != "IPv4" {
		t.Fatal("incorrect source family")
	}
}
func TestTargetTableLinksObservedSourcesWithoutMixingLocations(t *testing.T) {
	st := agentStats{Hosts: map[string]agentBucket{"example.invalid": {N: 8, Up: 4, Down: 20}}, IPs: map[string]agentRec{"198.51.100.7": {Hosts: map[string]int{"example.invalid": 3}}}}
	out := agentDestinationTableHTML(st)
	if !strings.Contains(out, "example.invalid") || !strings.Contains(out, "198.51.100.7") {
		t.Fatal("target source relation missing")
	}
	if strings.Contains(out, "归属") || strings.Contains(out, "City") {
		t.Fatal("destination should not inherit source geolocation")
	}
}
