#!/bin/sh
# Disposable SSH hosts for checking Hearth's SSH features by hand.
#
#   up              build and start every host, then print how to reach them
#   down            stop and remove the hosts (keeps the main host's home)
#   reset           down, and also remove the main host's home and Codex login
#   shell <host>    open a shell as the test user, without SSH
#   drop <host>     cut the open SSH connections; sshd keeps accepting new ones
#   freeze <host>   stop answering without closing anything; thaw undoes it
#   slow <host> [ms]  add network delay (default 200); fast undoes it
#   rekey <host>    replace the SSH host keys
set -eu
lab=$(cd "$(dirname "$0")" && pwd)
keys=$(cd "$lab/../../../.." && pwd)/.build/ssh-lab
# The hosts see the public keys only.
export LAB_KEYS="$keys/public"
compose() { docker compose -f "$lab/compose.yaml" "$@"; }
host() { [ -n "${1:-}" ] || { echo "name a host: main password alpine jump inner amd64" >&2; exit 2; }; }
command=${1:-}
[ $# -eq 0 ] || shift
case $command in
up)
  mkdir -p "$keys"
  chmod 700 "$keys"
  [ -f "$keys/id_plain" ] || ssh-keygen -q -t ed25519 -N '' -C hearth-lab-plain -f "$keys/id_plain"
  [ -f "$keys/id_passphrase" ] || ssh-keygen -q -t ed25519 -N 'hearth-lab' -C hearth-lab-passphrase -f "$keys/id_passphrase"
  mkdir -p "$keys/public"
  cat "$keys/id_plain.pub" "$keys/id_passphrase.pub" > "$keys/public/authorized_keys"
  compose up -d --build "$@"
  cat <<T
All hosts: user dev at 127.0.0.1. Projects are in ~/demo, or ~/plain without Git.
  2201 main      key id_plain; Git, Node, Codex
  2202 password  password hearth-lab
  2203 alpine    key id_plain; no Git
  2204 jump      key id_plain; ProxyJump to dev@inner:22
  2205 amd64     key id_plain
Keys: $keys (id_passphrase opens with hearth-lab)
T
  ;;
down) compose down ;;
reset) compose down -v ;;
shell) host "$@"; compose exec -u dev -w /home/dev "$1" sh -l ;;
drop) host "$@"; compose exec "$1" pkill -f '^sshd(-session)?: [^/]' ;;
freeze) host "$@"; compose pause "$1" ;;
thaw) host "$@"; compose unpause "$1" ;;
slow) host "$@"; compose exec "$1" tc qdisc replace dev eth0 root netem delay "${2:-200}ms" ;;
fast) host "$@"; compose exec "$1" tc qdisc del dev eth0 root ;;
rekey) host "$@"; compose exec "$1" sh -c 'rm -f /etc/ssh/ssh_host_*; ssh-keygen -A; pkill -o -x sshd' ;;
*) sed -n '2,/^set/{/^set/d;s/^# \{0,1\}//;p;}' "$0"; exit 2 ;;
esac
