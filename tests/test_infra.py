import hashlib
import hmac
import base64
import json
import os
import subprocess
import sys
import tempfile
import unittest
import urllib.parse
from pathlib import Path
from unittest import mock

REPO_ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(REPO_ROOT / "lib"))

import infra  # noqa: E402


class _FakeHTTPResponse:
    def __init__(self, payload):
        if isinstance(payload, (dict, list)):
            self._raw = json.dumps(payload).encode("utf-8")
        elif isinstance(payload, str):
            self._raw = payload.encode("utf-8")
        else:
            self._raw = payload

    def read(self):
        return self._raw

    def __enter__(self):
        return self

    def __exit__(self, exc_type, exc, tb):
        return False


class TestMultiDNSProviders(unittest.TestCase):
    def test_parse_ini_and_discover_all_accounts(self):
        with tempfile.TemporaryDirectory() as td:
            Path(td, "cloudflare.ini").write_text(
                "dns_cloudflare_api_token = cf_tok_123\n", encoding="utf-8"
            )
            Path(td, "dnspod.ini").write_text(
                "dns_dnspod_id = 12345\ndns_dnspod_token = dp_tok_abc\n", encoding="utf-8"
            )
            Path(td, "aliyun.ini").write_text(
                "dns_aliyun_access_key = LTAI_TEST_KEY\ndns_aliyun_access_key_secret = SECRET_XYZ\n",
                encoding="utf-8",
            )

            cf = infra.parse_cf_ini(os.path.join(td, "cloudflare.ini"))
            self.assertEqual(cf["token"], "cf_tok_123")
            dp = infra.parse_dnspod_ini(os.path.join(td, "dnspod.ini"))
            self.assertEqual((dp["id"], dp["token"]), ("12345", "dp_tok_abc"))
            ali = infra.parse_aliyun_ini(os.path.join(td, "aliyun.ini"))
            self.assertEqual(
                (ali["access_key"], ali["access_key_secret"]),
                ("LTAI_TEST_KEY", "SECRET_XYZ"),
            )

            all_acc = infra.discover_all_accounts(td)
            self.assertEqual(len(all_acc["cloudflare"]), 1)
            self.assertEqual(len(all_acc["dnspod"]), 1)
            self.assertEqual(len(all_acc["aliyun"]), 1)

            info = infra.check_infra({"host": {"secrets_dir": td, "certs_dir": os.path.join(td, "certs")}, "infra": {}})
            self.assertEqual(info["cf_credentials"], ["cloudflare.ini"])
            self.assertEqual(info["dnspod_credentials"], ["dnspod.ini"])
            self.assertEqual(info["aliyun_credentials"], ["aliyun.ini"])

    def test_relative_record_name(self):
        self.assertEqual(infra.relative_record_name("example.test", "example.test"), "@")
        self.assertEqual(infra.relative_record_name("*.example.test", "example.test"), "*")
        self.assertEqual(
            infra.relative_record_name("_acme-challenge.sub.example.test", "example.test"),
            "_acme-challenge.sub",
        )

    def test_aliyun_hmac_sha1_signature(self):
        params = {
            "Action": "DescribeDomains",
            "Format": "JSON",
            "Version": "2015-01-09",
            "AccessKeyId": "testid",
            "SignatureMethod": "HMAC-SHA1",
            "Timestamp": "2026-12-09T00:00:00Z",
            "SignatureVersion": "1.0",
            "SignatureNonce": "nonce123",
        }
        secret = "testsecret"
        sig = infra.sign_aliyun_params(params, secret, method="GET")
        canonical = "&".join(
            f"{infra.aliyun_percent_encode(k)}={infra.aliyun_percent_encode(v)}"
            for k, v in sorted(params.items())
        )
        sts = f"GET&%2F&{infra.aliyun_percent_encode(canonical)}"
        expected = base64.b64encode(
            hmac.new((secret + "&").encode("utf-8"), sts.encode("utf-8"), hashlib.sha1).digest()
        ).decode("ascii")
        self.assertEqual(sig, expected)

    def test_dnspod_request_formatting_and_empty_code_10(self):
        calls = []

        def fake_urlopen(req, timeout=20):
            calls.append((req.full_url, req.data.decode("utf-8")))
            if req.full_url.endswith("/Record.List"):
                return _FakeHTTPResponse({"status": {"code": "10", "message": "No records"}})
            return _FakeHTTPResponse({"status": {"code": "1", "message": "ok"}, "record": {"id": "99"}})

        acc = {"id": "1001", "token": "tok_dp"}
        with mock.patch("infra.urllib.request.urlopen", side_effect=fake_urlopen):
            res_empty = infra.dnspod_request(acc, "Record.List", {"domain_id": "1"}, allow_empty=True)
            self.assertEqual(res_empty["records"], [])
            res_ok = infra.dnspod_request(acc, "Record.Create", {"domain_id": "1", "sub_domain": "home"})
            self.assertEqual(res_ok["record"]["id"], "99")

        qs = urllib.parse.parse_qs(calls[0][1])
        self.assertEqual(qs["login_token"], ["1001,tok_dp"])
        self.assertEqual(qs["format"], ["json"])


class TestSyncDNSAcmeAndDDNS(unittest.TestCase):
    def _write_all_secrets(self, td):
        Path(td, "cloudflare.ini").write_text("dns_cloudflare_api_token = cf_tok\n", encoding="utf-8")
        Path(td, "dnspod.ini").write_text("dns_dnspod_id = 1\ndns_dnspod_token = dp_tok\n", encoding="utf-8")
        Path(td, "aliyun.ini").write_text(
            "dns_aliyun_access_key = ak\ndns_aliyun_access_key_secret = sk\n", encoding="utf-8"
        )

    def test_mixed_provider_sync_dns(self):
        with tempfile.TemporaryDirectory() as td:
            self._write_all_secrets(td)
            state = {
                "host": {"ipv4": "198.51.100.20", "secrets_dir": td},
                "infra": {
                    "domains": [
                        {"domain": "cf-zone.invalid", "wildcard": False, "dns_provider": "cloudflare"},
                        {"domain": "dp-zone.invalid", "wildcard": False, "dns_provider": "dnspod"},
                        {"domain": "ali-zone.invalid", "wildcard": False, "dns_provider": "aliyun"},
                    ]
                },
            }

            def fake_zones(accounts_by_provider):
                return {
                    "cloudflare": {"cf-zone.invalid": {"id": "z1", "name": "cf-zone.invalid", "account": accounts_by_provider["cloudflare"][0], "provider": "cloudflare"}},
                    "dnspod": {"dp-zone.invalid": {"id": "z2", "name": "dp-zone.invalid", "account": accounts_by_provider["dnspod"][0], "provider": "dnspod"}},
                    "aliyun": {"ali-zone.invalid": {"id": "z3", "name": "ali-zone.invalid", "account": accounts_by_provider["aliyun"][0], "provider": "aliyun"}},
                }

            with mock.patch("infra.discover_all_zones", side_effect=fake_zones), \
                 mock.patch.object(infra.DNS_PROVIDERS["cloudflare"], "ensure_record", return_value="created") as m_cf, \
                 mock.patch.object(infra.DNS_PROVIDERS["dnspod"], "ensure_record", return_value="updated") as m_dp, \
                 mock.patch.object(infra.DNS_PROVIDERS["aliyun"], "ensure_record", return_value="unchanged") as m_ali:
                res = infra.sync_dns(state)

            self.assertEqual(res["status"], "ok")
            by_name = {r["name"]: r for r in res["records"]}
            self.assertEqual(by_name["cf-zone.invalid"]["provider"], "cloudflare")
            self.assertEqual(by_name["cf-zone.invalid"]["A"], "created")
            self.assertEqual(by_name["dp-zone.invalid"]["provider"], "dnspod")
            self.assertEqual(by_name["dp-zone.invalid"]["A"], "updated")
            self.assertEqual(by_name["ali-zone.invalid"]["provider"], "aliyun")
            self.assertEqual(by_name["ali-zone.invalid"]["A"], "unchanged")
            m_cf.assert_called_once()
            m_dp.assert_called_once()
            m_ali.assert_called_once()

    def test_acme_auth_and_cleanup_hooks(self):
        with tempfile.TemporaryDirectory() as td:
            self._write_all_secrets(td)
            state = {
                "host": {"secrets_dir": td},
                "infra": {"domains": [{"domain": "ali-zone.invalid", "dns_provider": "aliyun"}]},
                "installed": {"acme-multi-dns": {"config": {"propagation_seconds": 0}}},
            }

            def fake_zones(accounts_by_provider):
                return {
                    "aliyun": {
                        "ali-zone.invalid": {
                            "id": "z3",
                            "name": "ali-zone.invalid",
                            "account": accounts_by_provider["aliyun"][0],
                            "provider": "aliyun",
                        }
                    }
                }

            with mock.patch("infra.discover_all_zones", side_effect=fake_zones), \
                 mock.patch.object(infra.DNS_PROVIDERS["aliyun"], "upsert_txt", return_value="created") as m_up, \
                 mock.patch.object(infra.DNS_PROVIDERS["aliyun"], "delete_txt", return_value="deleted") as m_del:
                auth_res = infra.acme_auth_hook(
                    state, domain="*.ali-zone.invalid", validation="tok-abc", propagation_seconds=0
                )
                clean_res = infra.acme_cleanup_hook(
                    state, domain="*.ali-zone.invalid", validation="tok-abc"
                )

            self.assertEqual(auth_res["fqdn"], "_acme-challenge.ali-zone.invalid")
            self.assertEqual(auth_res["provider"], "aliyun")
            self.assertEqual(auth_res["status"], "created")
            self.assertEqual(clean_res["status"], "deleted")
            m_up.assert_called_once()
            m_del.assert_called_once()

    def test_sync_ddns_caches_and_updates_on_change(self):
        with tempfile.TemporaryDirectory() as td:
            self._write_all_secrets(td)
            cache_path = os.path.join(td, "ddns-cache.json")
            state_path = os.path.join(td, "vps.json")
            state = {
                "host": {"ipv4": "198.51.100.1", "secrets_dir": td},
                "infra": {"domains": []},
                "installed": {
                    "ddns-updater": {
                        "config": {
                            "records": "home.dp-zone.invalid\n",
                            "record_types": "A",
                            "provider": "dnspod",
                            "update_host_state": True,
                        }
                    }
                },
            }
            Path(state_path).write_text(json.dumps(state), encoding="utf-8")

            def fake_zones(accounts_by_provider):
                return {
                    "dnspod": {
                        "dp-zone.invalid": {
                            "id": "z2",
                            "name": "dp-zone.invalid",
                            "account": accounts_by_provider["dnspod"][0],
                            "provider": "dnspod",
                        }
                    }
                }

            # 1st run: IP changed -> calls provider API and writes cache + host.ipv4
            with mock.patch("infra.fetch_public_ip", return_value="198.51.100.55"), \
                 mock.patch("infra.discover_all_zones", side_effect=fake_zones) as m_zones, \
                 mock.patch.object(infra.DNS_PROVIDERS["dnspod"], "ensure_record", return_value="updated") as m_ens:
                r1 = infra.sync_ddns(state, cache_path=cache_path, state_path=state_path)
            self.assertEqual(r1["records"][0]["status"], "updated")
            self.assertEqual(m_zones.call_count, 1)
            self.assertEqual(m_ens.call_count, 1)
            self.assertEqual(json.loads(Path(state_path).read_text(encoding="utf-8"))["host"]["ipv4"], "198.51.100.55")

            # 2nd run: same IP -> served from cache without touching provider API
            with mock.patch("infra.fetch_public_ip", return_value="198.51.100.55"), \
                 mock.patch("infra.discover_all_zones") as m_zones2, \
                 mock.patch.object(infra.DNS_PROVIDERS["dnspod"], "ensure_record") as m_ens2:
                r2 = infra.sync_ddns(state, cache_path=cache_path, state_path=state_path)
            self.assertEqual(r2["records"][0]["status"], "cached_unchanged")
            m_zones2.assert_not_called()
            m_ens2.assert_not_called()

            # 3rd run: IP changes again -> updates provider API
            with mock.patch("infra.fetch_public_ip", return_value="198.51.100.88"), \
                 mock.patch("infra.discover_all_zones", side_effect=fake_zones) as m_zones3, \
                 mock.patch.object(infra.DNS_PROVIDERS["dnspod"], "ensure_record", return_value="updated") as m_ens3:
                r3 = infra.sync_ddns(state, cache_path=cache_path, state_path=state_path)
            self.assertEqual(r3["records"][0]["status"], "updated")
            self.assertEqual(m_zones3.call_count, 1)
            self.assertEqual(m_ens3.call_count, 1)


if __name__ == "__main__":
    unittest.main()
