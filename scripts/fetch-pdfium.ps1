# Downloads the PDFium build pinned in scripts\pdfium.lock, checks its SHA-256 and puts
# pdfium.dll in the folder given by -Dest. Windows PowerShell 5.1 on Windows 10 1803 or later
# (it uses the tar.exe that comes with Windows). No admin rights needed:
#   powershell -ExecutionPolicy Bypass -File scripts\fetch-pdfium.ps1 -Dest winspool
param(
    [Parameter(Mandatory = $true)][string]$Dest
)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'   # Invoke-WebRequest is very slow with the progress bar
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

$lock = @{}
foreach ($line in Get-Content -LiteralPath (Join-Path $PSScriptRoot 'pdfium.lock')) {
    $line = $line.Trim()
    if ($line -eq '' -or $line.StartsWith('#')) { continue }
    $key, $value = $line -split '=', 2
    $lock[$key.Trim()] = $value.Trim()
}
if (-not $lock['tag'] -or -not $lock['sha256']) { throw 'pdfium.lock needs tag= and sha256= lines' }

$url = "https://github.com/bblanchon/pdfium-binaries/releases/download/$($lock['tag'])/pdfium-win-x64.tgz"
$work = Join-Path ([IO.Path]::GetTempPath()) ('trayspool-pdfium-' + [Guid]::NewGuid())
New-Item -ItemType Directory -Path $work | Out-Null
try {
    $tgz = Join-Path $work 'pdfium-win-x64.tgz'
    Write-Host "Downloading $url"
    Invoke-WebRequest -Uri $url -OutFile $tgz -UseBasicParsing

    $hash = (Get-FileHash -LiteralPath $tgz -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($hash -ne $lock['sha256'].ToLowerInvariant()) {
        throw "pdfium-win-x64.tgz has SHA-256 $hash, but pdfium.lock expects $($lock['sha256'])"
    }

    & "$env:SystemRoot\System32\tar.exe" -xzf $tgz -C $work bin/pdfium.dll
    if ($LASTEXITCODE -ne 0) { throw "tar could not extract bin/pdfium.dll from $tgz" }

    if (-not (Test-Path -LiteralPath $Dest)) {
        New-Item -ItemType Directory -Path $Dest | Out-Null
    }
    Copy-Item -LiteralPath (Join-Path $work 'bin\pdfium.dll') -Destination $Dest -Force
    Write-Host "pdfium.dll ($($lock['tag'])) is in $((Resolve-Path -LiteralPath $Dest).Path)"
} finally {
    Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}
