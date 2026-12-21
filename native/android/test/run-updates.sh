#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
: "${JAVA_HOME:?Set JAVA_HOME to a JDK 17 installation}"
: "${ANDROID_SDK_ROOT:?Set ANDROID_SDK_ROOT to the Android SDK with cmdline-tools}"
gson=$(find "$ANDROID_SDK_ROOT/cmdline-tools" -name 'gson*.jar' -print -quit)
test -n "$gson"
out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT
"$JAVA_HOME/bin/javac" -encoding UTF-8 --release 8 -cp "$gson" -d "$out" \
    ../../test/android/stubs/JSONObject.java ../../test/android/stubs/JSONArray.java \
    src/com/codex666ai/suixing/SignedUpdate.java test/UpdateTest.java
"$JAVA_HOME/bin/java" -cp "$out:$gson" com.codex666ai.suixing.UpdateTest
