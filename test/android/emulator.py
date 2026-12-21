#!/usr/bin/env python3
"""Run the real Android HTTPS, cryptography and storage implementation.

Usage: python3 test/android/emulator.py dist emulator-5554
Requires a dedicated booted emulator, Android SDK, JDK 17 and the Go build.
Uses a temporary package, test-only signing identity and local TLS fixture.
"""

from contextlib import ExitStack
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
from tempfile import TemporaryDirectory

from run import HERE, ROOT, SOURCES, child, start_fixture

PACKAGE = "com.codex666ai.suixing.probe"


def build(directory):
    module = directory / "probe/native/android"
    src = module / "src"
    src.mkdir(parents=True)
    for name in ["MobileClient", "WireVault", "WireHttp", "Wire", "DemoData"]:
        shutil.copy(SOURCES / (name + ".java"), src)
    shutil.copy(HERE / "DeviceTest.java", src)
    shutil.copy(ROOT / "native/android/build.sh", module)
    shutil.copy(ROOT / "LICENSE", directory / "probe")
    for folder in ["third_party", "assets"]:
        shutil.copytree(ROOT / "native/android" / folder, module / folder)
    (module / "res/values").mkdir(parents=True)
    (module / "res/values/strings.xml").write_text('<resources><string name="probe">Probe</string></resources>')
    (module / "AndroidManifest.xml").write_text(f"""<manifest xmlns:android="http://schemas.android.com/apk/res/android"
    package="{PACKAGE}" android:versionCode="1">
    <uses-sdk android:minSdkVersion="26" android:targetSdkVersion="35"/>
    <uses-permission android:name="android.permission.INTERNET"/>
    <application android:allowBackup="false" android:usesCleartextTraffic="false" />
    <instrumentation android:name="com.codex666ai.suixing.DeviceTest" android:targetPackage="{PACKAGE}"/>
</manifest>""")
    subprocess.run(["sh", "build.sh", directory], cwd=module, check=True,
                   env=dict(os.environ, SUIXING_SIGNING_DIR=str(directory / "ephemeral")),
                   stdout=subprocess.DEVNULL)


def run(dist, serial, base, stack):
    if not re.fullmatch("emulator-[0-9]+", serial):
        raise ValueError("Select a dedicated local emulator")
    adb = [str(Path(os.environ["ANDROID_SDK_ROOT"]) / "platform-tools/adb"), "-s", serial]

    def invoke(*args):
        return subprocess.check_output(adb + list(args), text=True, timeout=150).strip()

    def prepare():
        build(base)
        if invoke("shell", "getprop", "ro.kernel.qemu") != "1":
            raise RuntimeError("Expected an emulator")
        if invoke("shell", "pm", "list", "packages", PACKAGE):
            raise RuntimeError("Test package already exists")
        if "Success" not in invoke("install", str(base / "Suixing.apk")):
            raise RuntimeError("Test installation failed")
        stack.callback(invoke, "uninstall", PACKAGE)
        print("PASS installed isolated Android test package", flush=True)

    pin, info, proxy, origin, pc, code, _ = start_fixture(dist, base, stack, prepare)
    port = f"tcp:{proxy.server_port}"
    invoke("reverse", "--no-rebind", port, port)
    stack.callback(invoke, "reverse", "--remove", port)

    def instrument(phase, expected):
        args = ["shell", "am", "instrument", "-w", "-r", "-e", "origin", origin,
                "-e", "pin", pin, "-e", "phase", phase, "-e", "thread", info["thread"]]
        if phase == "pair":
            args.extend(["-e", "pair", code])
        args.append(PACKAGE + "/com.codex666ai.suixing.DeviceTest")
        process, read = child(stack, adb + args, os.environ.copy(), base, stderr=subprocess.STDOUT)
        while True:
            line = read(155)
            confirmation = re.fullmatch(r"INSTRUMENTATION_STATUS: confirm=(\d{6})", line)
            if confirmation:
                pc.stdin.write(confirmation[1] + "\n")
                pc.stdin.flush()
            elif line == "INSTRUMENTATION_RESULT: verified=" + expected:
                break
            elif line.startswith("INSTRUMENTATION_RESULT: failed="):
                raise AssertionError(line)
            elif line.startswith(("INSTRUMENTATION_CODE:", "INSTRUMENTATION_FAILED:")):
                raise AssertionError("Instrumentation failed in " + phase)
        if process.wait(40):
            raise AssertionError("Test process failed")

    instrument("pair", "pair")
    print("PASS Android TLS pin verification, device pairing and AndroidKeyStore write", flush=True)
    instrument("restore", "revoke")
    pc.wait(10)
    proof = Path(info["project"]) / "mobile-proof.txt"
    if proxy.bad_frame or len(proxy.identities) != 1 or proof.read_text().strip() != "phone-to-computer":
        raise AssertionError("Encrypted file task failed")
    print("PASS new Android process restored keys, read the thread, wrote test file via Codex and unpaired")


if __name__ == "__main__":
    with TemporaryDirectory(prefix="suixing-device-") as tmp, ExitStack() as stack:
        run(Path(sys.argv[1]).resolve(), sys.argv[2], Path(tmp), stack)
