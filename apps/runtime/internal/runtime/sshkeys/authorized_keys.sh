set -eu
umask 077
IFS= read -r key
case "$key" in 'ssh-ed25519 '*' hearth-ssh:'*) ;; *) exit 65 ;; esac
recorded_file=''
IFS= read -r recorded_file || :
file="$HOME/.ssh/authorized_keys"
if [ -n "$recorded_file" ]; then
  case "$recorded_file" in */.ssh/authorized_keys) file="$recorded_file" ;; *) exit 66 ;; esac
fi
if [ "$action" = locate ]; then
printf 'HEARTH_KEY_PATH:%s\n' "$file"; exit 0
fi

ssh_dir="${file%/authorized_keys}"
if [ -L "$ssh_dir" ]; then exit 66; fi
mkdir -p "$ssh_dir"
chmod 700 "$ssh_dir"
if [ -L "$file" ]; then exit 66; fi
if [ -e "$file" ]; then [ -f "$file" ] || exit 66; fi
lock="$ssh_dir/.hearth-authorized-keys.lock"
if mkdir "$lock" 2>/dev/null; then
  :
else
  [ -f "$lock/owner" ] || exit 75
  IFS= read -r owner < "$lock/owner"
  case "$owner" in '') exit 75 ;; esac
  case "$(printf '%s' "$owner" | tr -d '0-9')" in '') ;; *) exit 75 ;; esac
  if kill -0 "$owner" 2>/dev/null; then exit 75; fi
  rm -f "$lock/owner" "$lock/authorized_keys"
  rmdir "$lock" || exit 75
  mkdir "$lock" || exit 75
fi
tmp="$lock/authorized_keys"
printf '%s\n' "$$" > "$lock/owner"
trap 'rm -f "$tmp" "$lock/owner"; rmdir "$lock"' EXIT HUP INT TERM
if [ -f "$file" ]; then
  [ "$(wc -c < "$file")" -le 4194304 ] || exit 65
else
  : > "$file"
  chmod 600 "$file"
fi

if [ "$action" = install ]; then
if awk -v key="$key" 'BEGIN { split(key,k," ") } /^[[:space:]]*#/ { next } { for(i=1;i<NF;i++) if($i==k[1] && $(i+1)==k[2]) { found=1; if($0==key) {} else foreign=1 } } END { exit foreign ? 2 : found ? 0 : 1 }' "$file"; then
  printf '%s\n' HEARTH_KEY_PRESENT
else
  result=$?
  [ "$result" -eq 1 ] || exit 67
  # One append preserves concurrent additions and repairs a missing final newline.
  printf '\n%s\n' "$key" >> "$file"
  chmod 600 "$file"
  printf '%s\n' HEARTH_KEY_INSERTED
fi
printf 'HEARTH_KEY_PATH:%s\n' "$file"
else
before=$(cksum < "$file")
cp -p "$file" "$tmp"
awk -v key="$key" '$0 == key { next } { print }' "$file" > "$tmp"
if awk -v key="$key" 'BEGIN { split(key,k," ") } /^[[:space:]]*#/ { next } { for(i=1;i<NF;i++) if($i==k[1] && $(i+1)==k[2]) found=1 } END { exit found ? 0 : 1 }' "$tmp"; then exit 67; fi
[ "$before" = "$(cksum < "$file")" ] || exit 75
mv "$tmp" "$file"
printf '%s\n' HEARTH_KEY_REMOVED
fi
