param(
 [string[]]$Roots = @((Get-Location).Path),
 [switch]$Install,
 [switch]$RegisterInstalled,
 [switch]$RegisterCodex,
 [switch]$RegisterOpenCode,
 [switch]$FetchVanilla
)
$ErrorActionPreference = 'Stop'
if (!(Get-Command go -ErrorAction SilentlyContinue)) { throw 'Go 1.23+ is required. Install with winget install --id GoLang.Go -e and reopen PowerShell.' }
Push-Location $PSScriptRoot
try {
 & go test ./...
 if ($LASTEXITCODE -ne 0) { throw 'Tests failed' }
 & go vet ./...
 if ($LASTEXITCODE -ne 0) { throw 'Vet failed' }
 $oldOS=$env:GOOS; $oldArch=$env:GOARCH; $oldCGO=$env:CGO_ENABLED
 try {
  $env:GOOS='windows'; $env:GOARCH='amd64'; $env:CGO_ENABLED='0'
  & go build -trimpath -ldflags '-s -w' -o ddm-devtools.exe .
  if ($LASTEXITCODE -ne 0) { throw 'Build failed' }
 } finally { $env:GOOS=$oldOS; $env:GOARCH=$oldArch; $env:CGO_ENABLED=$oldCGO }
 $hash=(Get-FileHash -LiteralPath ddm-devtools.exe -Algorithm SHA256).Hash.ToLowerInvariant()
 "$hash  ddm-devtools.exe" | Set-Content -LiteralPath SHA256SUMS.txt -Encoding ascii
 if ($Install) { & .\install.ps1 -Roots $Roots -RegisterInstalled:$RegisterInstalled -RegisterCodex:$RegisterCodex -RegisterOpenCode:$RegisterOpenCode -FetchVanilla:$FetchVanilla }
} finally { Pop-Location }
