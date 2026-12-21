#!/bin/sh
# Offline build. Use a private signing directory outside this repository.
set -eu
cd "$(dirname "$0")"
: "${JAVA_HOME:?Set JAVA_HOME to a JDK 17 installation}"
: "${ANDROID_SDK_ROOT:?Set ANDROID_SDK_ROOT to the Android SDK}"
: "${SUIXING_SIGNING_DIR:?Set SUIXING_SIGNING_DIR to a private directory outside the repository}"
export PATH="$JAVA_HOME/bin:$PATH"
bt="$ANDROID_SDK_ROOT/build-tools/35.0.0"
jar="$ANDROID_SDK_ROOT/platforms/android-35/android.jar"
zxing=third_party/core-3.5.3.jar
sha256sum --check third_party/SHA256SUMS
test -s assets/update-public.der || { echo "Missing OTA verification key." >&2; exit 2; }
out=${1:-build}
mkdir -p "$out"
work=$(mktemp -d "$out/.apk-build.XXXXXXXX")
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/classes" "$work/dex" "$work/gen"
cp -R assets "$work/assets"
cp ../../LICENSE "$work/assets/Suixing-LICENSE.txt"
"$bt/aapt2" compile --dir res -o "$work/res.zip"
"$bt/aapt2" link --manifest AndroidManifest.xml -I "$jar" -A "$work/assets" -o "$work/base.apk" --java "$work/gen" "$work/res.zip"
find src "$work/gen" -name '*.java' -print > "$work/sources"
javac -encoding UTF-8 -source 8 -target 8 -bootclasspath "$jar:$bt/core-lambda-stubs.jar" -classpath "$zxing" -d "$work/classes" @"$work/sources"
jar --create --file "$work/code.jar" -C "$work/classes" .
"$bt/d8" --release --min-api 26 --lib "$jar" --output "$work/dex" "$work/code.jar" "$zxing"
zip -qj "$work/base.apk" "$work/dex/classes.dex"
"$bt/zipalign" -f 4 "$work/base.apk" "$work/aligned.apk"
(
    umask 077
    dir="$SUIXING_SIGNING_DIR"
    mkdir -p "$dir"
    case "$(realpath "$dir")/" in
        "$(realpath ../..)/"*) echo "Use a signing directory outside the checkout." >&2; exit 2 ;;
    esac
    if [ ! -e "$dir/suixing.p12" ]; then
        if [ ! -e "$dir/pass" ]; then openssl rand -hex 32 > "$dir/pass"; fi
        keytool -genkeypair -storetype PKCS12 -keystore "$dir/suixing.p12" -alias suixing \
          -storepass:file "$dir/pass" -keyalg RSA -keysize 3072 -validity 10000 \
          -dname 'CN=Suixing Android, OU=Mobile'
    fi
    "$bt/apksigner" sign --ks "$dir/suixing.p12" --ks-key-alias suixing --ks-pass "file:$dir/pass" \
      --v4-signing-enabled false --out "$work/Suixing.apk" "$work/aligned.apk"
)
"$bt/apksigner" verify --verbose --print-certs "$work/Suixing.apk"
"$bt/zipalign" -c 4 "$work/Suixing.apk"
chmod 644 "$work/Suixing.apk"
mv "$work/Suixing.apk" "$out/Suixing.apk"
sha256sum "$out/Suixing.apk"
