#!/usr/bin/env python3
"""
vps-hub infrastructure declarative sync engine:
  - Multi-account Cloudflare DNS sync (zero hardcoded domains/zones)
  - Let's Encrypt DNS-01 certificate coverage check & issuance
  - Declarative Nginx reverse proxy generation with nginx -t rollback safety
Reads /etc/vps-hub/vps.json as the single source of truth.
"""
import glob
import json
import os
import re
import shutil
import subprocess
import sys
import urllib.parse
import urllib.request


def load_state(path):
    with open(path, "r", encoding="utf-8") as f:
        return json.load(f)


def parse_cf_ini(path):
    acc = {"path": path, "token": "", "email": "", "key": ""}
    if not path or not os.path.isfile(path):
        return None
    with open(path, "r", encoding="utf-8") as f:
        for line in f:
            line = line.strip()
            if not line or line.startswith(("#", ";")) or "=" not in line:
                continue
            k, v = [x.strip() for x in line.split("=", 1)]
            v = v.strip("\"'")
            kl = k.lower()
            if kl == "dns_cloudflare_api_token":
                acc["token"] = v
            elif kl == "dns_cloudflare_email":
                acc["email"] = v
            elif kl == "dns_cloudflare_api_key":
                acc["key"] = v
    if acc["token"] or (acc["email"] and acc["key"]):
        return acc
    return None


def discover_cf_accounts(secrets_dir):
    accounts = []
    seen = set()
    if secrets_dir and os.path.isdir(secrets_dir):
        for p in sorted(glob.glob(os.path.join(secrets_dir, "cloudflare*.ini"))):
            acc = parse_cf_ini(p)
            if acc:
                sig = (acc["token"], acc["email"], acc["key"])
                if sig not in seen:
                    seen.add(sig)
                    accounts.append(acc)
    return accounts


def cf_request(acc, method, path, payload=None):
    url = "https://api.cloudflare.com/client/v4" + path
    headers = {"Accept": "application/json", "User-Agent": "vps-hub-infra/1.0"}
    if acc["token"]:
        headers["Authorization"] = "Bearer " + acc["token"]
    else:
        headers["X-Auth-Email"] = acc["email"]
        headers["X-Auth-Key"] = acc["key"]
    data = None
    if payload is not None:
        headers["Content-Type"] = "application/json"
        data = json.dumps(payload).encode("utf-8")
    req = urllib.request.Request(url, data=data, headers=headers, method=method)
    with urllib.request.urlopen(req, timeout=20) as resp:
        body = json.loads(resp.read().decode("utf-8"))
    if not body.get("success"):
        errs = body.get("errors") or []
        raise RuntimeError(errs[0].get("message") if errs else f"Cloudflare API error on {path}")
    return body.get("result")


def discover_zones(accounts):
    zones = {}
    for acc in accounts:
        for page in range(1, 10):
            batch = cf_request(acc, "GET", f"/zones?status=active&per_page=50&page={page}") or []
            for z in batch:
                name = z.get("name", "").lower().rstrip(".")
                if name and name not in zones:
                    zones[name] = {"id": z["id"], "name": name, "account": acc}
            if len(batch) < 50:
                break
    return zones


def match_zone(zones, host):
    h = host.lower().rstrip(".")
    if h.startswith("*."):
        h = h[2:]
    best = None
    for zname, z in zones.items():
        if h == zname or h.endswith("." + zname):
            if best is None or len(zname) > len(best["name"]):
                best = z
    return best


def ensure_cf_record(zone, name, rtype, content, proxied=False):
    q = urllib.parse.urlencode({"type": rtype, "name": name, "per_page": 50})
    recs = cf_request(zone["account"], "GET", f"/zones/{zone['id']}/dns_records?{q}") or []
    payload = {"type": rtype, "name": name, "content": content, "ttl": 1, "proxied": bool(proxied)}
    if recs:
        r = recs[0]
        if r.get("content") == content and bool(r.get("proxied")) == bool(proxied):
            return "unchanged"
        cf_request(zone["account"], "PUT", f"/zones/{zone['id']}/dns_records/{r['id']}", payload)
        return "updated"
    cf_request(zone["account"], "POST", f"/zones/{zone['id']}/dns_records", payload)
    return "created"


def sync_dns(state):
    host = state.get("host", {})
    infra = state.get("infra", {})
    dns_cfg = infra.get("dns_sync", {})
    domains = infra.get("domains", [])
    if not domains:
        return {"status": "skipped", "reason": "infra.domains 为空"}
    ipv4 = (host.get("ipv4") or "").strip()
    ipv6 = (host.get("ipv6") or "").strip()
    if not ipv4:
        raise RuntimeError("host.ipv4 未配置，无法同步 DNS")

    secrets_dir = host.get("secrets_dir") or "/root/.secrets"
    accounts = discover_cf_accounts(secrets_dir)
    # Include any explicit per-domain cf_ini paths
    for d in domains:
        acc = parse_cf_ini(d.get("cf_ini", ""))
        if acc and all((acc["token"], acc["email"], acc["key"]) != (a["token"], a["email"], a["key"]) for a in accounts):
            accounts.append(acc)
    if not accounts:
        raise RuntimeError(f"未在 {secrets_dir} 找到 cloudflare*.ini 凭据文件")

    zones = discover_zones(accounts)
    proxied = bool(dns_cfg.get("proxied", False))
    sync_v6 = bool(dns_cfg.get("sync_ipv6", False)) and bool(ipv6)

    records_to_sync = []
    for d in domains:
        dom = (d.get("domain") or "").strip().lower().rstrip(".")
        if not dom:
            continue
        records_to_sync.append(dom)
        if d.get("wildcard", True):
            records_to_sync.append("*." + dom)
        for rt in d.get("routes", []):
            rh = (rt.get("host") or "").strip().lower().rstrip(".")
            if rh and rh not in records_to_sync:
                # Skip explicit sub if already covered by wildcard of same parent
                if d.get("wildcard", True) and rh.endswith("." + dom) and rh.count(".") == dom.count(".") + 1:
                    continue
                records_to_sync.append(rh)

    report = []
    for name in dict.fromkeys(records_to_sync):
        z = match_zone(zones, name)
        if not z:
            report.append({"name": name, "status": "skipped_no_cf_zone"})
            continue
        st4 = ensure_cf_record(z, name, "A", ipv4, proxied=proxied)
        item = {"name": name, "zone": z["name"], "A": st4}
        if sync_v6:
            item["AAAA"] = ensure_cf_record(z, name, "AAAA", ipv6, proxied=proxied)
        report.append(item)
    return {"status": "ok", "records": report}


def cert_sans(cert_file):
    if not os.path.isfile(cert_file):
        return set()
    try:
        out = subprocess.check_output(
            ["openssl", "x509", "-in", cert_file, "-noout", "-ext", "subjectAltName"],
            stderr=subprocess.DEVNULL, text=True,
        )
    except Exception:
        return set()
    return {m.group(1).lower() for m in re.finditer(r"DNS:([^,\s]+)", out)}


def sync_certs(state):
    host = state.get("host", {})
    infra = state.get("infra", {})
    domains = infra.get("domains", [])
    certs_dir = host.get("certs_dir") or "/etc/letsencrypt/live"
    secrets_dir = host.get("secrets_dir") or "/root/.secrets"
    if not domains:
        return {"status": "skipped", "reason": "infra.domains 为空"}

    accounts = discover_cf_accounts(secrets_dir)
    zones = discover_zones(accounts) if accounts else {}
    report = []
    for d in domains:
        dom = (d.get("domain") or "").strip().lower().rstrip(".")
        if not dom:
            continue
        cert_name = (d.get("cert_name") or dom.replace(".", "-")).strip()
        need = {dom}
        if d.get("wildcard", True):
            need.add("*." + dom)
        cert_file = os.path.join(certs_dir, cert_name, "fullchain.pem")
        have = cert_sans(cert_file)
        if need.issubset(have):
            report.append({"domain": dom, "cert_name": cert_name, "status": "valid", "sans": sorted(have)})
            continue

        ini = d.get("cf_ini") or ""
        if not ini or not os.path.isfile(ini):
            z = match_zone(zones, dom)
            if z:
                ini = z["account"]["path"]
        if not ini or not os.path.isfile(ini):
            raise RuntimeError(f"域名 {dom} 缺少证书，且未找到 Cloudflare 凭据文件 (cf_ini)")

        if shutil.which("certbot") is None:
            subprocess.check_call(["apt-get", "update", "-qq"])
            subprocess.check_call(["apt-get", "install", "-y", "-qq", "certbot", "python3-certbot-dns-cloudflare"])

        cmd = [
            "certbot", "certonly", "--dns-cloudflare",
            "--dns-cloudflare-credentials", ini,
            "--cert-name", cert_name,
            "--non-interactive", "--agree-tos", "--register-unsafely-without-email",
            "--reuse-key", "--key-type", "ecdsa",
        ]
        for n in sorted(need):
            cmd += ["-d", n]
        subprocess.check_call(cmd)
        report.append({"domain": dom, "cert_name": cert_name, "status": "issued", "sans": sorted(need)})
    return {"status": "ok", "certs": report}


def render_nginx_conf(state):
    host = state.get("host", {})
    infra = state.get("infra", {})
    certs_dir = host.get("certs_dir") or "/etc/letsencrypt/live"
    domains = infra.get("domains", [])

    lines = [
        "# Managed declaratively by vps-hub (vpsctl infra nginx)",
        "# Edit /etc/vps-hub/vps.json -> infra.domains, then run: vpsctl infra nginx",
        "",
        "map $http_upgrade $vpshub_conn_upgrade {",
        "    default upgrade;",
        "    '' close;",
        "}",
        "",
    ]

    if infra.get("nginx_reject_unknown_host", True):
        lines += [
            "# Anti-scan default drop (zero-byte response for direct-IP or unknown Host probes)",
            "server {",
            "    listen 80 default_server;",
            "    listen [::]:80 default_server;",
            "    server_name _;",
            "    return 444;",
            "}",
            "server {",
            "    listen 443 ssl default_server;",
            "    listen [::]:443 ssl default_server;",
            "    server_name _;",
            "    ssl_reject_handshake on;",
            "}",
            "",
        ]

    for d in domains:
        dom = (d.get("domain") or "").strip().lower().rstrip(".")
        if not dom:
            continue
        cert_name = (d.get("cert_name") or dom.replace(".", "-")).strip()
        cert_full = f"{certs_dir}/{cert_name}/fullchain.pem"
        cert_key = f"{certs_dir}/{cert_name}/privkey.pem"
        http_names = [dom, f"*.{dom}"] if d.get("wildcard", True) else [dom]
        lines += [
            "server {",
            "    listen 80;",
            "    listen [::]:80;",
            f"    server_name {' '.join(http_names)};",
            "    location ^~ /.well-known/acme-challenge/ {",
            "        root /var/www/letsencrypt;",
            "        default_type text/plain;",
            "        try_files $uri =404;",
            "    }",
            "    location / { return 301 https://$host$request_uri; }",
            "}",
            "",
        ]
        https_ports = [int(p) for p in (infra.get("https_ports") or [443]) if 1 <= int(p) <= 65535] or [443]
        for rt in d.get("routes", []):
            rhost = (rt.get("host") or "").strip().lower()
            upstream = (rt.get("upstream") or "").strip()
            static_root = (rt.get("root") or "").strip()
            if not rhost or (not upstream and not static_root):
                continue
            rt_ports = [int(p) for p in (rt.get("https_ports") or https_ports) if 1 <= int(p) <= 65535] or https_ports
            lines += ["server {"]
            for hp in rt_ports:
                lines += [
                    f"    listen {hp} ssl http2;",
                    f"    listen [::]:{hp} ssl http2;",
                ]
            lines += [
                f"    server_name {rhost};",
                f"    ssl_certificate {cert_full};",
                f"    ssl_certificate_key {cert_key};",
                "    ssl_session_timeout 1d;",
                "    ssl_protocols TLSv1.2 TLSv1.3;",
            ]
            if static_root:
                lines += [
                    f"    root {static_root};",
                    "    index index.html;",
                    "    location / { try_files $uri $uri/ =404; }",
                    "}",
                    "",
                ]
                continue
            if not upstream.startswith(("http://", "https://")):
                upstream = "http://" + upstream
            ws = rt.get("websocket", True)
            lines += [
                "    location / {",
                f"        proxy_pass {upstream};",
                "        proxy_http_version 1.1;",
                "        proxy_set_header Host $host;",
                "        proxy_set_header X-Real-IP $remote_addr;",
                "        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;",
                "        proxy_set_header X-Forwarded-Proto https;",
                "        proxy_redirect http://$host/ $scheme://$http_host/;",
                "        proxy_redirect https://$host/ $scheme://$http_host/;",
            ]
            if ws:
                lines += [
                    "        proxy_set_header Upgrade $http_upgrade;",
                    "        proxy_set_header Connection $vpshub_conn_upgrade;",
                ]
            lines += [
                "        proxy_read_timeout 3600s;",
                "        proxy_send_timeout 3600s;",
                "        proxy_buffering off;",
                "        client_max_body_size 0;",
                "    }",
                "}",
                "",
            ]
    return "\n".join(lines)


def sync_nginx(state):
    infra = state.get("infra", {})
    if not infra.get("domains"):
        return {"status": "skipped", "reason": "infra.domains 为空"}
    avail = "/etc/nginx/sites-available/vps-hub-managed.conf"
    enabled = os.path.join(state.get("host", {}).get("nginx_sites_dir") or "/etc/nginx/sites-enabled", "vps-hub-managed.conf")
    content = render_nginx_conf(state)
    os.makedirs(os.path.dirname(avail), exist_ok=True)
    os.makedirs(os.path.dirname(enabled), exist_ok=True)

    prev = open(avail, "r", encoding="utf-8").read() if os.path.exists(avail) else None
    with open(avail + ".tmp", "w", encoding="utf-8") as f:
        f.write(content)
    os.replace(avail + ".tmp", avail)
    if not os.path.lexists(enabled):
        os.symlink(avail, enabled)

    if shutil.which("nginx") is None:
        return {"status": "rendered_only", "path": avail, "note": "nginx 未安装，已仅生成配置"}

    test = subprocess.run(["nginx", "-t"], capture_output=True, text=True)
    if test.returncode != 0:
        if prev is not None:
            with open(avail, "w", encoding="utf-8") as f:
                f.write(prev)
        else:
            os.remove(avail)
            if os.path.islink(enabled):
                os.remove(enabled)
        raise RuntimeError("nginx -t 校验失败，已自动回滚：" + (test.stderr or test.stdout).strip())

    subprocess.check_call(["systemctl", "reload", "nginx"])
    return {"status": "reloaded", "path": avail}


def check_infra(state):
    host = state.get("host", {})
    infra = state.get("infra", {})
    certs_dir = host.get("certs_dir") or "/etc/letsencrypt/live"
    secrets_dir = host.get("secrets_dir") or "/root/.secrets"
    accounts = discover_cf_accounts(secrets_dir)
    cert_items = []
    if os.path.isdir(certs_dir):
        for name in sorted(os.listdir(certs_dir)):
            fp = os.path.join(certs_dir, name, "fullchain.pem")
            if os.path.isfile(fp):
                cert_items.append({"cert_name": name, "sans": sorted(cert_sans(fp))})
    return {
        "cf_credentials": [os.path.basename(a["path"]) for a in accounts],
        "live_certs": cert_items,
        "declared_domains": infra.get("domains", []),
        "extra_backup_paths": infra.get("extra_backup_paths", []),
    }


def main():
    if len(sys.argv) < 3:
        sys.stderr.write("Usage: infra.py <check|dns|cert|nginx|sync|render-nginx> <state.json>\n")
        sys.exit(1)
    op, state_path = sys.argv[1], sys.argv[2]
    state = load_state(state_path)
    if op == "render-nginx":
        print(render_nginx_conf(state))
        return
    if op == "check":
        res = check_infra(state)
    elif op == "dns":
        res = sync_dns(state)
    elif op == "cert":
        res = sync_certs(state)
    elif op == "nginx":
        res = sync_nginx(state)
    elif op == "sync":
        res = {
            "dns": sync_dns(state),
            "cert": sync_certs(state),
            "nginx": sync_nginx(state),
        }
    else:
        raise SystemExit(f"unknown op: {op}")
    print(json.dumps(res, indent=2, ensure_ascii=False))


if __name__ == "__main__":
    main()
