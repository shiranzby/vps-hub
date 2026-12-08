#!/usr/bin/env python3
"""
Prebuilt release binary downloader & SHA256 verifier for vps-hub (subd).
Zero external dependencies (Python 3 stdlib only).
"""
from __future__ import annotations

import argparse
import hashlib
import json
import os
import platform
import re
import subprocess
import sys
import tempfile
import urllib.error
import urllib.parse
import urllib.request
from typing import Any

ASSET_PREFIX = "subd-linux-"
CHECKSUMS_NAME = "subd-checksums.txt"
BUILD_META_NAME = "subd-build-meta.json"
_HEX64_RE = re.compile(r"^[0-9a-fA-F]{64}$")
_SLUG_RE = re.compile(r"^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$")


class _StripAuthOnRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        new_req = super().redirect_request(req, fp, code, msg, headers, newurl)
        if new_req is None:
            return None
        old_host = urllib.parse.urlparse(req.full_url).netloc.lower()
        new_host = urllib.parse.urlparse(newurl).netloc.lower()
        if old_host != new_host:
            new_req.remove_header("Authorization")
            new_req.remove_header("authorization")
        return new_req


def parse_github_owner_repo(remote_url: str) -> str:
    raw = (remote_url or "").strip()
    if not raw:
        return ""

    # SCP-style SSH URL: git@github.com:owner/repo(.git)
    if raw.startswith("git@github.com:"):
        path = raw[len("git@github.com:"):].strip("/")
    else:
        parsed = urllib.parse.urlparse(raw)
        host = (parsed.hostname or "").lower()
        if host != "github.com":
            return ""
        path = parsed.path.strip("/")

    if path.endswith(".git"):
        path = path[:-4]
    parts = [p for p in path.split("/") if p]
    if len(parts) != 2:
        return ""
    slug = f"{parts[0]}/{parts[1]}"
    return slug if _SLUG_RE.match(slug) else ""


def resolve_repo_slug(hub_dir: str, state_path: str | None = None, env_repo: str = "") -> str:
    if hub_dir and os.path.isdir(hub_dir):
        try:
            proc = subprocess.run(
                ["git", "-C", hub_dir, "remote", "get-url", "origin"],
                capture_output=True,
                text=True,
                timeout=5,
            )
            if proc.returncode == 0:
                slug = parse_github_owner_repo(proc.stdout)
                if slug:
                    return slug
        except (OSError, subprocess.SubprocessError):
            pass

    if state_path and os.path.isfile(state_path):
        try:
            with open(state_path, "r", encoding="utf-8") as f:
                state = json.load(f)
            repo_url = str((state.get("repo") or {}).get("url") or "")
            slug = parse_github_owner_repo(repo_url)
            if slug:
                return slug
        except (OSError, ValueError, TypeError):
            pass

    env_val = (env_repo or "").strip()
    if env_val:
        slug = parse_github_owner_repo(env_val)
        if slug:
            return slug
        cleaned = env_val.strip("/")
        if cleaned.endswith(".git"):
            cleaned = cleaned[:-4]
        if _SLUG_RE.match(cleaned):
            return cleaned

    return ""


def normalize_arch(machine: str) -> str:
    m = (machine or "").strip().lower()
    if m in ("x86_64", "amd64"):
        return "amd64"
    if m in ("aarch64", "arm64"):
        return "arm64"
    raise ValueError(f"unsupported architecture: {machine}")


def parse_checksums(text: str) -> dict[str, str]:
    out: dict[str, str] = {}
    for raw_line in (text or "").splitlines():
        line = raw_line.strip()
        if not line or line.startswith("#"):
            continue
        parts = line.split(None, 1)
        if len(parts) != 2:
            continue
        digest, fname = parts[0].strip(), parts[1].strip()
        if not _HEX64_RE.match(digest):
            continue
        if fname.startswith("*"):
            fname = fname[1:].strip()
        name = os.path.basename(fname)
        if name:
            out[name] = digest.lower()
    return out


def sha256_file(path: str) -> str:
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(65536), b""):
            h.update(chunk)
    return h.hexdigest()


def _build_opener() -> urllib.request.OpenerDirector:
    return urllib.request.build_opener(_StripAuthOnRedirect())


def _http_get_bytes(
    url: str,
    timeout: int = 30,
    token: str = "",
    accept: str = "*/*",
) -> bytes:
    headers = {
        "User-Agent": "vps-hub-release-bin/1.0",
        "Accept": accept,
    }
    if token:
        headers["Authorization"] = f"Bearer {token}"
    req = urllib.request.Request(url, headers=headers)
    opener = _build_opener()
    with opener.open(req, timeout=timeout) as resp:
        return resp.read()


def _http_download_to_file(
    url: str,
    dst_file,
    timeout: int = 30,
    token: str = "",
    accept: str = "application/octet-stream",
) -> str:
    headers = {
        "User-Agent": "vps-hub-release-bin/1.0",
        "Accept": accept,
    }
    if token:
        headers["Authorization"] = f"Bearer {token}"
    req = urllib.request.Request(url, headers=headers)
    opener = _build_opener()
    h = hashlib.sha256()
    with opener.open(req, timeout=timeout) as resp:
        while True:
            chunk = resp.read(65536)
            if not chunk:
                break
            h.update(chunk)
            dst_file.write(chunk)
    return h.hexdigest()


def _resolve_asset_urls(
    base_url: str,
    repo_slug: str,
    token: str,
    timeout: int,
) -> tuple[dict[str, str], str]:
    default_github = f"https://github.com/{repo_slug}/releases/latest/download" if repo_slug else ""
    if token and repo_slug and base_url == default_github:
        api_url = f"https://api.github.com/repos/{repo_slug}/releases/latest"
        raw = _http_get_bytes(
            api_url,
            timeout=timeout,
            token=token,
            accept="application/vnd.github+json",
        )
        rel = json.loads(raw.decode("utf-8"))
        assets = {}
        for item in rel.get("assets", []):
            name = item.get("name")
            url = item.get("url")
            if name and url:
                assets[name] = url
        return assets, "application/octet-stream"
    return {}, "*/*"


def ensure_release_binary(
    dst: str,
    arch: str,
    repo_slug: str,
    base_url: str = "",
    token: str = "",
    force: bool = False,
    verify_exec: bool = True,
    timeout: int = 30,
) -> dict[str, Any]:
    norm_arch = normalize_arch(arch)
    asset_name = f"{ASSET_PREFIX}{norm_arch}"

    effective_base = (base_url or os.environ.get("VPS_HUB_RELEASE_BASE_URL", "")).strip().rstrip("/")
    if not effective_base:
        if not repo_slug:
            raise ValueError("unable to resolve GitHub repository slug and no base_url provided")
        effective_base = f"https://github.com/{repo_slug}/releases/latest/download"

    api_assets, asset_accept = _resolve_asset_urls(effective_base, repo_slug, token, timeout)

    def url_for(name: str) -> tuple[str, str]:
        if api_assets:
            if name not in api_assets:
                raise RuntimeError(f"release asset not found: {name}")
            return api_assets[name], asset_accept
        return f"{effective_base}/{name}", "*/*"

    checksums_url, checksums_accept = url_for(CHECKSUMS_NAME)
    checksums_raw = _http_get_bytes(
        checksums_url,
        timeout=timeout,
        token=token,
        accept=checksums_accept,
    ).decode("utf-8", errors="replace")
    checksums = parse_checksums(checksums_raw)
    expected_sha256 = checksums.get(asset_name)
    if not expected_sha256:
        raise RuntimeError(f"checksum missing for {asset_name} in {CHECKSUMS_NAME}")

    meta = None
    try:
        meta_url, meta_accept = url_for(BUILD_META_NAME)
        meta_raw = _http_get_bytes(
            meta_url,
            timeout=timeout,
            token=token,
            accept=meta_accept,
        ).decode("utf-8", errors="replace")
        parsed_meta = json.loads(meta_raw)
        if isinstance(parsed_meta, dict):
            meta = parsed_meta
    except Exception:
        meta = None

    if os.path.isfile(dst) and not force:
        current_sha256 = sha256_file(dst)
        if current_sha256 == expected_sha256:
            return {
                "status": "up-to-date",
                "changed": False,
                "path": dst,
                "arch": norm_arch,
                "asset": asset_name,
                "sha256": current_sha256,
                "expected_sha256": expected_sha256,
                "repo_slug": repo_slug,
                "base_url": effective_base,
                "version_output": "",
                "meta": meta,
            }

    dst_abs = os.path.abspath(dst)
    dst_dir = os.path.dirname(dst_abs)
    os.makedirs(dst_dir, exist_ok=True)

    asset_url, dl_accept = url_for(asset_name)
    tmp_path = ""
    version_output = ""
    try:
        fd, tmp_path = tempfile.mkstemp(
            prefix=f".{os.path.basename(dst_abs)}.tmp.",
            dir=dst_dir,
        )
        with os.fdopen(fd, "wb") as tf:
            downloaded_sha256 = _http_download_to_file(
                asset_url,
                tf,
                timeout=timeout,
                token=token,
                accept=dl_accept,
            )

        if downloaded_sha256 != expected_sha256:
            raise RuntimeError(
                f"sha256 mismatch for {asset_name}: got {downloaded_sha256}, expected {expected_sha256}"
            )

        os.chmod(tmp_path, 0o755)

        if verify_exec:
            proc = subprocess.run(
                [tmp_path, "--version"],
                capture_output=True,
                text=True,
                timeout=min(timeout, 15),
            )
            if proc.returncode != 0:
                detail = (proc.stderr or proc.stdout or "").strip()
                raise RuntimeError(
                    f"binary verification failed (--version exited {proc.returncode}): {detail}"
                )
            version_output = proc.stdout.strip()

        os.replace(tmp_path, dst_abs)
        tmp_path = ""
    finally:
        if tmp_path and os.path.exists(tmp_path):
            try:
                os.remove(tmp_path)
            except OSError:
                pass

    return {
        "status": "updated",
        "changed": True,
        "path": dst,
        "arch": norm_arch,
        "asset": asset_name,
        "sha256": downloaded_sha256,
        "expected_sha256": expected_sha256,
        "repo_slug": repo_slug,
        "base_url": effective_base,
        "version_output": version_output,
        "meta": meta,
    }


def _cmd_update(args: argparse.Namespace) -> int:
    arch = args.arch or normalize_arch(platform.machine())
    repo_slug = args.repo or resolve_repo_slug(
        args.hub_dir,
        state_path=args.state_file,
        env_repo=os.environ.get("VPS_HUB_REPO", ""),
    )
    res = ensure_release_binary(
        dst=args.dst,
        arch=arch,
        repo_slug=repo_slug,
        base_url=args.base_url,
        token=args.token,
        force=args.force,
        verify_exec=not args.no_verify_exec,
        timeout=args.timeout,
    )
    if args.json:
        print(json.dumps(res, ensure_ascii=False))
    else:
        commit = ""
        if isinstance(res.get("meta"), dict) and res["meta"].get("short_commit"):
            commit = f" commit={res['meta']['short_commit']}"
        print(
            f"{res['asset']}: {res['status']} ({res['path']}, sha256={res['sha256'][:12]}{commit})"
        )
    return 0


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(description="vps-hub release binary manager")
    sub = parser.add_subparsers(dest="command", required=True)

    upd = sub.add_parser("update", help="Ensure prebuilt subd binary is up to date")
    upd.add_argument("--hub-dir", default=os.environ.get("VPS_HUB_DIR", "/opt/vps-hub"))
    upd.add_argument("--state-file", default=os.environ.get("VPS_HUB_STATE_FILE", "/etc/vps-hub/vps.json"))
    upd.add_argument("--dst", default="/usr/local/bin/subd")
    upd.add_argument("--arch", default="")
    upd.add_argument("--repo", default="")
    upd.add_argument("--base-url", default=os.environ.get("VPS_HUB_RELEASE_BASE_URL", ""))
    upd.add_argument("--token", default=os.environ.get("VPS_HUB_TOKEN", ""))
    upd.add_argument("--force", action="store_true")
    upd.add_argument("--no-verify-exec", action="store_true")
    upd.add_argument("--timeout", type=int, default=30)
    upd.add_argument("--json", action="store_true")
    upd.set_defaults(func=_cmd_update)
    return parser


def main(argv: list[str] | None = None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)
    try:
        return args.func(args)
    except Exception as exc:
        sys.stderr.write(f"[release_bin] error: {exc}\n")
        return 1


if __name__ == "__main__":
    sys.exit(main())
