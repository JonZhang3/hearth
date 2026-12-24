#!/bin/sh
# Keeps sshd running, so killing it stands in for a service restart.
ssh-keygen -A >/dev/null
if [ -s /lab-keys/authorized_keys ]; then
  # Hearth's passwordless setup edits this file, so only add what is missing.
  touch /home/dev/.ssh/authorized_keys
  while read -r key; do
    grep -qF "$key" /home/dev/.ssh/authorized_keys || echo "$key" >> /home/dev/.ssh/authorized_keys
  done < /lab-keys/authorized_keys
  chown dev /home/dev/.ssh/authorized_keys
  chmod 600 /home/dev/.ssh/authorized_keys
fi
while :; do
  "$(command -v sshd || echo /usr/sbin/sshd)" -D -e \
    -o PasswordAuthentication="${PASSWORDS:-no}" -o KbdInteractiveAuthentication=no \
    -o PermitRootLogin=no -o AllowTcpForwarding=yes
  sleep 1
done
