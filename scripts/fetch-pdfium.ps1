# Downloads the PDFium build pinned in scripts\pdfium.lock, checks its SHA-256 and puts
# pdfium.dll in the folder given by -Dest. With -LicenseDest it also puts PDFium's LICENSE and
# the licences of the code bundled in it (the archive's licenses\ folder) there, for the release.
# Windows PowerShell 5.1 on Windows 10 1803 or later (it uses the tar.exe that comes with
# Windows). No admin rights needed:
#   powershell -ExecutionPolicy Bypass -File scripts\fetch-pdfium.ps1 -Dest winspool
param(
    [Parameter(Mandatory = $true)][string]$Dest,
    [string]$LicenseDest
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

    $unpacked = Join-Path $work 'pdfium'
    New-Item -ItemType Directory -Path $unpacked | Out-Null
    & "$env:SystemRoot\System32\tar.exe" -xzf $tgz -C $unpacked
    if ($LASTEXITCODE -ne 0) { throw "tar could not extract $tgz" }
    if (-not (Test-Path -LiteralPath (Join-Path $unpacked 'bin\pdfium.dll'))) {
        throw "$tgz has no bin/pdfium.dll"
    }

    if (-not (Test-Path -LiteralPath $Dest)) {
        New-Item -ItemType Directory -Path $Dest | Out-Null
    }
    Copy-Item -LiteralPath (Join-Path $unpacked 'bin\pdfium.dll') -Destination $Dest -Force
    Write-Host "pdfium.dll ($($lock['tag'])) is in $((Resolve-Path -LiteralPath $Dest).Path)"

    if ($LicenseDest) {
        $license = Join-Path $unpacked 'LICENSE'
        $bundled = Join-Path $unpacked 'licenses'
        if (-not (Test-Path -LiteralPath $license -PathType Leaf)) { throw "$tgz has no LICENSE" }
        if (-not (Test-Path -LiteralPath $bundled -PathType Container)) { throw "$tgz has no licenses folder" }
        if (-not (Test-Path -LiteralPath $LicenseDest)) {
            New-Item -ItemType Directory -Path $LicenseDest | Out-Null
        }
        Copy-Item -LiteralPath $license -Destination (Join-Path $LicenseDest 'LICENSE') -Force
        Copy-Item -Path (Join-Path $bundled '*') -Destination $LicenseDest -Recurse -Force
        Write-Host "PDFium's licences are in $((Resolve-Path -LiteralPath $LicenseDest).Path)"
    }
} finally {
    Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}
