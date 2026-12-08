#!/usr/bin/env python3
"""
vps-hub declarative JSON state manager & migration bundler.
Zero external dependencies (Python 3 stdlib only).
"""
import json
import os
import shutil
import subprocess
import sys
import tarfile
import tempfile
from datetime import datetime, timezone


def load_json(path):
    with open(path, "r", encoding="utf-8") as f:
        return json.load(f)


def atomic_write_json(path, data):
    os.makedirs(os.path.dirname(os.path.abspath(path)), exist_ok=True)
    if os.path.exists(path):
        bdir = os.path.join(os.path.dirname(os.path.abspath(path)), "backups")
        os.makedirs(bdir, exist_ok=True)
        ts = datetime.now(timezone.utc).strftime("%Y%m%d-%H%M%S")
        shutil.copy2(path, os.path.join(bdir, f"vps.json.{ts}.bak"))
        # Keep latest 20 backups
        baks = sorted(f for f in os.listdir(bdir) if f.startswith("vps.json."))
        for old in baks[:-20]:
            try:
                os.remove(os.path.join(bdir, old))
            except OSError:
                pass
    tmp = path + ".tmp"
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump(data, f, indent=2, ensure_ascii=False)
        f.write("\n")
    os.replace(tmp, path)


def coerce_value(raw, ftype):
    if ftype == "bool":
        return str(raw).strip().lower() in ("1", "true", "yes", "on")
    if ftype == "int":
        return int(str(raw).strip())
    if ftype == "list":
        if isinstance(raw, list):
            return raw
        return [x.strip() for x in str(raw).replace(",", "\n").splitlines() if x.strip()]
    return str(raw)


def main():
    if len(sys.argv) < 2:
        sys.exit(1)
    cmd = sys.argv[1]

    if cmd == "is-installed":
        state, pid = load_json(sys.argv[2]), sys.argv[3]
        sys.exit(0 if pid in state.get("installed", {}) else 1)

    elif cmd == "installed-ids":
        state = load_json(sys.argv[2])
        for pid in state.get("installed", {}).keys():
            print(pid)

    elif cmd == "repo-branch":
        state = load_json(sys.argv[2])
        print(state.get("repo", {}).get("branch", "main"))

    elif cmd == "manifest-field":
        m, field = load_json(sys.argv[2]), sys.argv[3]
        val = m.get(field, "")
        if isinstance(val, list):
            print(" ".join(str(x) for x in val))
        elif val is None:
            print("")
        else:
            print(val)

    elif cmd == "get-val":
        state_path, scope, key = sys.argv[2], sys.argv[3], sys.argv[4]
        default = sys.argv[5] if len(sys.argv) > 5 else ""
        state = load_json(state_path)
        if scope == "host":
            val = state.get("host", {}).get(key, default)
        else:
            val = state.get("installed", {}).get(scope, {}).get("config", {}).get(key, default)
        if isinstance(val, bool):
            print("true" if val else "false")
        elif isinstance(val, list):
            print("\n".join(str(x) for x in val))
        elif val is None:
            print(default)
        else:
            print(val)

    elif cmd == "ensure-plugin-config":
        state_path, manifest_path = sys.argv[2], sys.argv[3]
        state = load_json(state_path)
        m = load_json(manifest_path)
        pid = m["id"]
        inst = state.setdefault("installed", {})
        entry = inst.setdefault(pid, {
            "version": m.get("version", "1.0.0"),
            "type": m.get("type", "service"),
            "enabled": True,
            "config": {},
        })
        cfg = entry.setdefault("config", {})
        for field in m.get("config_schema", []):
            k = field["key"]
            if k not in cfg and "default" in field:
                cfg[k] = field["default"]
        atomic_write_json(state_path, state)

    elif cmd == "mark-installed":
        state_path, manifest_path = sys.argv[2], sys.argv[3]
        state = load_json(state_path)
        m = load_json(manifest_path)
        pid = m["id"]
        entry = state.setdefault("installed", {}).setdefault(pid, {"config": {}})
        entry["version"] = m.get("version", "1.0.0")
        entry["type"] = m.get("type", "service")
        entry["enabled"] = True
        entry["installed_at"] = datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
        atomic_write_json(state_path, state)

    elif cmd == "mark-removed":
        state_path, pid = sys.argv[2], sys.argv[3]
        state = load_json(state_path)
        state.get("installed", {}).pop(pid, None)
        atomic_write_json(state_path, state)

    elif cmd == "config-get":
        state = load_json(sys.argv[2])
        pid = sys.argv[3] if len(sys.argv) > 3 else ""
        if not pid:
            print(json.dumps(state, indent=2, ensure_ascii=False))
        elif pid == "host":
            print(json.dumps(state.get("host", {}), indent=2, ensure_ascii=False))
        else:
            print(json.dumps(state.get("installed", {}).get(pid, {}), indent=2, ensure_ascii=False))

    elif cmd == "config-set":
        state_path, scope, key, raw_val = sys.argv[2], sys.argv[3], sys.argv[4], sys.argv[5]
        state = load_json(state_path)
        if scope == "host":
            state.setdefault("host", {})[key] = raw_val
        else:
            entry = state.get("installed", {}).get(scope)
            if entry is None:
                sys.stderr.write(f"插件未安装: {scope}\n")
                sys.exit(1)
            # Infer type from existing value if present
            cur = entry.setdefault("config", {}).get(key)
            if isinstance(cur, bool):
                val = coerce_value(raw_val, "bool")
            elif isinstance(cur, int):
                val = coerce_value(raw_val, "int")
            elif isinstance(cur, list):
                val = coerce_value(raw_val, "list")
            else:
                val = raw_val
            entry["config"][key] = val
        atomic_write_json(state_path, state)

    elif cmd == "list":
        reg = load_json(sys.argv[2])
        state = load_json(sys.argv[3]) if os.path.exists(sys.argv[3]) else {}
        installed = state.get("installed", {})
        print(f"{'ID':<20} {'类型':<8} {'状态':<8} {'配套Web':<18} {'说明'}")
        print("-" * 88)
        for p in reg.get("plugins", []):
            pid = p["id"]
            st = "已安装" if pid in installed else "未安装"
            wp = p.get("web_plugin") or "-"
            print(f"{pid:<20} {p.get('type','service'):<8} {st:<8} {wp:<18} {p.get('description','')}")

    elif cmd == "status":
        state = load_json(sys.argv[2])
        plugins_dir = sys.argv[3]
        print(f"{'插件ID':<20} {'版本':<10} {'类型':<8} {'服务状态'}")
        print("-" * 64)
        for pid, entry in state.get("installed", {}).items():
            mpath = os.path.join(plugins_dir, pid, "plugin.json")
            svc_state = "ready"
            if os.path.exists(mpath):
                m = load_json(mpath)
                svcs = m.get("systemd_services") or ([m["systemd_service"]] if m.get("systemd_service") else [])
                if svcs:
                    parts = []
                    for s in svcs:
                        r = subprocess.run(["systemctl", "is-active", s], capture_output=True, text=True)
                        parts.append(f"{s}:{r.stdout.strip() or 'inactive'}")
                    svc_state = ", ".join(parts)
            print(f"{pid:<20} {entry.get('version','-'):<10} {entry.get('type','-'):<8} {svc_state}")

    elif cmd == "export-bundle":
        state_path, plugins_dir, out_tar = sys.argv[2], sys.argv[3], sys.argv[4]
        state = load_json(state_path)
        os.makedirs(os.path.dirname(os.path.abspath(out_tar)), exist_ok=True)
        with tarfile.open(out_tar, "w:gz") as tf:
            tf.add(state_path, arcname="vps.json")
            paths_to_pack = set()
            host = state.get("host", {})
            infra = state.get("infra", {})
            for extra_dir in [host.get("secrets_dir", ""), host.get("certs_dir", "")] + list(infra.get("extra_backup_paths", [])):
                if extra_dir and os.path.exists(extra_dir):
                    paths_to_pack.add(extra_dir)
            for pid in state.get("installed", {}).keys():
                mpath = os.path.join(plugins_dir, pid, "plugin.json")
                if os.path.exists(mpath):
                    m = load_json(mpath)
                    for bp in m.get("backup_paths", []):
                        if os.path.exists(bp):
                            paths_to_pack.add(bp)
            for p in sorted(paths_to_pack):
                tf.add(p, arcname="files/" + p.lstrip("/"))

    elif cmd == "restore-bundle":
        archive, state_path = sys.argv[2], sys.argv[3]
        with tempfile.TemporaryDirectory() as td:
            with tarfile.open(archive, "r:gz") as tf:
                tf.extractall(td)
            src_state = os.path.join(td, "vps.json")
            if not os.path.exists(src_state):
                sys.stderr.write("备份包缺少 vps.json\n")
                sys.exit(1)
            shutil.copy2(src_state, state_path)
            files_root = os.path.join(td, "files")
            if os.path.isdir(files_root):
                for root, _, files in os.walk(files_root):
                    for fn in files:
                        src = os.path.join(root, fn)
                        rel = os.path.relpath(src, files_root)
                        dst = os.path.join("/", rel)
                        os.makedirs(os.path.dirname(dst), exist_ok=True)
                        shutil.copy2(src, dst)

    elif cmd == "restore-order":
        state = load_json(sys.argv[2])
        plugins_dir = sys.argv[3]
        installed = list(state.get("installed", {}).keys())
        # Sort: subd-panel (single core) first, then service plugins, then web plugins
        def sort_key(pid):
            if pid == "subd-panel":
                return (0, pid)
            mpath = os.path.join(plugins_dir, pid, "plugin.json")
            ptype = "service"
            if os.path.exists(mpath):
                ptype = load_json(mpath).get("type", "service")
            return (1 if ptype != "web" else 2, pid)
        for pid in sorted(installed, key=sort_key):
            print(pid)

    else:
        sys.stderr.write(f"unknown command: {cmd}\n")
        sys.exit(1)


if __name__ == "__main__":
    main()
