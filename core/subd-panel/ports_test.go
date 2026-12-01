package main

import "testing"

func TestListeningPortFamiliesAndScopes(t *testing.T) {
	v4 := parseListeningPorts("tcp LISTEN 0 4096 127.0.0.1:9402 0.0.0.0:* users:((\"nps\",pid=12,fd=3))\nudp UNCONN 0 0 0.0.0.0:9502 0.0.0.0:* users:((\"nps\",pid=12,fd=8))\ntcp LISTEN 0 128 0.0.0.0:22 0.0.0.0:* users:((\"sshd\",pid=1,fd=3))", "IPv4")
	if len(v4) != 3 || v4[0].Port != 22 || v4[0].Scope != "IPv4 公网监听" || v4[1].Scope != "仅本机" || v4[2].Protocol != "UDP" || v4[2].Process != "nps" {
		t.Fatalf("incorrect IPv4 records: %+v", v4)
	}
	v6 := parseListeningPorts("tcp LISTEN 0 4096 [::]:9504 [::]:* users:((\"sing-box\",pid=3,fd=4))\nudp UNCONN 0 0 [2406:ef80:1:5527::155]:9505 [::]:*", "IPv6")
	if len(v6) != 2 || v6[0].Family != "IPv6" || v6[0].Port != 9504 || v6[0].Address != "::" || v6[1].Process != "未提供进程名" {
		t.Fatalf("incorrect IPv6 records: %+v", v6)
	}
	if len(parseListeningPorts("invalid output\ntcp LISTEN 0 0 invalid:nope x", "IPv4")) != 0 {
		t.Fatal("invalid rows became listeners")
	}
	duplicate := "udp UNCONN 0 0 [2406:ef80:1:5527::155]:9505 [::]:*\n"
	if len(parseListeningPorts(duplicate+duplicate, "IPv6")) != 1 {
		t.Fatal("shared coturn listeners should appear once per binding")
	}
	rows := parseListeningPorts("tcp LISTEN 0 4096 *:9504 *:* users:((\"sing-box\",pid=3,fd=4)) v6only:0\nudp UNCONN 0 0 [::]:5355 [::]:* v6only:1\nudp UNCONN 0 0 [2406:ef80:1:5527::155]:9505 [::]:* v6only:1", "IPv6")
	if rows[1].Family != "IPv4 / IPv6" || rows[0].Family != "IPv6" || rows[2].Service != "未提供进程名" {
		t.Fatalf("address family or service incorrect: %+v", rows)
	}
}

func TestSingBoxProxyPortLabels(t *testing.T) {
	if got := portService(9504, "sing-box"); got != "SOCKS5 / HTTP" {
		t.Fatalf("9504 label = %q", got)
	}
	if got := portService(9507, "sing-box"); got != "HTTPS HTTP / CONNECT" {
		t.Fatalf("9507 label = %q", got)
	}
}
