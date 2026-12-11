#!/usr/bin/env bash
set -euo pipefail

mode="${1:-run}"
case "$mode" in
  run|--package|--install|--verify|--debug|--logs|--telemetry) ;;
  *) echo "usage: $0 [run|--package|--install|--verify|--debug|--logs|--telemetry]" >&2; exit 2 ;;
esac

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"
mkdir -p dist

aircat_certificate="$HOME/Apple AirCat证书"
aircat_keychain="$aircat_certificate/AirCat.keychain-db"

unlock_aircat_certificate() {
  if [[ ! -f "$aircat_keychain" || ! -f "$aircat_certificate/password" ]]; then
    echo "找不到 AirCat 签名证书：$aircat_certificate" >&2
    exit 1
  fi
  security unlock-keychain -p "$(cat "$aircat_certificate/password")" "$aircat_keychain"
}

sign_with_aircat() {
  /usr/bin/codesign -f -s AirCat --keychain "$aircat_keychain" -o runtime "$@"
}
stage="$(mktemp -d "$root/dist/.aircat-build.XXXXXX")"
trap '/bin/rm -rf -- "$stage"' EXIT

if [[ ! -x desktop/node_modules/.bin/tauri ]]; then
  npm --prefix desktop ci
fi

binaries="$root/desktop/src-tauri/binaries"
mkdir -p "$binaries"
build_core() {
  local goarch="$1" target="$2"
  GOOS=darwin GOARCH="$goarch" CGO_ENABLED=1 MACOSX_DEPLOYMENT_TARGET=14.0 \
    CGO_CFLAGS="${CGO_CFLAGS:--O2 -g} -mmacosx-version-min=14.0" \
    CGO_LDFLAGS="${CGO_LDFLAGS:--O2 -g} -mmacosx-version-min=14.0" \
    go build -trimpath -o "$binaries/aircat-$target-apple-darwin" .
}
unlock_aircat_certificate
build_core arm64 aarch64
build_core amd64 x86_64
sign_with_aircat -i aircat "$binaries/aircat-aarch64-apple-darwin"
sign_with_aircat -i aircat "$binaries/aircat-x86_64-apple-darwin"
xcrun lipo -create "$binaries/aircat-aarch64-apple-darwin" "$binaries/aircat-x86_64-apple-darwin" \
  -output "$binaries/aircat-universal-apple-darwin"
chmod +x "$binaries/aircat-universal-apple-darwin"
sign_with_aircat -i aircat "$binaries/aircat-universal-apple-darwin"

export CARGO_TARGET_DIR="$root/desktop/src-tauri/target"
npm --prefix desktop run tauri -- build --target universal-apple-darwin --bundles app --ci
built="$CARGO_TARGET_DIR/universal-apple-darwin/release/bundle/macos/AirCat.app"
# The sidecar identifier has to stay "aircat". The certificate leaf then stays
# the same across rebuilds, so the login keychain can keep allowing it.
sign_with_aircat -i aircat "$built/Contents/MacOS/aircat"
sign_with_aircat --preserve-metadata=identifier,entitlements,flags "$built/Contents/MacOS/AirCatDesktop"
/usr/bin/codesign -f -s AirCat --keychain "$aircat_keychain" \
  --preserve-metadata=identifier,entitlements,flags "$built"
/usr/bin/ditto "$built" "$stage/AirCat.app"
/usr/bin/codesign --verify --deep --strict "$stage/AirCat.app"

replace_bundle() {
  local source="$1" destination="$2" backup="$3"
  if [[ -e "$destination" ]]; then
    if [[ "$(/usr/bin/plutil -extract CFBundleIdentifier raw "$destination/Contents/Info.plist" 2>/dev/null)" != "com.aircat.desktop" ]]; then
      echo "Existing app is not an AirCat desktop bundle: $destination" >&2
      return 1
    fi
    mv "$destination" "$backup"
  fi
  if ! mv "$source" "$destination"; then
    if [[ -e "$backup" ]]; then mv "$backup" "$destination"; fi
    return 1
  fi
}

bundle="$root/dist/AirCat.app"
replace_bundle "$stage/AirCat.app" "$bundle" "$stage/previous-dist.app"
printf '%s\n' "$bundle"
if [[ "$mode" == --package ]]; then exit; fi

# Stop only the desktop frontend. The existing AirCat LaunchAgent is independent.
/usr/bin/pkill -x AirCatDesktop >/dev/null 2>&1 || true
if [[ "$mode" == --install ]]; then
  mkdir -p "$HOME/Applications"
  install_stage="$(mktemp -d "$HOME/Applications/.aircat-install.XXXXXX")"
  trap '/bin/rm -rf -- "$stage" "$install_stage"' EXIT
  /usr/bin/ditto "$bundle" "$install_stage/AirCat.app"
  bundle="$HOME/Applications/AirCat.app"
  replace_bundle "$install_stage/AirCat.app" "$bundle" "$install_stage/previous.app"
  printf '%s\n' "$bundle"
fi

/usr/bin/open -n "$bundle"
case "$mode" in
  --verify)
    for attempt in 1 2 3 4 5; do
      if /usr/bin/pgrep -x AirCatDesktop >/dev/null; then exit; fi
      sleep 1
    done
    echo 'AirCat desktop process did not launch.' >&2
    exit 1 ;;
  --debug) xcrun lldb -n AirCatDesktop ;;
  --logs) /usr/bin/log stream --info --style compact --predicate 'process == "AirCatDesktop"' ;;
  --telemetry) /usr/bin/log stream --info --style compact --predicate 'subsystem == "com.aircat.desktop"' ;;
esac
