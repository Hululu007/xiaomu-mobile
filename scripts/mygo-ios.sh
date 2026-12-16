#!/bin/sh
set -eu
cd "$(dirname "$0")/.."

XCODE_XCCONFIG_FILE="$PWD/scripts/ios-device.xcconfig" mygo build -platform ios

version=$(plutil -extract version raw mygo.json)
display_name=$(plutil -extract displayName raw mygo.json)
cd dist/ios-arm64
ipa="xiaomu-$version.ipa"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
unzip -q "$ipa" -d "$work"
app="$work/Payload/Xiaomu.app"
test "$(plutil -extract CFBundleDisplayName raw "$app/Info.plist")" = "$display_name"
test "$(plutil -extract CFBundleName raw "$app/Info.plist")" = "$display_name"
test "$(plutil -extract CFBundleIdentifier raw "$app/Info.plist")" = dev.arixbit.xiaomu
test "$(plutil -extract CFBundleShortVersionString raw "$app/Info.plist")" = "$version"
test -z "$(find "$app" \( -name '*.mobileprovision' -o -name _CodeSignature -o -name '*.entitlements' \) -print)"

bridge="$app/Frameworks/Mobilempv.framework/Mobilempv"
for bin in "$app/Xiaomu" "$bridge" "$app/Frameworks/Libmpv.framework/Libmpv"; do
    test "$(xcrun lipo -archs "$bin")" = arm64
    xcrun vtool -show-build "$bin" | grep -E 'platform +IOS$'
    codesign -dv "$bin" 2>&1 | grep -F 'code object is not signed at all'
done
otool -l "$bridge" | grep -F 'path @executable_path/Frameworks '
shasum -a 256 "$ipa" > SHA256SUMS
shasum -a 256 -c SHA256SUMS
