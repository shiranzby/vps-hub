#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

mkdir -p /opt/vps-hub-probe /var/lib/vps-hub-probe

cat > /opt/vps-hub-probe/probe.py <<'PYEOF'
#!/usr/bin/env python3
import json, os, re, subprocess, sys, time

STATE = sys.argv[1] if len(sys.argv) > 1 else "/etc/vps-hub/vps.json"
OUT = "/var/lib/vps-hub-probe/latest.json"

def ping_target(target):
    try:
        out = subprocess.check_output(
            ["ping", "-c", "3", "-W", "2", target],
            stderr=subprocess.STDOUT, text=True, timeout=10,
        )
        loss_m = re.search(r"(\d+(?:\.\d+)?)%\s+packet loss", out)
        rtt_m = re.search(r"min/avg/max(?:/\w+)?\s*=\s*[\d.]+/([\d.]+)/", out)
        return {
            "target": target,
            "avg_ms": float(rtt_m.group(1)) if rtt_m else None,
            "loss_pct": float(loss_m.group(1)) if loss_m else 100.0,
        }
    except Exception:
        return {"target": target, "avg_ms": None, "loss_pct": 100.0}

def main():
    st = json.load(open(STATE, encoding="utf-8"))
    cfg = st.get("installed", {}).get("speed-latency", {}).get("config", {})
    targets = cfg.get("targets") or ["223.5.5.5", "119.29.29.29", "1.1.1.1"]
    results = [ping_target(t) for t in targets]
    snap = {"updated_at": int(time.time()), "results": results}
    os.makedirs(os.path.dirname(OUT), exist_ok=True)
    with open(OUT + ".tmp", "w", encoding="utf-8") as f:
        json.dump(snap, f, indent=2, ensure_ascii=False); f.write("\n")
    os.replace(OUT + ".tmp", OUT)
    print(json.dumps(snap, ensure_ascii=False))

if __name__ == "__main__":
    main()
PYEOF
chmod 755 /opt/vps-hub-probe/probe.py

cat > /etc/systemd/system/vps-hub-probe.service <<EOF
[Unit]
Description=vps-hub latency probe oneshot
After=network-online.target

[Service]
Type=oneshot
ExecStart=/usr/bin/python3 /opt/vps-hub-probe/probe.py ${STATE_FILE}
EOF

hub_log "speed-latency 采集脚本安装完成"
