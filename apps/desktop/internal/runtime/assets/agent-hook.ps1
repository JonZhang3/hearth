# hearth-agent-session
$ErrorActionPreference = 'Stop'
__REPLY__
$token = $env:HEARTH_AGENT_SESSION_TOKEN
$endpoint = $env:HEARTH_AGENT_SESSION_ENDPOINT
if (!$token -or !$endpoint) { exit 0 }
# Forward the raw UTF-8 bytes: decoding with the console code page corrupts non-ASCII text.
$stdin = [Console]::OpenStandardInput()
$buffer = New-Object byte[] 131073
$length = 0
while ($length -lt $buffer.Length) {
    $read = $stdin.Read($buffer, $length, $buffer.Length - $length)
    if ($read -le 0) { break }
    $length += $read
}
if ($length -gt 131072) { exit 0 }
$bytes = New-Object byte[] $length
[Array]::Copy($buffer, $bytes, $length)
try {
    Invoke-WebRequest -UseBasicParsing -TimeoutSec 1 -MaximumRedirection 0 -Method Post -Uri "$endpoint/hook/__AGENT__" -Headers @{'X-Hearth-Agent-Session-Token' = $token} -ContentType 'application/json' -Body $bytes | Out-Null
} catch {
    if ($_.Exception.Response) {
        $status = [int]$_.Exception.Response.StatusCode
        if ($status -lt 500 -and $status -notin @(408, 429)) { exit 0 }
    }
    $dir = $env:HEARTH_AGENT_SESSION_SPOOL_DIR
    if (!$dir -or ![IO.Directory]::Exists($dir)) { exit 0 }
    $id = [Guid]::NewGuid().ToString('N')
    $temporary = [IO.Path]::Combine($dir, ".pending-$id")
    try {
        $files = @(Get-ChildItem -LiteralPath $dir -File -Force)
        if ($files.Count -ge 1024 -or ($files | Measure-Object -Property Length -Sum).Sum + $bytes.Length -gt 5242880) { exit 0 }
        [IO.File]::WriteAllBytes($temporary, $bytes)
        [IO.File]::Move($temporary, [IO.Path]::Combine($dir, "__AGENT__-$id"))
    } catch {} finally {
        try { [IO.File]::Delete($temporary) } catch {}
    }
}
exit 0
