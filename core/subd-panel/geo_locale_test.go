package main

import (
	"strings"
	"testing"
	"time"
)

func TestSourceGeographyChineseLabelsPreserveOriginal(t *testing.T) {
	geo := sourceGeo{Status: "ok", Country: "China", Region: "Jiangxi Sheng", City: "Nanchang", ISP: "China Mobile Communications Corporation", ASN: "AS56045", Provider: "ipwho.is", Updated: time.Now().Format(time.RFC3339)}
	if place := geoPlaceZH(geo); place != "中国 · 江西省 · 南昌" {
		t.Fatalf("incorrect Chinese place: %s", place)
	}
	if network := sourceNetwork("198.51.100.7", geo); network != "中国移动 · AS56045" {
		t.Fatalf("incorrect operator: %s", network)
	}
	out := sourceGeoHTML("198.51.100.7", geo)
	for _, text := range []string{"中国 · 江西省 · 南昌", "地区原文：China · Jiangxi Sheng · Nanchang", "运营商原文：China Mobile Communications Corporation"} {
		if !strings.Contains(out, text) {
			t.Fatalf("missing localized value or original: %s", text)
		}
	}
	geo.ISP = "China Telecom"
	geo.ASN = "AS140485"
	if sourceNetwork("198.51.100.7", geo) != "中国电信 · AS140485" {
		t.Fatal("Telecom/ASN label changed incorrectly")
	}
}

func TestSourceGeographyDoesNotInventUnknownLabels(t *testing.T) {
	geo := sourceGeo{Country: "Unlisted country", Region: "Unlisted region", City: "Unlisted city", ISP: "Unknown Operator", ASN: "AS56045"}
	if geoPlaceZH(geo) != "Unlisted country · Unlisted region · Unlisted city" || sourceNetwork("198.51.100.7", geo) != "Unknown Operator · AS56045" {
		t.Fatal("unknown labels were guessed from ASN")
	}
	geo.ISP = "No.31,Jin-rong Street"
	network := sourceNetwork("198.51.100.7", geo)
	if strings.Contains(network, "电信") || strings.Contains(network, "联通") || strings.Contains(network, "移动") {
		t.Fatal("address was invented as an operator")
	}
	geo.Country = "Hong Kong"
	geo.Region = "Hong Kong"
	geo.City = "Hong Kong"
	if geoPlaceZH(geo) != "中国香港" {
		t.Fatal("duplicate localized place labels")
	}
	geo.Country = "China"
	geo.Region = "Beijing"
	geo.City = "Beijing"
	if geoPlaceZH(geo) != "中国 · 北京市" {
		t.Fatal("same original province/city should not be duplicated after translation")
	}
	if geoLabelZH("  CHINA   MOBILE Communications Corporation  ", geoNetworkZH) != "中国移动" {
		t.Fatal("provider case/spacing variants not recognized")
	}
}
