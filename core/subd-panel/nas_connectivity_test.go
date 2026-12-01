package main

import "testing"

func TestNASDoesNotConfuseApplication404WithTunnelError(t *testing.T) {
	if classifyNASConnection(404, `<title>nps error</title>404 not found,power by nps`).State != "bad" {
		t.Fatal("tunnel error not recognized")
	}
	if classifyNASConnection(404, `<title>My files</title>Document not found`).State == "bad" {
		t.Fatal("application404 falsely called tunnel offline")
	}
	if classifyNASConnection(302, "").State != "ok" {
		t.Fatal("application login redirect should count as an HTTP response")
	}
	if classifyNASConnection(200, "").State == "ok" {
		t.Fatal("NPS empty HTTP200 without a host rule is not a working NAS application")
	}
}

func TestMigratedNPSIndexProbesManagementBackend(t *testing.T) {
	if nasConnectionTarget("nps.example.com") != "http://127.0.0.1:9402/" {
		t.Fatal("NPS management alias must not be probed as a NAS tunnel")
	}
	if nasConnectionTarget("openlist.example.com") != "http://127.0.0.1:9403/" {
		t.Fatal("NAS service must be probed through its tunnel")
	}
}
