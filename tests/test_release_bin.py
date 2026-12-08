import hashlib
import http.server
import json
import os
import shutil
import subprocess
import sys
import tempfile
import threading
import unittest
from pathlib import Path
from unittest import mock

REPO_ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(REPO_ROOT / "lib"))

import release_bin  # noqa: E402


class _MockReleaseHandler(http.server.BaseHTTPRequestHandler):
    routes = {}
    requests_log = []

    def log_message(self, format, *args):
        return

    def do_GET(self):
        self.__class__.requests_log.append((self.path, dict(self.headers)))
        entry = self.__class__.routes.get(self.path)
        if entry is None:
            self.send_response(404)
            self.end_headers()
            self.wfile.write(b"not found")
            return
        status, body, ctype = entry
        self.send_response(status)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)


def _sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


class TestReleaseBinHelpers(unittest.TestCase):
    def test_parse_github_owner_repo(self):
        cases = [
            ("https://github.com/example-org/vps-hub", "example-org/vps-hub"),
            ("https://github.com/example-org/vps-hub.git", "example-org/vps-hub"),
            ("https://github.com/example-org/vps-hub/", "example-org/vps-hub"),
            ("https://x-access-token:tok_123@github.com/example-org/vps-hub.git", "example-org/vps-hub"),
            ("https://user@github.com/example-org/vps-hub.git", "example-org/vps-hub"),
            ("git@github.com:example-org/vps-hub.git", "example-org/vps-hub"),
            ("git@github.com:example-org/vps-hub", "example-org/vps-hub"),
            ("ssh://git@github.com/example-org/vps-hub.git", "example-org/vps-hub"),
            ("https://gitlab.com/example-org/vps-hub.git", ""),
            ("", ""),
            ("not-a-url", ""),
        ]
        for raw, expected in cases:
            with self.subTest(raw=raw):
                self.assertEqual(release_bin.parse_github_owner_repo(raw), expected)

    def test_normalize_arch(self):
        self.assertEqual(release_bin.normalize_arch("x86_64"), "amd64")
        self.assertEqual(release_bin.normalize_arch("amd64"), "amd64")
        self.assertEqual(release_bin.normalize_arch("AMD64"), "amd64")
        self.assertEqual(release_bin.normalize_arch("aarch64"), "arm64")
        self.assertEqual(release_bin.normalize_arch("arm64"), "arm64")
        with self.assertRaises(ValueError):
            release_bin.normalize_arch("riscv64")

    def test_parse_checksums(self):
        text = (
            "# comment\n\n"
            + "a" * 64
            + "  subd-linux-amd64\n"
            + "B" * 64
            + " *subd-linux-arm64\n"
        )
        got = release_bin.parse_checksums(text)
        self.assertEqual(
            got,
            {
                "subd-linux-amd64": "a" * 64,
                "subd-linux-arm64": "b" * 64,
            },
        )

    def test_resolve_repo_slug_sources(self):
        with tempfile.TemporaryDirectory() as td:
            # 1. git remote origin wins
            git_dir = os.path.join(td, "repo-git")
            os.makedirs(git_dir)
            subprocess.run(["git", "init", git_dir], check=True, capture_output=True)
            subprocess.run(
                ["git", "-C", git_dir, "remote", "add", "origin", "https://github.com/org1/hub1.git"],
                check=True,
                capture_output=True,
            )
            self.assertEqual(release_bin.resolve_repo_slug(git_dir), "org1/hub1")

            # 2. Fallback to state file repo.url when hub_dir has no git remote
            no_git = os.path.join(td, "no-git")
            os.makedirs(no_git)
            state_file = os.path.join(td, "vps.json")
            with open(state_file, "w", encoding="utf-8") as f:
                json.dump({"repo": {"url": "git@github.com:org2/hub2.git"}}, f)
            self.assertEqual(release_bin.resolve_repo_slug(no_git, state_path=state_file), "org2/hub2")

            # 3. Fallback to env_repo (slug or URL)
            self.assertEqual(
                release_bin.resolve_repo_slug(no_git, state_path=None, env_repo="org3/hub3"),
                "org3/hub3",
            )
            self.assertEqual(
                release_bin.resolve_repo_slug(
                    no_git,
                    state_path=None,
                    env_repo="https://github.com/org4/hub4.git",
                ),
                "org4/hub4",
            )


class TestEnsureReleaseBinaryHTTP(unittest.TestCase):
    def setUp(self):
        _MockReleaseHandler.routes = {}
        _MockReleaseHandler.requests_log = []
        self.httpd = http.server.ThreadingHTTPServer(("127.0.0.1", 0), _MockReleaseHandler)
        self.port = self.httpd.server_address[1]
        self.thread = threading.Thread(target=self.httpd.serve_forever, daemon=True)
        self.thread.start()
        self.base_url = f"http://127.0.0.1:{self.port}/releases/latest/download"
        self.tmpdir = tempfile.mkdtemp()

    def tearDown(self):
        self.httpd.shutdown()
        self.httpd.server_close()
        shutil.rmtree(self.tmpdir, ignore_errors=True)

    def test_fresh_download_and_up_to_date_skip(self):
        payload = b"#!/bin/sh\necho subd abc1234\n"
        digest = _sha256_bytes(payload)
        meta = {"commit": "abc1234567", "short_commit": "abc1234", "built_at": "2026-12-08T00:00:00Z"}
        _MockReleaseHandler.routes = {
            "/releases/latest/download/subd-checksums.txt": (
                200,
                f"{digest}  subd-linux-amd64\n".encode("utf-8"),
                "text/plain",
            ),
            "/releases/latest/download/subd-build-meta.json": (
                200,
                json.dumps(meta).encode("utf-8"),
                "application/json",
            ),
            "/releases/latest/download/subd-linux-amd64": (
                200,
                payload,
                "application/octet-stream",
            ),
        }

        dst = os.path.join(self.tmpdir, "subd")
        with mock.patch("release_bin.subprocess.run") as mrun:
            mrun.return_value = subprocess.CompletedProcess(
                args=[dst, "--version"],
                returncode=0,
                stdout="subd abc1234 (2026-12-08T00:00:00Z)\n",
                stderr="",
            )
            res = release_bin.ensure_release_binary(
                dst=dst,
                arch="x86_64",
                repo_slug="example/vps-hub",
                base_url=self.base_url,
                verify_exec=True,
            )

        self.assertEqual(res["status"], "updated")
        self.assertTrue(res["changed"])
        self.assertEqual(res["sha256"], digest)
        self.assertEqual(res["meta"]["short_commit"], "abc1234")
        with open(dst, "rb") as f:
            self.assertEqual(f.read(), payload)
        self.assertEqual(mrun.call_count, 1)
        self.assertEqual(mrun.call_args[0][0][1:], ["--version"])

        # Second call with same checksum should NOT download binary again
        _MockReleaseHandler.requests_log.clear()
        res2 = release_bin.ensure_release_binary(
            dst=dst,
            arch="amd64",
            repo_slug="example/vps-hub",
            base_url=self.base_url,
            verify_exec=True,
        )
        self.assertEqual(res2["status"], "up-to-date")
        self.assertFalse(res2["changed"])
        requested_paths = [p for p, _ in _MockReleaseHandler.requests_log]
        self.assertNotIn("/releases/latest/download/subd-linux-amd64", requested_paths)

        # Force re-downloads
        _MockReleaseHandler.requests_log.clear()
        res3 = release_bin.ensure_release_binary(
            dst=dst,
            arch="amd64",
            repo_slug="example/vps-hub",
            base_url=self.base_url,
            force=True,
            verify_exec=False,
        )
        self.assertEqual(res3["status"], "updated")
        requested_paths = [p for p, _ in _MockReleaseHandler.requests_log]
        self.assertIn("/releases/latest/download/subd-linux-amd64", requested_paths)

    def test_checksum_mismatch_aborts_before_exec_and_preserves_existing(self):
        old_payload = b"old-good-binary"
        dst = os.path.join(self.tmpdir, "subd")
        with open(dst, "wb") as f:
            f.write(old_payload)

        bad_payload = b"corrupted-binary"
        expected_digest = _sha256_bytes(b"something-else")
        _MockReleaseHandler.routes = {
            "/releases/latest/download/subd-checksums.txt": (
                200,
                f"{expected_digest}  subd-linux-arm64\n".encode("utf-8"),
                "text/plain",
            ),
            "/releases/latest/download/subd-linux-arm64": (
                200,
                bad_payload,
                "application/octet-stream",
            ),
        }

        with mock.patch("release_bin.subprocess.run") as mrun:
            with self.assertRaises(RuntimeError):
                release_bin.ensure_release_binary(
                    dst=dst,
                    arch="aarch64",
                    repo_slug="example/vps-hub",
                    base_url=self.base_url,
                    verify_exec=True,
                )
            mrun.assert_not_called()

        with open(dst, "rb") as f:
            self.assertEqual(f.read(), old_payload)
        self.assertEqual(os.listdir(self.tmpdir), ["subd"])

    def test_exec_verify_failure_cleans_up_temp_and_preserves_existing(self):
        old_payload = b"old-good-binary"
        dst = os.path.join(self.tmpdir, "subd")
        with open(dst, "wb") as f:
            f.write(old_payload)

        new_payload = b"broken-exec-binary"
        digest = _sha256_bytes(new_payload)
        _MockReleaseHandler.routes = {
            "/releases/latest/download/subd-checksums.txt": (
                200,
                f"{digest}  subd-linux-amd64\n".encode("utf-8"),
                "text/plain",
            ),
            "/releases/latest/download/subd-linux-amd64": (
                200,
                new_payload,
                "application/octet-stream",
            ),
        }

        with mock.patch("release_bin.subprocess.run") as mrun:
            mrun.return_value = subprocess.CompletedProcess(
                args=["tmp", "--version"],
                returncode=2,
                stdout="",
                stderr="unknown flag: --version",
            )
            with self.assertRaises(RuntimeError):
                release_bin.ensure_release_binary(
                    dst=dst,
                    arch="amd64",
                    repo_slug="example/vps-hub",
                    base_url=self.base_url,
                    verify_exec=True,
                )

        with open(dst, "rb") as f:
            self.assertEqual(f.read(), old_payload)
        self.assertEqual(os.listdir(self.tmpdir), ["subd"])

    def test_cli_update_json_and_human_output(self):
        payload = b"binary-v2"
        digest = _sha256_bytes(payload)
        _MockReleaseHandler.routes = {
            "/releases/latest/download/subd-checksums.txt": (
                200,
                f"{digest}  subd-linux-amd64\n".encode("utf-8"),
                "text/plain",
            ),
            "/releases/latest/download/subd-linux-amd64": (
                200,
                payload,
                "application/octet-stream",
            ),
        }

        dst = os.path.join(self.tmpdir, "subd")
        script = str(REPO_ROOT / "lib" / "release_bin.py")

        proc = subprocess.run(
            [
                sys.executable,
                script,
                "update",
                "--dst",
                dst,
                "--arch",
                "amd64",
                "--repo",
                "example/vps-hub",
                "--base-url",
                self.base_url,
                "--no-verify-exec",
                "--json",
            ],
            capture_output=True,
            text=True,
        )
        self.assertEqual(proc.returncode, 0, msg=proc.stderr)
        out = json.loads(proc.stdout)
        self.assertEqual(out["status"], "updated")
        self.assertTrue(out["changed"])

        proc2 = subprocess.run(
            [
                sys.executable,
                script,
                "update",
                "--dst",
                dst,
                "--arch",
                "amd64",
                "--repo",
                "example/vps-hub",
                "--base-url",
                self.base_url,
                "--no-verify-exec",
            ],
            capture_output=True,
            text=True,
        )
        self.assertEqual(proc2.returncode, 0, msg=proc2.stderr)
        self.assertIn("up-to-date", proc2.stdout)


if __name__ == "__main__":
    unittest.main()
