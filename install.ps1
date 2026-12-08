param(
    [Parameter(Mandatory=$true)] [string[]]$Roots,
    [switch]$RegisterCodex
)
$ErrorActionPreference = 'Stop'
$resolved = @()
foreach ($root in $Roots) {
    $item = Get-Item -LiteralPath $root -ErrorAction Stop
    if (-not $item.PSIsContainer) { throw "Not a directory: $root" }
    $resolved += $item.FullName
}
$source = Join-Path $PSScriptRoot 'ddm-devtools.exe'
$hashFile = Join-Path $PSScriptRoot 'SHA256SUMS.txt'
$expected = ((Get-Content -LiteralPath $hashFile -TotalCount 1) -split '\s+')[0]
if ((Get-FileHash -LiteralPath $source -Algorithm SHA256).Hash -ne $expected) { throw 'SHA256 mismatch' }
$dir = Join-Path $env:LOCALAPPDATA 'ddm-devtools'
New-Item -ItemType Directory -Path $dir -Force | Out-Null
$exe = Join-Path $dir 'ddm-devtools.exe'
if (Test-Path -LiteralPath $exe) { Copy-Item -LiteralPath $exe -Destination "$exe.bak" -Force }
Copy-Item -LiteralPath $source -Destination $exe -Force
$mcpArgs = @('mcp')
foreach ($root in $resolved) { $mcpArgs += @('--root', $root) }
if ($RegisterCodex) {
    if (-not (Get-Command codex -ErrorAction SilentlyContinue)) { throw 'Codex CLI not found; binary installed; register manually.' }
    & codex mcp add ddm-devtools -- $exe @mcpArgs
    if ($LASTEXITCODE -ne 0) { throw 'Codex registration failed; binary installed; check codex mcp list.' }
}
$config = @{mcp=@{'ddm-devtools'=@{type='local';command=@($exe)+$mcpArgs;enabled=$true}}}
Write-Host "Installed: $exe"
Write-Host 'OpenCode config snippet (merge into existing mcp object, do not overwrite):'
$config | ConvertTo-Json -Depth 8
Write-Host 'Run the doctor command with the same roots to verify locally.'
