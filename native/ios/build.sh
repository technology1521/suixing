#!/bin/bash
# Xcode 16+, macOS. Never installs, uploads, or publishes the App.
set -euo pipefail
cd "$(dirname "$0")"
if ! command -v xcodebuild >/dev/null || ! command -v xcrun >/dev/null; then
    echo "请在安装完整版 Xcode 的 Mac 上运行。" >&2
    exit 1
fi
mode="${1:-simulator}"
out="$PWD/build"
mkdir -p "$out"
project=(-project Suixing.xcodeproj -scheme Suixing -derivedDataPath "$out/DerivedData")
case "$mode" in
    check)
        MACOSX_DEPLOYMENT_TARGET=13.0 xcrun --sdk macosx swiftc -swift-version 5 -parse-as-library \
            Suixing/{Protocol,Security,Relay,Demo}.swift Tests/Interop.swift \
            -o "$out/Interop"
        "$out/Interop"
        ;;
    simulator)
        xcodebuild "${project[@]}" -configuration Debug \
            -destination 'generic/platform=iOS Simulator' CODE_SIGNING_ALLOWED=NO build
        echo "$out/DerivedData/Build/Products/Debug-iphonesimulator/Suixing.app"
        ;;
    archive)
        : "${TEAM_ID:?请先配置开发团队 TEAM_ID}"
        bundle="${BUNDLE_ID:-app.suixing.mobile}"
        args=()
        if [[ "${ALLOW_PROVISIONING:-0}" == 1 ]]; then args+=(-allowProvisioningUpdates); fi
        xcodebuild "${project[@]}" -configuration Release \
            -destination 'generic/platform=iOS' -archivePath "$out/Suixing.xcarchive" \
            DEVELOPMENT_TEAM="$TEAM_ID" PRODUCT_BUNDLE_IDENTIFIER="$bundle" \
            ${args[@]+"${args[@]}"} archive
        echo "$out/Suixing.xcarchive"
        ;;
    export)
        : "${TEAM_ID:?请先配置开发团队 TEAM_ID}"
        method="${EXPORT_METHOD:-debugging}"
        case "$method" in
            debugging|release-testing|app-store-connect) ;;
            *) echo "不支持该导出方式" >&2; exit 2 ;;
        esac
        if [[ ! "$TEAM_ID" =~ ^[A-Z0-9]{10}$ ]]; then echo "开发团队 ID 无效" >&2; exit 2; fi
        if [[ ! -d "$out/Suixing.xcarchive" ]]; then echo "请先运行 archive" >&2; exit 2; fi
        args=()
        if [[ "${ALLOW_PROVISIONING:-0}" == 1 ]]; then args+=(-allowProvisioningUpdates); fi
        cat > "$out/ExportOptions.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
    <key>method</key><string>$method</string>
    <key>teamID</key><string>$TEAM_ID</string>
    <key>signingStyle</key><string>automatic</string>
    <key>destination</key><string>export</string>
    <key>manageAppVersionAndBuildNumber</key><false/>
</dict></plist>
PLIST
        xcodebuild -exportArchive -archivePath "$out/Suixing.xcarchive" \
            -exportPath "$out/export" -exportOptionsPlist "$out/ExportOptions.plist" \
            ${args[@]+"${args[@]}"}
        echo "$out/export"
        ;;
    *) echo "用法 ./build.sh check|simulator|archive|export" >&2; exit 2 ;;
esac
