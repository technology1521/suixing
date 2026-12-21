"""Sign a complete Suixing release offline, with a key outside the checkout."""
import argparse
import base64
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import xml.etree.ElementTree as ET
import zipfile

ROOT = Path(__file__).resolve().parents[1]
PUBLIC = ROOT / "internal/update/update-public.der"
APK = "Suixing.apk"
NAMES = [f"companion-{system}-{arch}{suffix}"
         for system, suffix in (("linux", ""), ("windows", ".exe"))
         for arch in ("amd64", "arm64")] + [APK]


def require(ok, hint):
    if not ok:
        raise SystemExit(hint)


def encode(value):
    return json.dumps(value, ensure_ascii=False, separators=(",", ":"), sort_keys=True).encode()


def release(dist, notes):
    files = dist / "downloads"
    android = "{http://schemas.android.com/apk/res/android}"
    manifest = ET.parse(ROOT / "native/android/AndroidManifest.xml").getroot()
    version = manifest.attrib[android + "versionName"]
    build = int(manifest.attrib[android + "versionCode"])
    source = (ROOT / "internal/update/update.go").read_text(encoding="utf-8").splitlines()
    require(f'const Version = "{version}"' in source and f"const Build = {build}" in source,
            "Android and connector versions must match")
    require(re.fullmatch(r"(0|[1-9]\d{0,7})(\.(0|[1-9]\d{0,7})){2}", version)
            and all(int(n) < 1 << 24 for n in version.split(".")) and 0 < build < 1 << 31,
            "Invalid version or build number")
    require(0 < len(notes.encode()) <= 4096, "Invalid release notes")
    public = PUBLIC.read_bytes()
    require(public == (ROOT / "native/android/assets/update-public.der").read_bytes(),
            "Android and connector update keys differ")
    with zipfile.ZipFile(files / APK) as apk:
        require(apk.read("assets/update-public.der") == public and apk.testzip() is None,
                "APK update key or ZIP integrity mismatch")
    entries = {}
    for name in NAMES:
        path = files / name
        limit = (64 if name == APK else 96) << 20
        require(path.is_file() and not path.is_symlink() and 0 < path.stat().st_size <= limit, name)
        data = path.read_bytes()
        if name != APK:
            require(public in data and version.encode() in data, "Wrong connector key or version in " + name)
        entries[name] = {"size": len(data), "sha256": hashlib.sha256(data).hexdigest()}
    sums = [info["sha256"] + "  " + name for name, info in entries.items()]
    require(sorted(sums) == sorted((files / "SHA256SUMS").read_text().splitlines()),
            "Rebuild SHA256SUMS before signing")
    return encode(dict(version=version, build=build, notes=notes, files=entries))


def main():
    args = argparse.ArgumentParser()
    args.add_argument("dist", type=Path)
    args.add_argument("--key", required=True, type=Path)
    args.add_argument("--notes", required=True)
    opt = args.parse_args()
    key = opt.key.resolve(strict=True)
    dist = opt.dist.resolve(strict=True)
    require(ROOT not in key.parents and dist not in key.parents and key.is_file(),
            "Use a private signing file outside the checkout and release directory")
    require(key.stat().st_mode & 0o077 == 0, "Restrict signing file permissions first")
    payload = release(dist, opt.notes.strip())
    signature = subprocess.check_output(["openssl", "dgst", "-sha256", "-sign", key], input=payload)
    with tempfile.TemporaryDirectory() as tmp:
        public = Path(tmp) / "public.pem"
        signed = Path(tmp) / "signature"
        signed.write_bytes(signature)
        subprocess.run(["openssl", "pkey", "-pubin", "-inform", "DER", "-in", PUBLIC,
                        "-pubout", "-out", public], check=True)
        subprocess.run(["openssl", "dgst", "-sha256", "-verify", public, "-signature", signed],
                       input=payload, check=True)
    envelope = encode({k: base64.b64encode(v).decode("ascii")
                       for k, v in (("payload", payload), ("signature", signature))})
    target = dist / "web/updates.json"
    with tempfile.NamedTemporaryFile(dir=target.parent, delete=False) as f:
        try:
            f.write(envelope + b"\n")
            f.flush()
            os.fsync(f.fileno())
            os.fchmod(f.fileno(), 0o644)
            os.replace(f.name, target)
        finally:
            Path(f.name).unlink(missing_ok=True)
    print("Signed", target, "version", json.loads(payload)["version"])


if __name__ == "__main__":
    main()
