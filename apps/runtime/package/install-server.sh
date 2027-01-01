#!/bin/sh
# Installs Hearth on a Linux computer without a desktop, for the user who runs
# this, and starts it as a service of that user. Running it again updates Hearth.
#
#   install-server.sh [--no-service | --uninstall]
#
# Projects, chats and accounts are kept by an update and by --uninstall.
set -eu

# The release fills this in.
repository=@REPOSITORY@
base=${HEARTH_DOWNLOAD_URL:-https://github.com/$repository/releases/latest/download}
directory=${XDG_DATA_HOME:-$HOME/.local/share}/hearth-server
link=$HOME/.local/bin/hearth

fail() {
  echo "$*" >&2
  exit 1
}

service=yes
case "${1:-}" in
  '') ;;
  --no-service) service=no ;;
  --uninstall)
    if [ -e "$directory/hearth" ]; then
      "$directory/hearth" service uninstall 2>/dev/null || "$directory/hearth" stop 2>/dev/null || true
      rm -rf "$directory"
    fi
    if [ "$(readlink "$link" || true)" = "$directory/hearth" ]; then rm "$link"; fi
    echo "Hearth is uninstalled. Projects and chats are kept in $HOME/.hearth."
    exit 0
    ;;
  *) fail "usage: install-server.sh [--no-service | --uninstall]" ;;
esac

[ "$(uname -s)" = Linux ] || fail "This installs Hearth on Linux only. For macOS and Windows, use the desktop app."
[ -z "${SUDO_USER:-}" ] || fail "Run this without sudo: Hearth runs as the user who owns the projects."
case "$(uname -m)" in
  x86_64 | amd64) archive=hearth-server-linux-amd64.tar.gz ;;
  aarch64 | arm64) archive=hearth-server-linux-arm64.tar.gz ;;
  *) fail "There is no Hearth for the processor $(uname -m)." ;;
esac

mkdir -p "$(dirname "$directory")" "$(dirname "$link")"
# On the same file system as the destination, so that moving it cannot stop halfway.
work=$(mktemp -d "$directory.XXXXXX")
trap 'rm -rf "$work"' EXIT
trap 'exit 1' HUP INT TERM

echo "Downloading Hearth..."
for file in "$archive" SHA256SUMS; do
  if command -v curl >/dev/null; then
    curl -fsSL --retry 3 -o "$work/$file" "$base/$file"
  elif command -v wget >/dev/null; then
    wget -q -O "$work/$file" "$base/$file"
  else
    fail "Install curl or wget first."
  fi
done
(cd "$work" && grep "  $archive\$" SHA256SUMS | sha256sum -c - >/dev/null) || fail "The download is damaged. Try again."
tar -xzf "$work/$archive" -C "$work"
"$work/hearth-server/hearth" version >/dev/null || fail "This Hearth does not run on this computer."

if [ -e "$directory" ]; then mv "$directory" "$work/previous"; fi
mv "$work/hearth-server" "$directory"
if [ -L "$link" ] || [ ! -e "$link" ]; then
  ln -sf "$directory/hearth" "$link"
else
  echo "$link is another program and was left alone. Hearth is $directory/hearth."
fi
echo "Installed $("$directory/hearth" version)."
if [ "$service" = yes ]; then
  "$directory/hearth" service install || echo "Hearth is installed but was not started. Later, run: hearth service install"
fi
case ":$PATH:" in
  *":$HOME/.local/bin:"*) ;;
  *) echo "Add $HOME/.local/bin to your PATH to use the command hearth." ;;
esac
