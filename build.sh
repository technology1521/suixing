#!/bin/sh
# Run from the root of the independent Suixing project.
set -eu
out=${1:-dist}
site=${SUIXING_ORIGIN:-https://suixing.codex666ai.com}
if ! printf '%s\n' "$site" | LC_ALL=C grep -Exq 'https://[a-z0-9.-]+(:[0-9]{1,5})?'; then
    echo "SUIXING_ORIGIN 应为 HTTPS 域名，可带端口，不能带路径。" >&2
    exit 1
fi
mkdir -p "$out/downloads"
if [ -e "$out/web/updates.json" ]; then
    echo "输出目录已有签名更新清单，请使用新目录，避免混用不同版本。" >&2
    exit 1
fi
export CGO_ENABLED=0
GOOS=linux GOARCH=amd64 go build -buildvcs=false -trimpath -ldflags="-s -w" -o "$out/relay" ./cmd/relay
for system in linux windows; do
    extension=""
    gui=""
    if [ "$system" = windows ]; then extension=".exe"; gui="-H=windowsgui"; fi
    for arch in amd64 arm64; do
        GOOS="$system" GOARCH="$arch" go build -buildvcs=false -trimpath -ldflags="-s -w $gui -X main.defaultRelay=$site" \
            -o "$out/downloads/companion-$system-$arch$extension" ./cmd/companion
    done
done
cp -R web "$out/"
cp README.md QUICKSTART.txt LICENSE "$out/"
mkdir -p "$out/licenses"
install -m 0644 licenses/*.txt "$out/licenses/"
cp -R deploy "$out/"
if [ -n "${SUIXING_APK:-}" ]; then
    cp "$SUIXING_APK" "$out/downloads/Suixing.apk"
elif [ -f "$out/downloads/Suixing.apk" ]; then
    echo "已有 APK，请显式指定 SUIXING_APK 或使用新的输出目录。" >&2
    exit 1
fi
cd "$out/downloads"
sha256sum companion-* > SHA256SUMS
if [ -f Suixing.apk ]; then sha256sum Suixing.apk >> SHA256SUMS; fi
sha256sum -c SHA256SUMS
