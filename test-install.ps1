#Requires -Version 7
# Run in a disposable PowerShell process. Do not call live client CLIs.
$ErrorActionPreference = 'Stop'
$work = (New-Item -ItemType Directory -Path "$PSScriptRoot/.work/installer-$([guid]::NewGuid())" -Force).FullName
$env:LOCALAPPDATA = $env:USERPROFILE = $env:CODEX_HOME = $env:XDG_CONFIG_HOME = $work
$env:OPENCODE_CONFIG = Join-Path $work 'settings.json'
function codex { $global:captured = $args; $global:LASTEXITCODE = 0 }
function opencode { throw 'Unexpected invocation' }
'{"mcp":{"other":{"enabled":true}}}' | Set-Content $env:OPENCODE_CONFIG
$root = (Get-Item "$PSScriptRoot/examples").FullName
& "$PSScriptRoot/install.ps1" -Roots @($root,$root) -RegisterInstalled | Out-Null
if (($global:captured -join ' ') -ne "mcp add ddm-devtools -- $work\ddm-devtools\ddm-devtools.exe mcp --auto-vanilla --root $root") { throw ('Unexpected Codex arguments: '+ ($global:captured -join " ")) }
$config = Get-Content -Raw $env:OPENCODE_CONFIG | ConvertFrom-Json
if (!$config.mcp.other.enabled -or ($config.mcp.'ddm-devtools'.command -join ' ') -ne ($global:captured[4..8] -join ' ')) { throw 'OpenCode merge failed' }
if (!(Test-Path "$work/.agents/skills/ddm-devtools/SKILL.md")) { throw 'Missing skill' }
Write-Host 'Isolated installer OK'
