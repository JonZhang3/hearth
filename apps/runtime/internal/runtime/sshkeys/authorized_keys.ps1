$ErrorActionPreference = 'Stop'
[Console]::InputEncoding = [Text.UTF8Encoding]::new($false)
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
$key = [Console]::In.ReadLine()
$recordedFile = [Console]::In.ReadLine()
if ($key -cnotmatch '^ssh-ed25519 [A-Za-z0-9+/=]+ hearth-ssh:[a-f0-9-]+$') { throw 'Invalid public key' }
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
if ($action -eq "locate") {
[Console]::WriteLine('HEARTH_KEY_PATH:' + $file); return
}

[IO.Directory]::CreateDirectory($directory) | Out-Null
foreach ($path in @($directory,$file)) {
  if ((Test-Path -LiteralPath $path) -and ((Get-Item -LiteralPath $path -Force).Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw 'Authorization links are unsupported' }
}
$lock = [IO.File]::Open((Join-Path $directory '.hearth-authorized-keys.lock'),[IO.FileMode]::OpenOrCreate,[IO.FileAccess]::ReadWrite,[IO.FileShare]::None)
try {
  $utf8 = [Text.UTF8Encoding]::new($false)
  if ((Test-Path -LiteralPath $file) -and (Get-Item -LiteralPath $file).Length -gt 4194304) { throw 'Authorization file is too large' }
  $old = if (Test-Path -LiteralPath $file) { [IO.File]::ReadAllText($file) } else { '' }
  $lines = @($old -split '\r?\n')

# Match the two key fields after any authorized_keys options, including quoted spaces.
  $parts = $key.Split(' ')
  $keyPattern = '^[ \t]*(?![ \t#])(?:(?:[^ \t"\r\n]|"(?:\\.|[^"\\])*")+[ \t]+)?' + [regex]::Escape($parts[0]) + '[ \t]+' + [regex]::Escape($parts[1]) + '(?:[ \t]|$)'

if ($action -eq "install") {
  $sameKey = @($lines | Where-Object { $_ -cmatch $keyPattern })
  if (@($sameKey | Where-Object { ![string]::Equals($_, $key, [StringComparison]::Ordinal) }).Count -gt 0) { throw 'Public key already exists without ownership tag' }
  if ($sameKey.Count -eq 0) { [IO.File]::AppendAllText($file, "`r`n" + $key + "`r`n", $utf8) }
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
  [Console]::WriteLine('HEARTH_KEY_PATH:' + $file)
} else {
  if (Test-Path -LiteralPath $file) {
    if (![string]::Equals([IO.File]::ReadAllText($file), $old, [StringComparison]::Ordinal)) { throw 'Authorization file changed concurrently' }
    $remaining = @($lines | Where-Object { ![string]::Equals($_, $key, [StringComparison]::Ordinal) })
    if (@($remaining | Where-Object { $_ -cmatch $keyPattern }).Count -gt 0) { throw 'Public key ownership changed; remove the authorization manually' }
    if ($remaining.Count -lt $lines.Count) {
      $temporary = Join-Path $directory ('hearth-key-' + [Guid]::NewGuid().ToString() + '.tmp')
      try {
        [IO.File]::Copy($file,$temporary,$false)
        [IO.File]::WriteAllText($temporary, ($remaining -join "`r`n"), $utf8)
        if (![string]::Equals([IO.File]::ReadAllText($file), $old, [StringComparison]::Ordinal)) { throw 'Authorization file changed concurrently' }
        [IO.File]::Replace($temporary,$file,[System.Management.Automation.Language.NullString]::Value)
      } finally { if (Test-Path -LiteralPath $temporary) { Remove-Item -LiteralPath $temporary -Force } }
    }
  }
  [Console]::WriteLine('HEARTH_KEY_REMOVED')
}
} finally { $lock.Dispose() }
