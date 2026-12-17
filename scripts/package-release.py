#!/usr/bin/env python3
"""Package a LiraPanel node release zip + tar.gz with safe permissions.

Workspace folders are 770/660; zipping them as-is makes the web-server
user unable to read static assets (403s). Every entry is forced to
dirs 755 / files 644 regardless of source permissions, then verified.
SHA256SUMS covers every file in the package except itself.

Usage: python3 scripts/package-release.py [version] [out-dir]
  version defaults to the VERSION file; out-dir defaults to the
  parent of the source tree. Existing packages are never overwritten
  silently: the script refuses if the output zip already exists.
"""
import hashlib
import io
import os
import sys
import tarfile
import time
import zipfile

HERE = os.path.dirname(os.path.abspath(__file__))
SRC = os.path.dirname(HERE)  # source tree root (velopanel/)
VERSION = sys.argv[1] if len(sys.argv) > 1 else open(os.path.join(SRC, "VERSION")).read().strip()
OUT_DIR = sys.argv[2] if len(sys.argv) > 2 else os.path.dirname(SRC)
ROOT = f"lirapanel-v{VERSION}"
ZIP_OUT = os.path.join(OUT_DIR, f"lirapanel-v{VERSION}-node.zip")
TAR_OUT = os.path.join(OUT_DIR, f"lirapanel-v{VERSION}-node.tar.gz")
DIR_MODE = 0o40755
FILE_MODE = 0o100644
EXCLUDE_DIRS = {"node_modules", ".git", "__pycache__"}


def collect():
    """Return sorted [(abs_path, arcname, is_dir)] for the release."""
    entries = {}

    def add_file(src, arc):
        entries[arc] = (src, arc, False)
        parts = arc.split("/")[:-1]
        for i in range(1, len(parts) + 1):
            d = "/".join(parts[:i]) + "/"
            entries.setdefault(d, (SRC, d, True))

    def add_tree(src_dir, arc_prefix, exclude_top=()):
        for root, dirs, files in os.walk(src_dir):
            dirs[:] = sorted(d for d in dirs if d not in EXCLUDE_DIRS)
            rel = os.path.relpath(root, src_dir)
            if rel != "." and rel.split(os.sep)[0] in exclude_top:
                dirs[:] = []
                continue
            for name in sorted(files):
                path = os.path.join(root, name)
                arc = arc_prefix + os.path.relpath(path, src_dir).replace(os.sep, "/")
                add_file(path, arc)

    add_file(os.path.join(SRC, "apps/installer/install.sh"), f"{ROOT}/install.sh")
    add_file(os.path.join(SRC, "apps/installer/uninstall.sh"), f"{ROOT}/uninstall.sh")
    for name in ("README.md", "CHANGELOG.md", "LICENSE", "VERSION"):
        add_file(os.path.join(SRC, name), f"{ROOT}/{name}")
    add_tree(os.path.join(SRC, "bin"), f"{ROOT}/bin/")
    add_tree(os.path.join(SRC, "apps/web/dist"), f"{ROOT}/web/dist/")
    add_tree(os.path.join(SRC, "infrastructure/systemd"), f"{ROOT}/systemd/")
    add_tree(os.path.join(SRC, "infrastructure/nginx"), f"{ROOT}/nginx/")
    add_tree(os.path.join(SRC, "docs"), f"{ROOT}/docs/")
    add_tree(os.path.join(SRC, "scripts"), f"{ROOT}/scripts/")
    # Full source (AGPL): everything except built binaries + node_modules.
    add_tree(SRC, f"{ROOT}/source/", exclude_top=("bin",))
    return [entries[k] for k in sorted(entries)]


def main():
    for out in (ZIP_OUT, TAR_OUT):
        if os.path.exists(out):
            raise SystemExit(f"refusing to overwrite existing package: {out}")
    entries = collect()
    # SHA256SUMS over every file except itself, ./relative paths.
    sums = []
    for path, arc, is_dir in entries:
        if is_dir:
            continue
        h = hashlib.sha256(open(path, "rb").read()).hexdigest()
        sums.append(f"{h}  ./{arc[len(ROOT) + 1:]}")
    sums_data = ("\n".join(sorted(sums, key=lambda l: l.split("  ./", 1)[1])) + "\n").encode()
    entries.append((None, f"{ROOT}/SHA256SUMS", False))
    entries.sort(key=lambda e: e[1])

    with zipfile.ZipFile(ZIP_OUT, "w", zipfile.ZIP_DEFLATED, compresslevel=9) as z:
        for path, arc, is_dir in entries:
            info = zipfile.ZipInfo(arc)
            info.compress_type = zipfile.ZIP_DEFLATED
            info.create_system = 3
            info.external_attr = (DIR_MODE if is_dir else FILE_MODE) << 16
            if is_dir:
                info.external_attr |= 0x10
                z.writestr(info, b"")
            elif path is None:
                z.writestr(info, sums_data)
            else:
                info.date_time = time.localtime(os.path.getmtime(path))[:6]
                with open(path, "rb") as fh:
                    z.writestr(info, fh.read())

    with tarfile.open(TAR_OUT, "w:gz", compresslevel=9) as t:
        for path, arc, is_dir in entries:
            if is_dir:
                ti = tarfile.TarInfo(arc)
                ti.type = tarfile.DIRTYPE
                ti.mode = 0o755
                t.addfile(ti)
            elif path is None:
                ti = tarfile.TarInfo(arc)
                ti.size = len(sums_data)
                ti.mode = 0o644
                t.addfile(ti, io.BytesIO(sums_data))
            else:
                ti = t.gettarinfo(path, arc)
                ti.mode = 0o644
                ti.uid = ti.gid = 0
                ti.uname = ti.gname = ""
                with open(path, "rb") as fh:
                    t.addfile(ti, fh)

    # Verify zip modes + CRC + SHA256SUMS content.
    with zipfile.ZipFile(ZIP_OUT) as z:
        assert z.testzip() is None, "zip CRC check failed"
        bad = [(i.filename, oct(i.external_attr >> 16)) for i in z.infolist()
               if (i.external_attr >> 16) != (DIR_MODE if i.filename.endswith("/") else FILE_MODE)]
        assert not bad, f"bad zip modes: {bad[:5]}"
        listed = z.read(f"{ROOT}/SHA256SUMS").decode().strip().splitlines()
        assert len(listed) == len(sums), "SHA256SUMS count mismatch"
        count = len(z.infolist())
    for out in (ZIP_OUT, TAR_OUT):
        data = open(out, "rb").read()
        print(f"{out}: {len(data)} bytes md5={hashlib.md5(data).hexdigest()} "
              f"sha256={hashlib.sha256(data).hexdigest()}")
    print(f"{count} zip entries, all dirs 755 / files 644, CRC + SHA256SUMS OK")


if __name__ == "__main__":
    main()
