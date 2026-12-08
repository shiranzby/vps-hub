#!/usr/bin/env python3
"""
vps-hub infrastructure declarative sync engine:
  - Multi-provider DNS sync (Cloudflare, DNSPod, Aliyun DNS; zero hardcoded domains/zones)
  - Let's Encrypt DNS-01 certificate coverage check, issuance & manual auth/cleanup hooks
  - Lightweight DDNS updater with IP change cache
  - Declarative Nginx reverse proxy generation with nginx -t rollback safety
Reads /etc/vps-hub/vps.json as the single source of truth.
"""
import base64
import datetime
import glob
import hashlib
import hmac
import ipaddress
import json
import os
import re
import shlex
import shutil
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid


def load_state(path):
    with open(path, "r", encoding="utf-8") as f:
        return json.load(f)


def save_json_atomic(path, data, mode=None):
    parent = os.path.dirname(os.path.abspath(path))
    if parent:
        os.makedirs(parent, exist_ok=True)
    tmp = f"{path}.tmp.{os.getpid()}"
    with open(tmp, "w", encoding="utf-8", newline="\n") as f:
        json.dump(data, f, indent=2, ensure_ascii=False)
        f.write("\n")
    if mode is not None:
        try:
            os.chmod(tmp, mode)
        except OSError:
            pass
    os.replace(tmp, path)


def _parse_ini_kv(path):
    if not path or not os.path.isfile(path):
        return None
    kv = {}
    with open(path, "r", encoding="utf-8") as f:
        for line in f:
            line = line.strip()
            if not line or line.startswith(("#", ";")) or "=" not in line:
                continue
            k, v = [x.strip() for x in line.split("=", 1)]
            kv[k.lower()] = v.strip("\"'")
    return kv


def relative_record_name(fqdn, zone_name):
    h = (fqdn or "").strip().lower().rstrip(".")
    z = (zone_name or "").strip().lower().rstrip(".")
    if not h or h == z:
        return "@"
    suffix = "." + z
    if h.endswith(suffix):
        return h[: -len(suffix)]
    return h


# ---------- Cloudflare Provider ----------

def parse_cf_ini(path):
    kv = _parse_ini_kv(path)
    if kv is None:
        return None
    acc = {
        "path": path,
        "provider": "cloudflare",
        "token": kv.get("dns_cloudflare_api_token", ""),
        "email": kv.get("dns_cloudflare_email", ""),
        "key": kv.get("dns_cloudflare_api_key", ""),
    }
    if acc["token"] or (acc["email"] and acc["key"]):
        return acc
    return None


def discover_cf_accounts(secrets_dir):
    return CloudflareProvider().discover_accounts(secrets_dir)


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


class CloudflareProvider:
    name = "cloudflare"
    ini_glob = "cloudflare*.ini"

    def parse_ini(self, path):
        return parse_cf_ini(path)

    def account_sig(self, acc):
        return (acc.get("token", ""), acc.get("email", ""), acc.get("key", ""))

    def discover_accounts(self, secrets_dir):
        accounts = []
        seen = set()
        if secrets_dir and os.path.isdir(secrets_dir):
            for p in sorted(glob.glob(os.path.join(secrets_dir, self.ini_glob))):
                acc = self.parse_ini(p)
                if acc:
                    sig = self.account_sig(acc)
                    if sig not in seen:
                        seen.add(sig)
                        accounts.append(acc)
        return accounts

    def discover_zones(self, accounts):
        zones = {}
        for acc in accounts:
            for page in range(1, 10):
                batch = cf_request(acc, "GET", f"/zones?status=active&per_page=50&page={page}") or []
                for z in batch:
                    name = z.get("name", "").lower().rstrip(".")
                    if name and name not in zones:
                        zones[name] = {"id": z["id"], "name": name, "account": acc, "provider": self.name}
                if len(batch) < 50:
                    break
        return zones

    def ensure_record(self, zone, name, rtype, content, proxied=False):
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

    def upsert_txt(self, zone, fqdn, value):
        q = urllib.parse.urlencode({"type": "TXT", "name": fqdn, "per_page": 50})
        recs = cf_request(zone["account"], "GET", f"/zones/{zone['id']}/dns_records?{q}") or []
        for r in recs:
            if r.get("content") == value:
                return "unchanged"
        payload = {"type": "TXT", "name": fqdn, "content": value, "ttl": 120, "proxied": False}
        cf_request(zone["account"], "POST", f"/zones/{zone['id']}/dns_records", payload)
        return "created"

    def delete_txt(self, zone, fqdn, value):
        q = urllib.parse.urlencode({"type": "TXT", "name": fqdn, "per_page": 50})
        recs = cf_request(zone["account"], "GET", f"/zones/{zone['id']}/dns_records?{q}") or []
        removed = 0
        for r in recs:
            if not value or r.get("content") == value:
                cf_request(zone["account"], "DELETE", f"/zones/{zone['id']}/dns_records/{r['id']}")
                removed += 1
        return "deleted" if removed else "not_found"


# ---------- DNSPod Provider ----------

def parse_dnspod_ini(path):
    kv = _parse_ini_kv(path)
    if kv is None:
        return None
    acc = {
        "path": path,
        "provider": "dnspod",
        "id": kv.get("dns_dnspod_id", ""),
        "token": kv.get("dns_dnspod_token", ""),
    }
    if acc["id"] and acc["token"]:
        return acc
    return None


def dnspod_request(acc, action, params=None, allow_empty=False):
    url = f"https://dnsapi.cn/{action}"
    form = {
        "login_token": f"{acc['id']},{acc['token']}",
        "format": "json",
    }
    if params:
        for k, v in params.items():
            if v is not None:
                form[k] = str(v)
    data = urllib.parse.urlencode(form).encode("utf-8")
    headers = {
        "Accept": "application/json",
        "Content-Type": "application/x-www-form-urlencoded",
        "User-Agent": "vps-hub-infra/1.0",
    }
    req = urllib.request.Request(url, data=data, headers=headers, method="POST")
    with urllib.request.urlopen(req, timeout=20) as resp:
        body = json.loads(resp.read().decode("utf-8"))
    status = body.get("status") or {}
    code = str(status.get("code", ""))
    if code == "1":
        return body
    if allow_empty and code in ("9", "10"):
        return {"records": [], "domains": [], "status": status}
    raise RuntimeError(f"DNSPod API error on {action} (code={code}): {status.get('message', 'unknown')}")


class DNSPodProvider:
    name = "dnspod"
    ini_glob = "dnspod*.ini"

    def parse_ini(self, path):
        return parse_dnspod_ini(path)

    def account_sig(self, acc):
        return (acc.get("id", ""), acc.get("token", ""))

    def discover_accounts(self, secrets_dir):
        accounts = []
        seen = set()
        if secrets_dir and os.path.isdir(secrets_dir):
            for p in sorted(glob.glob(os.path.join(secrets_dir, self.ini_glob))):
                acc = self.parse_ini(p)
                if acc:
                    sig = self.account_sig(acc)
                    if sig not in seen:
                        seen.add(sig)
                        accounts.append(acc)
        return accounts

    def discover_zones(self, accounts):
        zones = {}
        for acc in accounts:
            offset = 0
            length = 100
            for _ in range(10):
                body = dnspod_request(acc, "Domain.List", {"offset": offset, "length": length}, allow_empty=True)
                batch = body.get("domains") or []
                for d in batch:
                    name = (d.get("name") or "").lower().rstrip(".")
                    if name and name not in zones:
                        zones[name] = {"id": str(d.get("id", "")), "name": name, "account": acc, "provider": self.name}
                if len(batch) < length:
                    break
                offset += length
        return zones

    def ensure_record(self, zone, name, rtype, content, proxied=False):
        sub = relative_record_name(name, zone["name"])
        body = dnspod_request(
            zone["account"],
            "Record.List",
            {"domain_id": zone["id"], "sub_domain": sub, "record_type": rtype},
            allow_empty=True,
        )
        recs = [r for r in (body.get("records") or []) if r.get("name") == sub and r.get("type") == rtype]
        if recs:
            r = recs[0]
            if r.get("value") == content:
                return "unchanged"
            dnspod_request(
                zone["account"],
                "Record.Modify",
                {
                    "domain_id": zone["id"],
                    "record_id": r["id"],
                    "sub_domain": sub,
                    "record_type": rtype,
                    "record_line": r.get("line") or "默认",
                    "value": content,
                },
            )
            return "updated"
        dnspod_request(
            zone["account"],
            "Record.Create",
            {
                "domain_id": zone["id"],
                "sub_domain": sub,
                "record_type": rtype,
                "record_line": "默认",
                "value": content,
            },
        )
        return "created"

    def upsert_txt(self, zone, fqdn, value):
        sub = relative_record_name(fqdn, zone["name"])
        body = dnspod_request(
            zone["account"],
            "Record.List",
            {"domain_id": zone["id"], "sub_domain": sub, "record_type": "TXT"},
            allow_empty=True,
        )
        recs = [r for r in (body.get("records") or []) if r.get("name") == sub and r.get("type") == "TXT"]
        for r in recs:
            if r.get("value") == value:
                return "unchanged"
        dnspod_request(
            zone["account"],
            "Record.Create",
            {
                "domain_id": zone["id"],
                "sub_domain": sub,
                "record_type": "TXT",
                "record_line": "默认",
                "value": value,
                "ttl": 600,
            },
        )
        return "created"

    def delete_txt(self, zone, fqdn, value):
        sub = relative_record_name(fqdn, zone["name"])
        body = dnspod_request(
            zone["account"],
            "Record.List",
            {"domain_id": zone["id"], "sub_domain": sub, "record_type": "TXT"},
            allow_empty=True,
        )
        recs = [r for r in (body.get("records") or []) if r.get("name") == sub and r.get("type") == "TXT"]
        removed = 0
        for r in recs:
            if not value or r.get("value") == value:
                dnspod_request(
                    zone["account"],
                    "Record.Remove",
                    {"domain_id": zone["id"], "record_id": r["id"]},
                )
                removed += 1
        return "deleted" if removed else "not_found"


# ---------- Aliyun DNS Provider ----------

def parse_aliyun_ini(path):
    kv = _parse_ini_kv(path)
    if kv is None:
        return None
    acc = {
        "path": path,
        "provider": "aliyun",
        "access_key": kv.get("dns_aliyun_access_key", ""),
        "access_key_secret": kv.get("dns_aliyun_access_key_secret", ""),
    }
    if acc["access_key"] and acc["access_key_secret"]:
        return acc
    return None


def aliyun_percent_encode(val):
    return urllib.parse.quote(str(val), safe="~")


def sign_aliyun_params(params, access_key_secret, method="GET"):
    canonical = "&".join(
        f"{aliyun_percent_encode(k)}={aliyun_percent_encode(v)}"
        for k, v in sorted(params.items())
    )
    string_to_sign = f"{method.upper()}&{aliyun_percent_encode('/')}&{aliyun_percent_encode(canonical)}"
    digest = hmac.new(
        (access_key_secret + "&").encode("utf-8"),
        string_to_sign.encode("utf-8"),
        hashlib.sha1,
    ).digest()
    return base64.b64encode(digest).decode("ascii")


def aliyun_request(acc, action, params=None):
    all_params = {
        "Format": "JSON",
        "Version": "2015-01-09",
        "AccessKeyId": acc["access_key"],
        "SignatureMethod": "HMAC-SHA1",
        "Timestamp": datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "SignatureVersion": "1.0",
        "SignatureNonce": uuid.uuid4().hex,
        "Action": action,
    }
    if params:
        for k, v in params.items():
            if v is not None:
                all_params[k] = str(v)
    signature = sign_aliyun_params(all_params, acc["access_key_secret"], method="GET")
    canonical = "&".join(
        f"{aliyun_percent_encode(k)}={aliyun_percent_encode(v)}"
        for k, v in sorted(all_params.items())
    )
    url = f"https://alidns.aliyuncs.com/?{canonical}&Signature={aliyun_percent_encode(signature)}"
    headers = {"Accept": "application/json", "User-Agent": "vps-hub-infra/1.0"}
    req = urllib.request.Request(url, headers=headers, method="GET")
    try:
        with urllib.request.urlopen(req, timeout=20) as resp:
            body = json.loads(resp.read().decode("utf-8"))
    except urllib.error.HTTPError as e:
        detail = e.read().decode("utf-8", errors="replace")
        raise RuntimeError(f"Aliyun DNS API HTTP {e.code} on {action}: {detail}") from e
    if body.get("Code"):
        raise RuntimeError(f"Aliyun DNS API error on {action} ({body.get('Code')}): {body.get('Message', '')}")
    return body


class AliyunDNSProvider:
    name = "aliyun"
    ini_glob = "aliyun*.ini"

    def parse_ini(self, path):
        return parse_aliyun_ini(path)

    def account_sig(self, acc):
        return (acc.get("access_key", ""), acc.get("access_key_secret", ""))

    def discover_accounts(self, secrets_dir):
        accounts = []
        seen = set()
        if secrets_dir and os.path.isdir(secrets_dir):
            for p in sorted(glob.glob(os.path.join(secrets_dir, self.ini_glob))):
                acc = self.parse_ini(p)
                if acc:
                    sig = self.account_sig(acc)
                    if sig not in seen:
                        seen.add(sig)
                        accounts.append(acc)
        return accounts

    def discover_zones(self, accounts):
        zones = {}
        for acc in accounts:
            for page in range(1, 10):
                body = aliyun_request(acc, "DescribeDomains", {"PageNumber": page, "PageSize": 100})
                batch = ((body.get("Domains") or {}).get("Domain")) or []
                for d in batch:
                    name = (d.get("DomainName") or "").lower().rstrip(".")
                    if name and name not in zones:
                        zones[name] = {
                            "id": str(d.get("DomainId") or name),
                            "name": name,
                            "account": acc,
                            "provider": self.name,
                        }
                if len(batch) < 100:
                    break
        return zones

    def _list_records(self, zone, rr, rtype):
        body = aliyun_request(
            zone["account"],
            "DescribeDomainRecords",
            {"DomainName": zone["name"], "RRKeyWord": rr, "Type": rtype, "PageSize": 100},
        )
        recs = ((body.get("DomainRecords") or {}).get("Record")) or []
        return [r for r in recs if r.get("RR") == rr and r.get("Type") == rtype]

    def ensure_record(self, zone, name, rtype, content, proxied=False):
        rr = relative_record_name(name, zone["name"])
        recs = self._list_records(zone, rr, rtype)
        if recs:
            r = recs[0]
            if r.get("Value") == content:
                return "unchanged"
            aliyun_request(
                zone["account"],
                "UpdateDomainRecord",
                {"RecordId": r["RecordId"], "RR": rr, "Type": rtype, "Value": content},
            )
            return "updated"
        aliyun_request(
            zone["account"],
            "AddDomainRecord",
            {"DomainName": zone["name"], "RR": rr, "Type": rtype, "Value": content},
        )
        return "created"

    def upsert_txt(self, zone, fqdn, value):
        rr = relative_record_name(fqdn, zone["name"])
        recs = self._list_records(zone, rr, "TXT")
        for r in recs:
            if r.get("Value") == value:
                return "unchanged"
        aliyun_request(
            zone["account"],
            "AddDomainRecord",
            {"DomainName": zone["name"], "RR": rr, "Type": "TXT", "Value": value, "TTL": 600},
        )
        return "created"

    def delete_txt(self, zone, fqdn, value):
        rr = relative_record_name(fqdn, zone["name"])
        recs = self._list_records(zone, rr, "TXT")
        removed = 0
        for r in recs:
            if not value or r.get("Value") == value:
                aliyun_request(zone["account"], "DeleteDomainRecord", {"RecordId": r["RecordId"]})
                removed += 1
        return "deleted" if removed else "not_found"


# ---------- Provider Registry & Backward-Compatible Wrappers ----------

DNS_PROVIDERS = {
    "cloudflare": CloudflareProvider(),
    "dnspod": DNSPodProvider(),
    "aliyun": AliyunDNSProvider(),
}


def discover_zones(accounts):
    return DNS_PROVIDERS["cloudflare"].discover_zones(accounts)


def ensure_cf_record(zone, name, rtype, content, proxied=False):
    return DNS_PROVIDERS["cloudflare"].ensure_record(zone, name, rtype, content, proxied=proxied)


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


def _parse_any_ini(path, provider_hint="auto"):
    if not path or not os.path.isfile(path):
        return None, None
    hint = (provider_hint or "auto").strip().lower()
    order = [hint] if hint in DNS_PROVIDERS else list(DNS_PROVIDERS.keys())
    for pname in order:
        acc = DNS_PROVIDERS[pname].parse_ini(path)
        if acc:
            return pname, acc
    return None, None


def discover_all_accounts(secrets_dir, domains=None, provider_filter="auto"):
    filt = (provider_filter or "auto").strip().lower()
    names = [filt] if filt in DNS_PROVIDERS else list(DNS_PROVIDERS.keys())
    by_provider = {pname: DNS_PROVIDERS[pname].discover_accounts(secrets_dir) for pname in names}
    seen_sigs = {
        pname: {DNS_PROVIDERS[pname].account_sig(a) for a in accs}
        for pname, accs in by_provider.items()
    }
    for d in (domains or []):
        ini = (d.get("credentials_ini") or d.get("cf_ini") or "").strip()
        if not ini:
            continue
        pname, acc = _parse_any_ini(ini, d.get("dns_provider") or "auto")
        if pname and acc and pname in by_provider:
            sig = DNS_PROVIDERS[pname].account_sig(acc)
            if sig not in seen_sigs[pname]:
                seen_sigs[pname].add(sig)
                by_provider[pname].append(acc)
    return by_provider


def discover_all_zones(accounts_by_provider):
    zones_by_provider = {}
    for pname, accs in accounts_by_provider.items():
        if accs and pname in DNS_PROVIDERS:
            zones_by_provider[pname] = DNS_PROVIDERS[pname].discover_zones(accs)
    return zones_by_provider


def match_zone_for_provider(zones_by_provider, host, provider_hint="auto"):
    hint = (provider_hint or "auto").strip().lower()
    if hint in DNS_PROVIDERS:
        return match_zone(zones_by_provider.get(hint, {}), host)
    best = None
    for pname in DNS_PROVIDERS:
        z = match_zone(zones_by_provider.get(pname, {}), host)
        if z and (best is None or len(z["name"]) > len(best["name"])):
            best = z
    return best


# ---------- Declarative DNS Sync ----------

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
    accounts_by_provider = discover_all_accounts(secrets_dir, domains=domains)
    if not any(accounts_by_provider.values()):
        raise RuntimeError(f"未在 {secrets_dir} 找到 DNS 凭据文件 (cloudflare*.ini / dnspod*.ini / aliyun*.ini)")

    zones_by_provider = discover_all_zones(accounts_by_provider)
    proxied = bool(dns_cfg.get("proxied", False))
    sync_v6 = bool(dns_cfg.get("sync_ipv6", False)) and bool(ipv6)

    records_to_sync = {}
    for d in domains:
        dom = (d.get("domain") or "").strip().lower().rstrip(".")
        if not dom:
            continue
        prov_hint = (d.get("dns_provider") or "auto").strip().lower()
        records_to_sync.setdefault(dom, prov_hint)
        if d.get("wildcard", True):
            records_to_sync.setdefault("*." + dom, prov_hint)
        for rt in d.get("routes", []):
            rh = (rt.get("host") or "").strip().lower().rstrip(".")
            if rh and rh not in records_to_sync:
                if d.get("wildcard", True) and rh.endswith("." + dom) and rh.count(".") == dom.count(".") + 1:
                    continue
                records_to_sync[rh] = prov_hint

    report = []
    for name, prov_hint in records_to_sync.items():
        z = match_zone_for_provider(zones_by_provider, name, prov_hint)
        if not z:
            report.append({"name": name, "status": "skipped_no_dns_zone"})
            continue
        prov = DNS_PROVIDERS[z["provider"]]
        st4 = prov.ensure_record(z, name, "A", ipv4, proxied=proxied)
        item = {"name": name, "zone": z["name"], "provider": z["provider"], "A": st4}
        if sync_v6:
            item["AAAA"] = prov.ensure_record(z, name, "AAAA", ipv6, proxied=proxied)
        report.append(item)
    return {"status": "ok", "records": report}


# ---------- ACME Certificates & DNS-01 Manual Hooks ----------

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


def _domain_provider_hint(state, domain):
    h = (domain or "").strip().lower().rstrip(".")
    if h.startswith("*."):
        h = h[2:]
    best_len = -1
    hint = "auto"
    for d in state.get("infra", {}).get("domains", []):
        dom = (d.get("domain") or "").strip().lower().rstrip(".")
        if dom and (h == dom or h.endswith("." + dom)) and len(dom) > best_len:
            best_len = len(dom)
            hint = (d.get("dns_provider") or "auto").strip().lower()
    return hint


def acme_auth_hook(state, domain=None, validation=None, propagation_seconds=None):
    dom = (domain if domain is not None else os.environ.get("CERTBOT_DOMAIN", "")).strip().lower().rstrip(".")
    val = (validation if validation is not None else os.environ.get("CERTBOT_VALIDATION", "")).strip()
    if not dom or not val:
        raise RuntimeError("CERTBOT_DOMAIN 或 CERTBOT_VALIDATION 为空，无法写入 ACME TXT 记录")
    if dom.startswith("*."):
        dom = dom[2:]
    fqdn = f"_acme-challenge.{dom}"

    host = state.get("host", {})
    secrets_dir = host.get("secrets_dir") or "/root/.secrets"
    domains = state.get("infra", {}).get("domains", [])
    prov_hint = _domain_provider_hint(state, dom)
    accounts_by_provider = discover_all_accounts(secrets_dir, domains=domains, provider_filter=prov_hint)
    zones_by_provider = discover_all_zones(accounts_by_provider)
    z = match_zone_for_provider(zones_by_provider, fqdn, prov_hint)
    if not z:
        raise RuntimeError(f"未找到匹配 {fqdn} 的 DNS 托管区域 (provider={prov_hint})")

    status = DNS_PROVIDERS[z["provider"]].upsert_txt(z, fqdn, val)
    if propagation_seconds is None:
        env_sec = os.environ.get("VPS_HUB_ACME_PROPAGATION_SECONDS", "").strip()
        if env_sec:
            propagation_seconds = int(env_sec)
        else:
            cfg = state.get("installed", {}).get("acme-multi-dns", {}).get("config", {})
            propagation_seconds = int(cfg.get("propagation_seconds", 20))
    if propagation_seconds > 0:
        time.sleep(propagation_seconds)
    return {
        "status": status,
        "provider": z["provider"],
        "zone": z["name"],
        "fqdn": fqdn,
        "propagation_seconds": propagation_seconds,
    }


def acme_cleanup_hook(state, domain=None, validation=None):
    dom = (domain if domain is not None else os.environ.get("CERTBOT_DOMAIN", "")).strip().lower().rstrip(".")
    val = (validation if validation is not None else os.environ.get("CERTBOT_VALIDATION", "")).strip()
    if not dom:
        raise RuntimeError("CERTBOT_DOMAIN 为空，无法清理 ACME TXT 记录")
    if dom.startswith("*."):
        dom = dom[2:]
    fqdn = f"_acme-challenge.{dom}"

    host = state.get("host", {})
    secrets_dir = host.get("secrets_dir") or "/root/.secrets"
    domains = state.get("infra", {}).get("domains", [])
    prov_hint = _domain_provider_hint(state, dom)
    accounts_by_provider = discover_all_accounts(secrets_dir, domains=domains, provider_filter=prov_hint)
    zones_by_provider = discover_all_zones(accounts_by_provider)
    z = match_zone_for_provider(zones_by_provider, fqdn, prov_hint)
    if not z:
        raise RuntimeError(f"未找到匹配 {fqdn} 的 DNS 托管区域 (provider={prov_hint})")

    status = DNS_PROVIDERS[z["provider"]].delete_txt(z, fqdn, val)
    return {"status": status, "provider": z["provider"], "zone": z["name"], "fqdn": fqdn}


def sync_certs(state, state_path=None):
    host = state.get("host", {})
    infra = state.get("infra", {})
    domains = infra.get("domains", [])
    certs_dir = host.get("certs_dir") or "/etc/letsencrypt/live"
    secrets_dir = host.get("secrets_dir") or "/root/.secrets"
    if not domains:
        return {"status": "skipped", "reason": "infra.domains 为空"}

    accounts_by_provider = discover_all_accounts(secrets_dir, domains=domains)
    zones_by_provider = discover_all_zones(accounts_by_provider)
    infra_script = os.path.abspath(__file__)
    st_path = state_path or os.environ.get("VPS_HUB_STATE_FILE", "/etc/vps-hub/vps.json")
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

        prov_hint = (d.get("dns_provider") or "auto").strip().lower()
        ini = (d.get("credentials_ini") or d.get("cf_ini") or "").strip()
        provider_name = prov_hint if prov_hint in DNS_PROVIDERS else ""
        if not provider_name and ini and os.path.isfile(ini):
            detected, _ = _parse_any_ini(ini, "auto")
            if detected:
                provider_name = detected

        z = match_zone_for_provider(zones_by_provider, dom, provider_name or "auto")
        if z:
            if not provider_name:
                provider_name = z["provider"]
            if not ini or not os.path.isfile(ini):
                ini = z["account"].get("path", "")

        if not provider_name:
            raise RuntimeError(f"域名 {dom} 缺少证书，且未找到可用 DNS 凭据文件")

        if provider_name == "cloudflare":
            if not ini or not os.path.isfile(ini):
                raise RuntimeError(f"域名 {dom} 缺少证书，且未找到 Cloudflare 凭据文件 (credentials_ini / cf_ini)")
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
        else:
            if not z and (not ini or not os.path.isfile(ini)):
                raise RuntimeError(f"域名 {dom} 缺少证书，且未找到 {provider_name} 凭据文件")
            if shutil.which("certbot") is None:
                subprocess.check_call(["apt-get", "update", "-qq"])
                subprocess.check_call(["apt-get", "install", "-y", "-qq", "certbot"])
            auth_hook = f"python3 {shlex.quote(infra_script)} acme-auth-hook {shlex.quote(st_path)}"
            cleanup_hook = f"python3 {shlex.quote(infra_script)} acme-cleanup-hook {shlex.quote(st_path)}"
            cmd = [
                "certbot", "certonly", "--manual", "--preferred-challenges", "dns",
                "--manual-auth-hook", auth_hook,
                "--manual-cleanup-hook", cleanup_hook,
                "--cert-name", cert_name,
                "--non-interactive", "--agree-tos", "--register-unsafely-without-email",
                "--reuse-key", "--key-type", "ecdsa",
            ]

        for n in sorted(need):
            cmd += ["-d", n]
        subprocess.check_call(cmd)
        report.append({
            "domain": dom,
            "cert_name": cert_name,
            "provider": provider_name,
            "status": "issued",
            "sans": sorted(need),
        })
    return {"status": "ok", "certs": report}


# ---------- Lightweight DDNS Updater ----------

def fetch_public_ip(url, expected_version):
    req = urllib.request.Request(url, headers={"User-Agent": "vps-hub-ddns/1.0"})
    with urllib.request.urlopen(req, timeout=10) as resp:
        raw = resp.read().decode("utf-8", errors="replace").strip()
    ip_obj = ipaddress.ip_address(raw)
    if ip_obj.version != expected_version:
        raise ValueError(f"Expected IPv{expected_version} from {url}, got {raw}")
    return str(ip_obj)


def _normalize_record_list(raw):
    if isinstance(raw, list):
        items = raw
    elif isinstance(raw, str):
        items = raw.replace(",", "\n").splitlines()
    else:
        items = []
    out = []
    for item in items:
        s = str(item).strip().lower().rstrip(".")
        if s and s not in out:
            out.append(s)
    return out


def sync_ddns(state, cache_path=None, state_path=None):
    cfg = state.get("installed", {}).get("ddns-updater", {}).get("config", {})
    records = _normalize_record_list(cfg.get("records"))
    if not records:
        return {"status": "skipped", "reason": "ddns-updater.config.records 为空"}

    rtype_mode = str(cfg.get("record_types") or "A").strip().upper()
    want_v4 = rtype_mode in ("A", "A+AAAA")
    want_v6 = rtype_mode in ("AAAA", "A+AAAA")
    if not want_v4 and not want_v6:
        want_v4 = True

    provider_hint = str(cfg.get("provider") or "auto").strip().lower()
    proxied = bool(cfg.get("proxied", False))
    ipv4_url = str(cfg.get("ipv4_check_url") or "https://api.ipify.org").strip()
    ipv6_url = str(cfg.get("ipv6_check_url") or "https://api64.ipify.org").strip()
    update_host_state = bool(cfg.get("update_host_state", False))

    ipv4 = fetch_public_ip(ipv4_url, 4) if want_v4 else ""
    ipv6 = fetch_public_ip(ipv6_url, 6) if want_v6 else ""

    cpath = cache_path or os.environ.get("VPS_HUB_DDNS_CACHE") or "/var/lib/vps-hub/ddns-cache.json"
    cache = {"records": {}}
    if os.path.isfile(cpath):
        try:
            with open(cpath, "r", encoding="utf-8") as f:
                loaded = json.load(f)
            if isinstance(loaded, dict) and isinstance(loaded.get("records"), dict):
                cache = loaded
        except Exception:
            cache = {"records": {}}
    cached_recs = cache["records"]

    desired = []
    for host in records:
        if want_v4 and ipv4:
            desired.append((host, "A", ipv4))
        if want_v6 and ipv6:
            desired.append((host, "AAAA", ipv6))

    need_api = any(cached_recs.get(f"{h}|{rt}") != ip for h, rt, ip in desired)
    zones_by_provider = {}
    if need_api:
        secrets_dir = state.get("host", {}).get("secrets_dir") or "/root/.secrets"
        domains = state.get("infra", {}).get("domains", [])
        accounts_by_provider = discover_all_accounts(secrets_dir, domains=domains, provider_filter=provider_hint)
        if not any(accounts_by_provider.values()):
            raise RuntimeError(f"未在 {secrets_dir} 找到可用 DNS 凭据文件 (provider={provider_hint})")
        zones_by_provider = discover_all_zones(accounts_by_provider)

    report = []
    cache_dirty = False
    for host, rt, ip in desired:
        ckey = f"{host}|{rt}"
        if cached_recs.get(ckey) == ip:
            report.append({"name": host, "type": rt, "ip": ip, "status": "cached_unchanged"})
            continue
        z = match_zone_for_provider(zones_by_provider, host, provider_hint)
        if not z:
            report.append({"name": host, "type": rt, "ip": ip, "status": "skipped_no_dns_zone"})
            continue
        st = DNS_PROVIDERS[z["provider"]].ensure_record(z, host, rt, ip, proxied=proxied)
        cached_recs[ckey] = ip
        cache_dirty = True
        report.append({"name": host, "type": rt, "ip": ip, "zone": z["name"], "provider": z["provider"], "status": st})

    if cache_dirty:
        save_json_atomic(cpath, cache)

    if update_host_state and state_path and os.path.isfile(state_path):
        host_obj = state.setdefault("host", {})
        state_dirty = False
        if ipv4 and host_obj.get("ipv4") != ipv4:
            host_obj["ipv4"] = ipv4
            state_dirty = True
        if ipv6 and host_obj.get("ipv6") != ipv6:
            host_obj["ipv6"] = ipv6
            state_dirty = True
        if state_dirty:
            save_json_atomic(state_path, state)

    return {"status": "ok", "ipv4": ipv4, "ipv6": ipv6, "records": report}


# ---------- Declarative Nginx Reverse Proxy ----------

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
    cf_accounts = DNS_PROVIDERS["cloudflare"].discover_accounts(secrets_dir)
    dnspod_accounts = DNS_PROVIDERS["dnspod"].discover_accounts(secrets_dir)
    aliyun_accounts = DNS_PROVIDERS["aliyun"].discover_accounts(secrets_dir)
    cert_items = []
    if os.path.isdir(certs_dir):
        for name in sorted(os.listdir(certs_dir)):
            fp = os.path.join(certs_dir, name, "fullchain.pem")
            if os.path.isfile(fp):
                cert_items.append({"cert_name": name, "sans": sorted(cert_sans(fp))})
    return {
        "cf_credentials": [os.path.basename(a["path"]) for a in cf_accounts],
        "dnspod_credentials": [os.path.basename(a["path"]) for a in dnspod_accounts],
        "aliyun_credentials": [os.path.basename(a["path"]) for a in aliyun_accounts],
        "live_certs": cert_items,
        "declared_domains": infra.get("domains", []),
        "extra_backup_paths": infra.get("extra_backup_paths", []),
    }


def main():
    if len(sys.argv) < 3:
        sys.stderr.write(
            "Usage: infra.py <check|dns|cert|nginx|sync|render-nginx|ddns|acme-auth-hook|acme-cleanup-hook> <state.json>\n"
        )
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
        res = sync_certs(state, state_path=state_path)
    elif op == "nginx":
        res = sync_nginx(state)
    elif op == "sync":
        res = {
            "dns": sync_dns(state),
            "cert": sync_certs(state, state_path=state_path),
            "nginx": sync_nginx(state),
        }
    elif op == "ddns":
        res = sync_ddns(state, state_path=state_path)
    elif op == "acme-auth-hook":
        res = acme_auth_hook(state)
    elif op == "acme-cleanup-hook":
        res = acme_cleanup_hook(state)
    else:
        raise SystemExit(f"unknown op: {op}")
    print(json.dumps(res, indent=2, ensure_ascii=False))


if __name__ == "__main__":
    main()
