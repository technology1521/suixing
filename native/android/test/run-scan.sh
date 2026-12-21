#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
: "${JAVA_HOME:?Set JAVA_HOME to a JDK 17 installation}"
: "${ANDROID_SDK_ROOT:?Set ANDROID_SDK_ROOT to the Android SDK}"
mkdir -p build
out=$(mktemp -d build/.scan-check.XXXXXXXX)
trap 'rm -rf "$out"' EXIT
sha256sum --check third_party/SHA256SUMS
classpath="$ANDROID_SDK_ROOT/platforms/android-35/android.jar:third_party/core-3.5.3.jar"
find src -name '*.java' -print > "$out/sources"
"$JAVA_HOME/bin/javac" -encoding UTF-8 --release 8 -cp "$classpath" -d "$out" @"$out/sources" test/ScanTest.java
"$JAVA_HOME/bin/java" -cp "$out:$classpath" com.codex666ai.suixing.ScanTest
