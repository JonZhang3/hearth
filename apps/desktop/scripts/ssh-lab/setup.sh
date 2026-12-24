#!/bin/sh
# Installs sshd and the test user. TOOLS: full (Git, Node, Codex), git, or bare.
set -eu
tools=$1
if command -v apk >/dev/null; then
  apk add --no-cache openssh-server iproute2-tc procps
  adduser -D -s /bin/sh dev
else
  export DEBIAN_FRONTEND=noninteractive
  apt-get update
  packages="openssh-server iproute2 procps locales ca-certificates"
  [ "$tools" = bare ] || packages="$packages git"
  [ "$tools" = full ] && packages="$packages nodejs npm python3 curl ca-certificates bubblewrap"
  apt-get install -y --no-install-recommends $packages
  rm -rf /var/lib/apt/lists/*
  useradd -m -s /bin/bash dev
fi
[ "$tools" != full ] || npm install -g @openai/codex
echo 'dev:hearth-lab' | chpasswd
mkdir -p /run/sshd /home/dev/.ssh
chown -R dev /home/dev/.ssh
chmod 700 /home/dev/.ssh
rm -f /etc/ssh/ssh_host_*
if [ "$tools" != bare ] && command -v git >/dev/null; then
  su dev -c 'sh /lab/seed.sh'
else
  su dev -c 'mkdir -p ~/plain && echo "no git here" > ~/plain/readme.txt'
fi
