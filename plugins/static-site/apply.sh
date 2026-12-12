#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

python3 - "$STATE_FILE" <<'PYEOF'
import glob, html, json, os, re, shutil, subprocess, sys

st = json.load(open(sys.argv[1], "r", encoding="utf-8"))
h = st.get("host", {})
c = st.get("installed", {}).get("static-site", {}).get("config", {})

domain = str(c.get("domain") or h.get("domain") or "").strip().lower().rstrip(".")
if not domain:
    raise SystemExit("static-site.domain 不能为空")

include_www = bool(c.get("include_www", True))
title = str(c.get("site_title") or "晴川随笔录").strip()
subtitle = str(c.get("subtitle") or "四季物候 · 读书札记").strip()
icp = str(c.get("icp_number") or "").strip()
mps = str(c.get("mps_number") or "").strip()
web_root = str(c.get("web_root") or "/var/www/vps-hub-static").strip()
cert_name = str(c.get("cert_name") or "").strip()
certs_dir = str(h.get("certs_dir") or "/etc/letsencrypt/live").strip()

ports = []
for tok in str(c.get("https_ports") or "443").replace(";", ",").split(","):
    tok = tok.strip()
    if tok.isdigit() and 1 <= int(tok) <= 65535 and int(tok) not in ports:
        ports.append(int(tok))
if not ports:
    ports = [443]

os.makedirs(web_root, exist_ok=True)

css = """
:root{--bg:#faf8f5;--card:#fff;--ink:#2b2927;--muted:#6e6a64;--line:#e9e4dc;--accent:#3f6256}
*{box-sizing:border-box;margin:0;padding:0}
body{background:var(--bg);color:var(--ink);font-family:system-ui,-apple-system,"PingFang SC","Microsoft YaHei",sans-serif;line-height:1.85;min-height:100vh;display:flex;flex-direction:column}
a{color:inherit;text-decoration:none}
.wrap{max-width:740px;width:100%;margin:0 auto;padding:0 24px}
header{border-bottom:1px solid var(--line);padding:18px 0;background:rgba(250,248,245,.94)}
.brand{display:flex;align-items:baseline;gap:12px}
.brand h1{font-size:1.15rem;letter-spacing:.08em}
.brand span{font-size:.82rem;color:var(--muted)}
main{flex:1;padding:44px 0 56px}
.hero{padding-bottom:28px;margin-bottom:28px;border-bottom:1px dashed var(--line)}
.hero h2{font-size:1.55rem;margin-bottom:10px;line-height:1.4}
.hero p{color:var(--muted);font-size:.96rem}
.card{background:var(--card);border:1px solid var(--line);border-radius:10px;padding:22px 24px;margin-bottom:16px}
.card h3{font-size:1.12rem;margin-bottom:6px;color:var(--accent)}
.card p{font-size:.94rem;color:var(--muted)}
footer{border-top:1px solid var(--line);padding:26px 0 32px;text-align:center;font-size:.84rem;color:var(--muted)}
.beian{margin-top:6px;display:flex;justify-content:center;gap:16px;flex-wrap:wrap}
.beian a:hover{color:var(--accent);text-decoration:underline}
""".strip()

beian_parts = []
if icp:
    beian_parts.append(f'<a href="https://beian.miit.gov.cn/" target="_blank" rel="noopener noreferrer">{html.escape(icp)}</a>')
if mps:
    beian_parts.append(f'<a href="https://beian.mps.gov.cn/" target="_blank" rel="noopener noreferrer">{html.escape(mps)}</a>')
beian_html = ('<div class="beian">' + "".join(beian_parts) + '</div>') if beian_parts else ""

index_html = f"""<!DOCTYPE html>
<html lang="zh-CN">
<head>
  <meta charset="UTF-8">
  <meta name="viewport" content="width=device-width,initial-scale=1.0">
  <title>{html.escape(title)} — {html.escape(subtitle)}</title>
  <link rel="icon" type="image/svg+xml" href="/favicon.svg">
  <link rel="stylesheet" href="/style.css">
</head>
<body>
  <header><div class="wrap brand"><h1>{html.escape(title)}</h1><span>{html.escape(subtitle)}</span></div></header>
  <main><div class="wrap">
    <section class="hero">
      <h2>于寻常烟火里，记下慢下来的片刻</h2>
      <p>纯静态个人阅读与生活随笔记录空间，无用户注册、无评论交互、非经营性展示。</p>
    </section>
    <article class="card">
      <h3>冬日围炉记：一盏热茶里的慢时光</h3>
      <p>初冬的傍晚来得格外早，屋内一壶老白茶刚好煮出浅琥珀色，水汽氤氲之间，整日的疲惫也跟着舒展开来。</p>
    </article>
    <article class="card">
      <h3>重读《瓦尔登湖》：在喧嚣里留一扇安静的窗</h3>
      <p>所谓简朴生活，并非刻意逃离人群，而是弄清楚哪些事物真正值得托付注意力，留出每日半小时安静阅读。</p>
    </article>
    <article class="card">
      <h3>晚秋散步手记：风过银杏与落日余晖</h3>
      <p>沿老城区的林荫道慢走，金黄的银杏叶铺在青石砖上，每一次四季交替都带着克制而温柔的仪式感。</p>
    </article>
  </div></main>
  <footer><div class="wrap">
    <div>© 2026 {html.escape(title)} · 个人纯静态学习与随笔记录</div>
    {beian_html}
  </div></footer>
</body>
</html>
"""

glyph = html.escape(title[:1] or "录")
favicon_svg = f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect width="64" height="64" rx="14" fill="#3f6256"/><text x="50%" y="54%" dominant-baseline="middle" text-anchor="middle" fill="#faf8f5" font-size="34" font-family="serif">{glyph}</text></svg>\n'

open(os.path.join(web_root, "style.css"), "w", encoding="utf-8").write(css + "\n")
open(os.path.join(web_root, "index.html"), "w", encoding="utf-8").write(index_html)
open(os.path.join(web_root, "favicon.svg"), "w", encoding="utf-8").write(favicon_svg)
open(os.path.join(web_root, "robots.txt"), "w", encoding="utf-8").write("User-agent: *\nAllow: /\n")

# Auto-discover matching certificate by SAN if cert_name omitted
cert_full, cert_key = "", ""
if cert_name and os.path.isfile(os.path.join(certs_dir, cert_name, "fullchain.pem")):
    cert_full = os.path.join(certs_dir, cert_name, "fullchain.pem")
    cert_key = os.path.join(certs_dir, cert_name, "privkey.pem")
elif os.path.isdir(certs_dir):
    for fp in sorted(glob.glob(os.path.join(certs_dir, "*", "fullchain.pem"))):
        try:
            out = subprocess.check_output(["openssl", "x509", "-in", fp, "-noout", "-ext", "subjectAltName"], stderr=subprocess.DEVNULL, text=True)
            sans = {m.group(1).lower() for m in re.finditer(r"DNS:([^,\s]+)", out)}
            if domain in sans:
                cert_full = fp
                cert_key = os.path.join(os.path.dirname(fp), "privkey.pem")
                break
        except Exception:
            pass

names = [domain] + ([f"www.{domain}"] if include_www and not domain.startswith("www.") else [])
sname = " ".join(names)

lines = [
    "# Managed by vps-hub plugin: static-site",
    "server {",
    "    listen 80;",
    "    listen [::]:80;",
    f"    server_name {sname};",
    "    location ^~ /.well-known/acme-challenge/ { root /var/www/letsencrypt; default_type text/plain; try_files $uri =404; }",
]
if cert_full and os.path.isfile(cert_key):
    lines += ["    location / { return 301 https://$host$request_uri; }", "}", "", "server {"]
    for p in ports:
        lines += [f"    listen {p} ssl http2;", f"    listen [::]:{p} ssl http2;"]
    lines += [
        f"    server_name {sname};",
        f"    ssl_certificate {cert_full};",
        f"    ssl_certificate_key {cert_key};",
        "    ssl_session_timeout 1d;",
        "    ssl_protocols TLSv1.2 TLSv1.3;",
        f"    root {web_root};",
        "    index index.html;",
        "    location / { try_files $uri $uri/ =404; }",
        "}",
    ]
else:
    lines += [f"    root {web_root};", "    index index.html;", "    location / { try_files $uri $uri/ =404; }", "}"]

avail = "/etc/nginx/sites-available/vps-hub-static.conf"
enabled = os.path.join(h.get("nginx_sites_dir") or "/etc/nginx/sites-enabled", "vps-hub-static.conf")
os.makedirs(os.path.dirname(avail), exist_ok=True)
os.makedirs(os.path.dirname(enabled), exist_ok=True)
prev = open(avail, "r", encoding="utf-8").read() if os.path.exists(avail) else None
open(avail + ".tmp", "w", encoding="utf-8").write("\n".join(lines) + "\n")
os.replace(avail + ".tmp", avail)
if not os.path.lexists(enabled):
    os.symlink(avail, enabled)

if shutil.which("nginx"):
    t = subprocess.run(["nginx", "-t"], capture_output=True, text=True)
    if t.returncode != 0:
        if prev is not None:
            open(avail, "w", encoding="utf-8").write(prev)
        else:
            os.remove(avail)
            if os.path.islink(enabled):
                os.remove(enabled)
        raise SystemExit("nginx -t 校验失败，已自动回滚: " + (t.stderr or t.stdout).strip())
    subprocess.check_call(["systemctl", "reload", "nginx"])
print(f"static-site applied: {sname} -> {web_root} (https={'yes' if cert_full else 'http-only'})")
PYEOF
