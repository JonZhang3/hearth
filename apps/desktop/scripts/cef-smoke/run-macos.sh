#!/bin/bash
# Runs the CEF browser check inside a copy of a packaged macOS app.
# Usage: run-macos.sh <Hearth.app> <cef-smoke binary>
# Set SIGNED=true when the app carries a Developer ID signature.
set -euo pipefail

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
app="$work/Hearth.app"
ditto "$1" "$app"
# Give the disposable probe its own application identity.
/usr/libexec/PlistBuddy -c "Set :CFBundleIdentifier dev.ifhearth.cef-smoke.$(uuidgen)" "$app/Contents/Info.plist"
main="$app/Contents/MacOS/$(/usr/libexec/PlistBuddy -c 'Print :CFBundleExecutable' "$app/Contents/Info.plist")"
install -m 755 "$2" "$main"
if [[ "${SIGNED:-}" != true ]]; then
  # The hardened runtime loads the CEF framework only when both carry the
  # same team, which an ad-hoc signature does not have.
  for helper in "$app/Contents/Frameworks/"*.app; do codesign --force --sign - "$helper"; done
fi
codesign --force --sign - "$app"
"$main"
