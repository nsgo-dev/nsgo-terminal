#!/usr/bin/env bash
# Build one mobile or web release asset in isolation. The output directory receives only the verified archive.
set -euo pipefail

target=${1:?expected android_arm64, ios or web}
out=${2:?expected output directory}
version=${3:-}
case "$target" in
  android_arm64|ios|web) ;;
  *) echo "Unknown client target: $target" >&2; exit 2 ;;
esac
if [[ -n "$version" && ! "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "Invalid client version: $version" >&2
  exit 2
fi

work=$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/weft-client.XXXXXXXX")
[[ "$work" = /* ]] || work="$PWD/$work"
trap 'rm -rf "$work"' EXIT
args=(-target "$target" -channel none -open=false -output "$work/dist" -build-number "${GITHUB_RUN_NUMBER:-1}")
if [[ -n "$version" ]]; then
  args+=(-version "$version")
fi
case "$target" in
  android_arm64)
    if [[ -n "${WEFT_ANDROID_KEYSTORE:-}" ]]; then
      keystore=$WEFT_ANDROID_KEYSTORE
      [[ "$keystore" = /* ]] || keystore="$PWD/$keystore"
      args+=(-keystore "$keystore")
      if [[ -n "${WEFT_ANDROID_KEY_ALIAS:-}" ]]; then
        args+=(-key-alias "$WEFT_ANDROID_KEY_ALIAS")
      fi
    fi
    ;;
  ios)
    if [[ -n "${WEFT_IOS_PROFILE:-}" ]]; then
      profile=$WEFT_IOS_PROFILE
      [[ "$profile" = /* ]] || profile="$PWD/$profile"
      args+=(-profile "$profile")
    fi
    ;;
esac

(cd "$(dirname "$0")/../apps/terminal" && go tool nsgo build "${args[@]}")
shopt -s nullglob
case "$target" in
  android_arm64) packages=("$work"/dist/releases/*-android-arm64.apk) ;;
  ios) packages=("$work"/dist/releases/*-ios.ipa) ;;
  web) packages=("$work"/dist/releases/*-web.zip) ;;
esac
if [[ ${#packages[@]} != 1 ]]; then
  echo "Expected one $target package, found ${#packages[@]}" >&2
  exit 1
fi

file=${packages[0]}
name=${file##*/}
unzip -tq "$file"
unzip -Z1 "$file" > "$work/entries"
case "$target" in
  android_arm64)
    grep -Fxq 'lib/arm64-v8a/libnsgo.so' "$work/entries"
    grep -Fxq 'lib/arm64-v8a/libghostty-vt.so' "$work/entries"
    sdk=${ANDROID_HOME:-${ANDROID_SDK_ROOT:-}}
    tools=("${sdk:?set ANDROID_HOME}/build-tools/"*/apksigner)
    if [[ ${#tools[@]} == 0 ]]; then
      echo 'Install Android SDK build-tools to verify the APK' >&2
      exit 1
    fi
    signer=${tools[${#tools[@]}-1]}
    "$signer" verify --verbose "$file"
    aapt="${signer%/*}/aapt"
    if [[ ! -x "$aapt" ]]; then
      aapt="${signer%/*}/aapt2"
    fi
    "$aapt" dump badging "$file" > "$work/badging"
    grep -Fq "package: name='dev.nsgo.weft'" "$work/badging"
    if [[ -z "${WEFT_ANDROID_KEYSTORE:-}" ]]; then
      name=${name%.apk}-debug-signed.apk
      echo "Using a per-build debug key. Updates require a stable release keystore." >&2
    fi
    ;;
  ios)
    grep -Fxq 'Payload/Weft.app/Weft' "$work/entries"
    unzip -q "$file" -d "$work/ios"
    app="$work/ios/Payload/Weft.app"
    test "$(plutil -extract CFBundleIdentifier raw "$app/Info.plist")" = dev.nsgo.weft
    lipo "$app/Weft" -verify_arch arm64
    if [[ -n "${WEFT_IOS_PROFILE:-}" ]]; then
      test -s "$app/embedded.mobileprovision"
      codesign --verify --deep --strict "$app"
    else
      test ! -e "$app/embedded.mobileprovision"
      name=${name%.ipa}-unsigned.ipa
      echo "No provisioning profile. The IPA requires signing before device installation." >&2
    fi
    ;;
  web)
    grep -Fxq 'index.html' "$work/entries"
    grep -Eq '^app[.][a-zA-Z0-9]+[.]wasm$' "$work/entries"
    ;;
esac

mkdir -p "$out"
cp "$file" "$out/$name"
echo "Verified $name"
