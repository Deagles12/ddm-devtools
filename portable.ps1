#Requires -Version 7
$ErrorActionPreference = 'Stop'
Push-Location $PSScriptRoot
try {
    & ./build.ps1
    $goRoot = go env GOROOT
    if ($LASTEXITCODE) { throw 'Go distribution not found' }
    $stage = New-Item -ItemType Directory -Path ".work/portable-$([guid]::NewGuid())" -Force
    foreach ($name in 'ddm-devtools.exe','SHA256SUMS.txt','install.ps1','SKILL.md','README.md','SECURITY.md','CHANGELOG.md','examples') {
        Copy-Item -LiteralPath $name -Destination $stage.FullName -Recurse
    }
    foreach ($notice in 'LICENSE','PATENTS') {
        Copy-Item -LiteralPath (Join-Path $goRoot $notice) -Destination (Join-Path $stage.FullName "GO-$notice.txt")
    }
    $zip = 'ddm-devtools-windows-x64.zip'
    Compress-Archive -Path "$($stage.FullName)/*" -DestinationPath $zip -Force
    $hash = (Get-FileHash -LiteralPath $zip).Hash.ToLowerInvariant()
    "$hash  $zip" | Set-Content "$zip.sha256" -Encoding ascii
    Write-Host "$hash  $zip"
} finally { Pop-Location }
