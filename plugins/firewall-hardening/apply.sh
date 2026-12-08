#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

python3 - "$STATE_FILE" <<'PYEOF'
import json, os, subprocess, sys

st = json.load(open(sys.argv[1], "r", encoding="utf-8"))
inst = st.get("installed", {})
c = inst.get("firewall-hardening", {}).get("config", {})
infra = st.get("infra", {})

tcp_ports = {int(c.get("ssh_port") or 22)}
udp_ports = set()

if c.get("allow_http_https", True):
    tcp_ports.update([80, 443])

for p in (infra.get("https_ports") or []):
    try:
        tcp_ports.add(int(p))
    except Exception:
        pass

# Auto-discover exposed ports from all installed plugins (zero hardcoding)
def add_port(target, val):
    try:
        iv = int(val)
        if 1 <= iv <= 65535:
            target.add(iv)
    except Exception:
        pass

if "subd-panel" in inst:
    add_port(tcp_ports, inst["subd-panel"].get("config", {}).get("https_port"))
if "sing-box" in inst:
    sb = inst["sing-box"].get("config", {})
    add_port(tcp_ports, sb.get("vless_port"))
    add_port(udp_ports, sb.get("hy2_port"))
    add_port(tcp_ports, sb.get("mixed_port"))
    add_port(udp_ports, sb.get("mixed_port"))
    add_port(tcp_ports, sb.get("https_proxy_port"))
if "nps" in inst:
    nc = inst["nps"].get("config", {})
    bp = nc.get("bridge_port", 9502)
    if str(nc.get("bridge_type", "kcp")).lower() == "kcp":
        add_port(udp_ports, bp)
    else:
        add_port(tcp_ports, bp)
if "frp" in inst:
    fc = inst["frp"].get("config", {})
    add_port(tcp_ports, fc.get("bind_port"))
    add_port(udp_ports, fc.get("kcp_bind_port"))
    add_port(udp_ports, fc.get("quic_bind_port"))
if "easytier" in inst:
    ec = inst["easytier"].get("config", {})
    add_port(tcp_ports, ec.get("port"))
    add_port(udp_ports, ec.get("port"))
    add_port(tcp_ports, ec.get("ws_port"))
if "wireguard" in inst:
    add_port(udp_ports, inst["wireguard"].get("config", {}).get("listen_port", 51820))
if "rustdesk" in inst:
    rc = inst["rustdesk"].get("config", {})
    tcp_ports.update([21115, 21116, 21118, 21119])
    add_port(tcp_ports, rc.get("relay_port", 21117))
    udp_ports.add(21116)
if "static-site" in inst:
    for tok in str(inst["static-site"].get("config", {}).get("https_ports") or "").split(","):
        add_port(tcp_ports, tok.strip())

for tok in str(c.get("extra_tcp_ports") or "").replace(";", ",").split(","):
    add_port(tcp_ports, tok.strip())
for tok in str(c.get("extra_udp_ports") or "").replace(";", ",").split(","):
    add_port(udp_ports, tok.strip())

tcp_list = ", ".join(str(p) for p in sorted(tcp_ports))
udp_list = ", ".join(str(p) for p in sorted(udp_ports))

rules = [
    "# Managed declaratively by vps-hub plugin: firewall-hardening",
    "table inet vps_hub_fw {",
    "  chain input {",
    "    type filter hook input priority 0; policy drop;",
    "    iif lo accept",
    "    ct state established,related accept",
    "    ip protocol icmp accept",
    "    ip6 nexthdr icmpv6 accept",
]
if tcp_list:
    rules.append(f"    tcp dport {{ {tcp_list} }} accept")
if udp_list:
    rules.append(f"    udp dport {{ {udp_list} }} accept")
rules += [
    "    counter drop",
    "  }",
    "}",
]

os.makedirs("/etc/nftables.d", exist_ok=True)
nft_path = "/etc/nftables.d/vps-hub.nft"
open(nft_path + ".tmp", "w", encoding="utf-8").write("\n".join(rules) + "\n")
os.replace(nft_path + ".tmp", nft_path)

# Validate and apply atomically
subprocess.check_call(["nft", "-c", "-f", nft_path])
subprocess.run(["nft", "delete", "table", "inet", "vps_hub_fw"], stderr=subprocess.DEVNULL)
subprocess.check_call(["nft", "-f", nft_path])

# Ensure persisted in /etc/nftables.conf
if os.path.isfile("/etc/nftables.conf"):
    txt = open("/etc/nftables.conf", encoding="utf-8").read()
    inc = f'include "{nft_path}"'
    if inc not in txt:
        open("/etc/nftables.conf", "a", encoding="utf-8").write("\n" + inc + "\n")

# Optional SSH password hardening (only if authorized_keys exists to prevent lockout)
if c.get("disable_ssh_password", False):
    has_key = any(os.path.isfile(p) and os.path.getsize(p) > 0 for p in ["/root/.ssh/authorized_keys"])
    if has_key and os.path.isdir("/etc/ssh/sshd_config.d"):
        open("/etc/ssh/sshd_config.d/99-vps-hub-hardening.conf", "w", encoding="utf-8").write(
            "PasswordAuthentication no\nKbdInteractiveAuthentication no\n"
        )
        subprocess.run(["systemctl", "reload", "sshd"], stderr=subprocess.DEVNULL)
        subprocess.run(["systemctl", "reload", "ssh"], stderr=subprocess.DEVNULL)

print(f"nftables applied: TCP=[{tcp_list}] UDP=[{udp_list}]")
PYEOF
