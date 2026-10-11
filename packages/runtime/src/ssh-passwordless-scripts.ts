import { gzipSync } from 'node:zlib';
import { quotePosix, remotePowerShell } from './remote-node-resolution.ts';

/** Resolves the authorization path or updates only a tagged key, preserving unrelated authorizations. */
export function unixAuthorizationScript(action: 'locate' | 'install' | 'revoke'): string {
  return `set -eu
umask 077
IFS= read -r key
case "$key" in 'ssh-ed25519 '*' hearth-ssh:'*) ;; *) exit 65 ;; esac
recorded_file=''
IFS= read -r recorded_file || :
file="$HOME/.ssh/authorized_keys"
if [ -n "$recorded_file" ]; then
  case "$recorded_file" in */.ssh/authorized_keys) file="$recorded_file" ;; *) exit 66 ;; esac
fi
${action === 'locate' ? `printf 'HEARTH_KEY_PATH:%s\\n' "$file"; exit 0` : ''}
ssh_dir="\${file%/authorized_keys}"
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
printf '%s\\n' "$$" > "$lock/owner"
trap 'rm -f "$tmp" "$lock/owner"; rmdir "$lock"' EXIT HUP INT TERM
if [ -f "$file" ]; then
  [ "$(wc -c < "$file")" -le 4194304 ] || exit 65
else
  : > "$file"
  chmod 600 "$file"
fi
${
  action === 'install'
    ? `
if awk -v key="$key" 'BEGIN { split(key,k," ") } /^[[:space:]]*#/ { next } { for(i=1;i<NF;i++) if($i==k[1] && $(i+1)==k[2]) { found=1; if($0==key) {} else foreign=1 } } END { exit foreign ? 2 : found ? 0 : 1 }' "$file"; then
  printf '%s\\n' HEARTH_KEY_PRESENT
else
  result=$?
  [ "$result" -eq 1 ] || exit 67
  # One append preserves concurrent additions and repairs a missing final newline.
  printf '\\n%s\\n' "$key" >> "$file"
  chmod 600 "$file"
  printf '%s\\n' HEARTH_KEY_INSERTED
fi
printf 'HEARTH_KEY_PATH:%s\\n' "$file"`
    : `
before=$(cksum < "$file")
cp -p "$file" "$tmp"
awk -v key="$key" '$0 == key { next } { print }' "$file" > "$tmp"
if awk -v key="$key" 'BEGIN { split(key,k," ") } /^[[:space:]]*#/ { next } { for(i=1;i<NF;i++) if($i==k[1] && $(i+1)==k[2]) found=1 } END { exit found ? 0 : 1 }' "$tmp"; then exit 67; fi
[ "$before" = "$(cksum < "$file")" ] || exit 75
mv "$tmp" "$file"
printf '%s\\n' HEARTH_KEY_REMOVED
`
}
`;
}

/** Uses the Windows OpenSSH authorization layout without changing sshd configuration. */
export function windowsAuthorizationScript(action: 'locate' | 'install' | 'revoke'): string {
  return `$ErrorActionPreference = 'Stop'
[Console]::InputEncoding = [Text.UTF8Encoding]::new($false)
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
$key = [Console]::In.ReadLine()
$recordedFile = [Console]::In.ReadLine()
if ($key -notmatch '^ssh-ed25519 [A-Za-z0-9+/=]+ hearth-ssh:[a-f0-9-]+$') { throw 'Invalid public key' }
$identity = [Security.Principal.WindowsIdentity]::GetCurrent()
$principal = [Security.Principal.WindowsPrincipal]::new($identity)
$admin = @($identity.Groups | Where-Object { $_.Value -eq 'S-1-5-32-544' }).Count -gt 0
if ($admin) {
  $directory = Join-Path $env:ProgramData 'ssh'
  $file = Join-Path $directory 'administrators_authorized_keys'
} else {
  $directory = Join-Path $env:USERPROFILE '.ssh'
  $file = Join-Path $directory 'authorized_keys'
}
if ($recordedFile) {
  if ([IO.Path]::GetFileName($recordedFile) -notin @('authorized_keys','administrators_authorized_keys')) { throw 'Invalid authorization path' }
  $file = $recordedFile
  $directory = [IO.Path]::GetDirectoryName($file)
  $admin = [IO.Path]::GetFileName($file) -eq 'administrators_authorized_keys'
}
${action === 'locate' ? `[Console]::WriteLine('HEARTH_KEY_PATH:' + $file); return` : ''}
[IO.Directory]::CreateDirectory($directory) | Out-Null
foreach ($path in @($directory,$file)) {
  if ((Test-Path -LiteralPath $path) -and ((Get-Item -LiteralPath $path -Force).Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw 'Authorization links are unsupported' }
}
$lock = [IO.File]::Open((Join-Path $directory '.hearth-authorized-keys.lock'),[IO.FileMode]::OpenOrCreate,[IO.FileAccess]::ReadWrite,[IO.FileShare]::None)
try {
  $utf8 = [Text.UTF8Encoding]::new($false)
  if ((Test-Path -LiteralPath $file) -and (Get-Item -LiteralPath $file).Length -gt 4194304) { throw 'Authorization file is too large' }
  $old = if (Test-Path -LiteralPath $file) { [IO.File]::ReadAllText($file) } else { '' }
  $lines = @($old -split '\\r?\\n')
${
  action === 'install'
    ? `
  $identityParts = $key.Split(' ')
  $sameKey = @($lines | Where-Object { $_ -notmatch '^\\s*#' -and $_ -match ([regex]::Escape($identityParts[0] + ' ' + $identityParts[1]) + '(\\s|$)') })
  if (@($sameKey | Where-Object { $_ -ne $key }).Count -gt 0) { throw 'Public key already exists without ownership tag' }
  if ($sameKey.Count -eq 0) { [IO.File]::AppendAllText($file, "\r\n" + $key + "\r\n", $utf8) }
  $acl = [Security.AccessControl.FileSecurity]::new()
  $acl.SetAccessRuleProtection($true,$false)
  $sids = if ($admin) { @('S-1-5-32-544','S-1-5-18') } else { @($identity.User.Value,'S-1-5-18') }
  $acl.SetOwner([Security.Principal.SecurityIdentifier]::new($identity.User.Value))
  foreach ($sid in $sids) {
    $rule = [Security.AccessControl.FileSystemAccessRule]::new([Security.Principal.SecurityIdentifier]::new($sid),'FullControl','Allow')
    $acl.AddAccessRule($rule)
  }
  Set-Acl -LiteralPath $file -AclObject $acl
  [Console]::WriteLine('HEARTH_KEY_PRESENT')
  [Console]::WriteLine('HEARTH_KEY_PATH:' + $file)`
    : `
  if (Test-Path -LiteralPath $file) {
    if ([IO.File]::ReadAllText($file) -ne $old) { throw 'Authorization file changed concurrently' }
    $remaining = @($lines | Where-Object { $_ -ne $key })
    $parts = $key.Split(' ')
    if (@($remaining | Where-Object { $_ -notmatch '^\\s*#' -and $_ -match ([regex]::Escape($parts[0] + ' ' + $parts[1]) + '(\\s|$)') }).Count -gt 0) { throw 'Public key ownership changed; remove the authorization manually' }
    $temporary = Join-Path $directory ('hearth-key-' + [Guid]::NewGuid().ToString() + '.tmp')
    try {
      [IO.File]::Copy($file,$temporary,$false)
      [IO.File]::WriteAllText($temporary, (($lines | Where-Object { $_ -ne $key }) -join "\r\n"), $utf8)
      if ([IO.File]::ReadAllText($file) -ne $old) { throw 'Authorization file changed concurrently' }
      [IO.File]::Replace($temporary,$file,$null)
    } finally { if (Test-Path -LiteralPath $temporary) { Remove-Item -LiteralPath $temporary -Force } }
  }
  [Console]::WriteLine('HEARTH_KEY_REMOVED')`
}
} finally { $lock.Dispose() }
`;
}

/** A single-line wrapper also works when the account shell is csh. */
export function remoteUnixAuthorizationCommand(script: string): string {
  const octal = [...Buffer.from(script)]
    .map((byte) => `\\0${byte.toString(8).padStart(3, '0')}`)
    .join('');
  return `/bin/sh -c ${quotePosix(`exec /bin/sh -c "$(printf "%b" "${octal}")"`)}`;
}

/** Keeps the encoded command below cmd.exe's limit while using only built-in PowerShell/.NET. */
export function remoteWindowsAuthorizationCommand(script: string): string {
  const compressed = gzipSync(Buffer.from(script, 'utf8')).toString('base64');
  return remotePowerShell(
    `$ErrorActionPreference='Stop'; $memory=[IO.MemoryStream]::new([Convert]::FromBase64String('${compressed}')); $gzip=[IO.Compression.GZipStream]::new($memory,[IO.Compression.CompressionMode]::Decompress); $reader=[IO.StreamReader]::new($gzip,[Text.Encoding]::UTF8); try { & ([ScriptBlock]::Create($reader.ReadToEnd())) } finally { $reader.Dispose(); $gzip.Dispose(); $memory.Dispose() }`,
  );
}
