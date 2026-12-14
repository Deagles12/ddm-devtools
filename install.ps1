param(
    [string[]]$Roots = @((Get-Location).Path),
    [switch]$RegisterInstalled,
    [switch]$RegisterCodex,
    [switch]$RegisterOpenCode,
    [switch]$FetchVanilla
)
$ErrorActionPreference = 'Stop'
if ($RegisterInstalled) {
    $RegisterCodex = $RegisterCodex -or [bool](Get-Command codex -ErrorAction SilentlyContinue)
    $RegisterOpenCode = $RegisterOpenCode -or [bool](Get-Command opencode -ErrorAction SilentlyContinue)
    if (!$RegisterCodex -and !$RegisterOpenCode) { Write-Warning 'No supported MCP clients found on PATH; installing CLI and skill only.' }
}
if ($RegisterOpenCode -and $PSVersionTable.PSVersion.Major -lt 7) { throw 'OpenCode registration requires PowerShell 7.' }
$resolved = @()
foreach ($root in $Roots) {
    $item = Get-Item -LiteralPath $root -ErrorAction Stop
    if (-not $item.PSIsContainer) { throw "Not a directory: $root" }
    if ($resolved -notcontains $item.FullName) { $resolved += $item.FullName }
}
$source = Join-Path $PSScriptRoot 'ddm-devtools.exe'
$expected = ((Get-Content -LiteralPath (Join-Path $PSScriptRoot 'SHA256SUMS.txt') -TotalCount 1) -split '\s+')[0]
if ((Get-FileHash -LiteralPath $source -Algorithm SHA256).Hash -ne $expected) { throw 'SHA256 mismatch' }
$dir = Join-Path $env:LOCALAPPDATA 'ddm-devtools'
New-Item -ItemType Directory -Path $dir -Force | Out-Null
$exe = Join-Path $dir 'ddm-devtools.exe'
if (Test-Path -LiteralPath $exe) { Copy-Item -LiteralPath $exe -Destination "$exe.bak" -Force }
Copy-Item -LiteralPath $source -Destination $exe -Force
if ($FetchVanilla) {
    $vanilla = Join-Path $dir 'vanilla'
    if (!(Test-Path -LiteralPath $vanilla)) {
        & git clone --depth 1 https://github.com/BohemiaInteractive/DayZ-Script-Diff.git $vanilla
        if ($LASTEXITCODE -ne 0) { throw 'Vanilla clone failed; EXE installed. Retry after checking partial folder.' }
    } elseif (!(Test-Path -LiteralPath (Join-Path $vanilla 'scripts'))) { throw "Vanilla folder exists but lacks scripts: $vanilla" }
}
$mcpArgs = @('mcp', '--auto-vanilla')
foreach ($root in $resolved) { $mcpArgs += @('--root', $root) }
$stamp = Get-Date -Format 'yyyyMMdd-HHmmss-fff'
if ($RegisterCodex) {
    if (-not (Get-Command codex -ErrorAction SilentlyContinue)) { throw 'Codex CLI not found.' }
    $codexHome = if ($env:CODEX_HOME) { $env:CODEX_HOME } else { Join-Path $env:USERPROFILE '.codex' }
    $cfg = Join-Path $codexHome 'config.toml'
    if (Test-Path -LiteralPath $cfg) { Copy-Item -LiteralPath $cfg -Destination "$cfg.ddm-$stamp.bak" }
    & codex mcp add ddm-devtools "--" $exe @mcpArgs
    if ($LASTEXITCODE -ne 0) { throw 'Codex registration failed; inspect the backup and codex mcp list.' }
}
$entry = @{type='local';command=@($exe)+$mcpArgs;enabled=$true}
if ($RegisterOpenCode) {
    $xdg = if ($env:XDG_CONFIG_HOME) { $env:XDG_CONFIG_HOME } else { Join-Path $env:USERPROFILE '.config' }
    $oc = Join-Path $xdg 'opencode'
    New-Item -ItemType Directory -Path $oc -Force | Out-Null
    $cfg = Join-Path $oc 'opencode.json'
    $jsonc = Join-Path $oc 'opencode.jsonc'
    if ($env:OPENCODE_CONFIG) { $cfg = $env:OPENCODE_CONFIG } elseif (Test-Path -LiteralPath $jsonc) { $cfg = $jsonc }
    if (Test-Path -LiteralPath $cfg) {
        $raw = Get-Content -Raw -LiteralPath $cfg
        try { $config = $raw | ConvertFrom-Json -AsHashtable -ErrorAction Stop } catch { throw "Cannot parse $cfg. Merge the MCP snippet manually." }
        if ($config -isnot [System.Collections.IDictionary]) { throw 'OpenCode config must be an object.' }
        Copy-Item -LiteralPath $cfg -Destination "$cfg.ddm-$stamp.bak"
    } else { $config = @{} }
    if (!$config.Contains('mcp')) { $config['mcp'] = @{} }
    if ($config['mcp'] -isnot [System.Collections.IDictionary]) { throw 'OpenCode mcp must be an object.' }
    $config['mcp']['ddm-devtools'] = $entry
    # Finish serialization before touching the live file. Avoid partially written JSON.
    $payload = $config | ConvertTo-Json -Depth 100 -WarningAction Stop
    $tmp = "$cfg.ddm-$([guid]::NewGuid().ToString('N')).tmp"
    [IO.File]::WriteAllText($tmp, $payload)
    [IO.File]::Move($tmp, $cfg, $true)
}
$skill = Join-Path $env:USERPROFILE '.agents\skills\ddm-devtools'
New-Item -ItemType Directory -Path $skill -Force | Out-Null
if (Test-Path (Join-Path $skill 'SKILL.md')) { Copy-Item (Join-Path $skill 'SKILL.md') (Join-Path $skill "SKILL.md.$stamp.bak") }
Copy-Item (Join-Path $PSScriptRoot 'SKILL.md') (Join-Path $skill 'SKILL.md') -Force
Write-Host "Installed: $exe"
& $exe discover
Write-Host 'Restart agents. OpenCode config entry (if manual merge needed):'
@{mcp=@{'ddm-devtools'=$entry}} | ConvertTo-Json -Depth 8
