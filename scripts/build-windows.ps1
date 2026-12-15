# Builds the TraySpool release for Windows x64:
#   dist\TraySpool-<Version>\                  the folder users unzip
#   dist\trayspool-<Version>-windows-x64.zip   that folder, zipped (at most 60 MB)
#
#   powershell -ExecutionPolicy Bypass -File scripts\build-windows.ps1 -Version 1.2.0 [-UpdateKey <base64>] [-ManifestUrl <https url>] [-RequireImportCheck]
#
# -UpdateKey is the base64 ed25519 PUBLIC key from "trayspool-release keygen"; without it the
# build never updates itself. The private key is never needed here: the owner signs latest.json
# afterwards with trayspool-release. -ManifestUrl is where the build looks for latest.json.
#
# Needs, on PATH: Go 1.26+, MinGW-w64 gcc (cgo, for the core DLL), Flutter 3.50 with the Visual
# Studio C++ tools, and Windows 10 1803+ (tar.exe). objdump (it comes with MinGW) is used to
# check that the DLL needs no MinGW runtime DLLs; without it the build only warns, unless
# -RequireImportCheck is given or $env:CI is set. The Visual C++ runtime DLLs the app needs are
# copied in from Visual Studio's redist folder. Windows PowerShell 5.1; no admin rights.
param(
    [Parameter(Mandatory = $true)][string]$Version,
    [string]$UpdateKey = '',
    [string]$ManifestUrl = 'https://github.com/hmmdlthf/trayspool/releases/latest/download/latest.json',
    [switch]$RequireImportCheck
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'

$maxZipBytes = 60MB
$module = 'github.com/hmmdlthf/trayspool'

if ($Version -notmatch '^\d+\.\d+\.\d+$') { throw "-Version must look like 1.2.3, not '$Version'" }
if ($ManifestUrl -notmatch '^https://\S+$') { throw "-ManifestUrl must be an https URL, not '$ManifestUrl'" }
if ($UpdateKey) {
    try { $keyBytes = [Convert]::FromBase64String($UpdateKey) } catch { $keyBytes = @() }
    if ($keyBytes.Length -ne 32) { throw '-UpdateKey must be the base64 ed25519 public key (32 bytes) from trayspool-release keygen' }
}

$repo = Split-Path -Parent $PSScriptRoot
$app = Join-Path $repo 'app'
$core = Join-Path $app 'windows\core'
$release = Join-Path $app 'build\windows\x64\runner\Release'
$dist = Join-Path $repo 'dist'
$out = Join-Path $dist "TraySpool-$Version"
$appDir = Join-Path $out "app-$Version"
$licenses = Join-Path $dist "licenses-$Version"
$zip = Join-Path $dist "trayspool-$Version-windows-x64.zip"

# Runs a native command (a script block) and throws when it exits non-zero.
function Invoke-Checked([string]$What, [scriptblock]$Command) {
    & $Command
    if ($LASTEXITCODE -ne 0) { throw "$What failed (exit code $LASTEXITCODE)" }
}

# Copies the licence files (LICENSE*, LICENCE*, COPYING*, NOTICE*, PATENTS*, UNLICENSE*) at the top of $From
# into $To. Throws when there are none.
function Copy-Licenses([string]$From, [string]$To, [string]$Name) {
    $files = @(Get-ChildItem -LiteralPath $From -File | Where-Object {
            $_.Name -match '^(LICEN[CS]E|COPYING|NOTICE|PATENTS|UNLICENSE)'
        })
    if ($files.Count -eq 0) { throw "no licence file found for $Name in $From" }
    New-Item -ItemType Directory -Path $To -Force | Out-Null
    foreach ($f in $files) { Copy-Item -LiteralPath $f.FullName -Destination $To -Force }
}

# The Visual C++ runtime DLLs that trayspool.exe, flutter_windows.dll and the plugins need.
$vcRuntime = 'msvcp140.dll', 'vcruntime140.dll', 'vcruntime140_1.dll'

# The x64 Microsoft.VC14*.CRT folder of the newest Visual Studio redist: $env:VCToolsRedistDir
# in a developer prompt, otherwise found with vswhere.
function Find-VCRuntime {
    $redists = @()
    if ($env:VCToolsRedistDir) { $redists += $env:VCToolsRedistDir }
    $vswhere = Join-Path ${env:ProgramFiles(x86)} 'Microsoft Visual Studio\Installer\vswhere.exe'
    if (Test-Path -LiteralPath $vswhere) {
        foreach ($vs in @(& $vswhere -latest -products * -requires Microsoft.VisualStudio.Component.VC.Tools.x86.x64 -property installationPath)) {
            $msvc = Join-Path $vs 'VC\Redist\MSVC'
            if (Test-Path -LiteralPath $msvc) {
                $redists += @(Get-ChildItem -LiteralPath $msvc -Directory | Where-Object { $_.Name -match '^\d+\.\d+\.\d+$' } |
                        Sort-Object { [version]$_.Name } -Descending | ForEach-Object { $_.FullName })
            }
        }
    }
    foreach ($r in $redists) {
        $x64 = Join-Path $r 'x64'
        if (-not (Test-Path -LiteralPath $x64)) { continue }
        foreach ($crt in @(Get-ChildItem -LiteralPath $x64 -Directory -Filter 'Microsoft.VC14*.CRT' | Sort-Object Name -Descending)) {
            if (@($vcRuntime | Where-Object { -not (Test-Path -LiteralPath (Join-Path $crt.FullName $_)) }).Count -eq 0) {
                return $crt.FullName
            }
        }
    }
    throw 'the Visual C++ runtime (x64 Microsoft.VC14*.CRT in Visual Studio''s VC\Redist\MSVC) was not found: install Visual Studio''s C++ tools'
}

foreach ($f in 'install.ps1', 'trust-cert.ps1', 'uninstall.ps1', 'Install TraySpool.cmd', 'Uninstall TraySpool.cmd') {
    if (-not (Test-Path -LiteralPath (Join-Path $repo "install\$f"))) { throw "install\$f is missing" }
}
foreach ($tool in 'go', 'gcc', 'flutter') {
    if (-not (Get-Command $tool -ErrorAction SilentlyContinue)) { throw "$tool is not on PATH" }
}

$savedEnv = @{}
foreach ($name in 'GOOS', 'GOARCH', 'CGO_ENABLED', 'CC') {
    $savedEnv[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
}
Push-Location $repo
try {
    foreach ($dir in $out, $licenses) {
        if (Test-Path -LiteralPath $dir) { Remove-Item -LiteralPath $dir -Recurse -Force }
        New-Item -ItemType Directory -Path $dir | Out-Null
    }
    if (Test-Path -LiteralPath $zip) { Remove-Item -LiteralPath $zip -Force }
    New-Item -ItemType Directory -Path $core -Force | Out-Null

    # 1. The core DLL, with the manifest URL and the update key built in, and PDFium.
    $env:GOOS = 'windows'
    $env:GOARCH = 'amd64'
    $env:CGO_ENABLED = '1'
    if (-not $env:CC) { $env:CC = 'gcc' }
    $ldflags = "-s -w -X $module/update.DefaultManifestURL=$ManifestUrl"
    if ($UpdateKey) {
        $ldflags += " -X $module/update.PublicKeyBase64=$UpdateKey"
    } else {
        Write-Warning 'No -UpdateKey: this build will not update itself.'
    }
    # Link libgcc and winpthread in, so the DLL needs no MinGW runtime DLLs next to it.
    $ldflags += ' -extldflags=-static'
    Write-Host "Building trayspool_core.dll $Version"
    Invoke-Checked 'building trayspool_core.dll' {
        go build -trimpath -buildmode=c-shared -ldflags $ldflags -o (Join-Path $core 'trayspool_core.dll') ./cmd/trayspool-core
    }
    if (Get-Command objdump -ErrorAction SilentlyContinue) {
        $imports = @(& objdump -p (Join-Path $core 'trayspool_core.dll') | Select-String 'DLL Name:\s*(\S+)' |
                ForEach-Object { $_.Matches[0].Groups[1].Value })
        if ($LASTEXITCODE -ne 0) { throw 'objdump could not read trayspool_core.dll' }
        $mingw = @($imports | Where-Object { $_ -match '^(libgcc|libwinpthread|libstdc\+\+)' })
        if ($mingw.Count -gt 0) { throw "trayspool_core.dll needs MinGW runtime DLLs: $($mingw -join ', ')" }
        Write-Host "trayspool_core.dll imports: $($imports -join ', ')"
    } else {
        if ($RequireImportCheck -or $env:CI) { throw 'objdump is not on PATH, so the DLL''s imports cannot be checked' }
        Write-Warning 'objdump is not on PATH: not checking the DLL for MinGW runtime imports.'
    }
    Invoke-Checked 'fetching PDFium' {
        powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $PSScriptRoot 'fetch-pdfium.ps1') -Dest $core -LicenseDest (Join-Path $licenses 'pdfium')
    }

    # 2. The launcher (a GUI program, so no console opens) and the certificate tool.
    $env:CGO_ENABLED = '0'
    Invoke-Checked 'building trayspool-launch.exe' {
        go build -trimpath -ldflags '-s -w -H windowsgui' -o (Join-Path $out 'trayspool-launch.exe') ./cmd/trayspool-launch
    }
    Invoke-Checked 'building trayspool-cert.exe' {
        go build -trimpath -ldflags '-s -w' -o (Join-Path $out 'trayspool-cert.exe') ./cmd/trayspool-cert
    }

    # Licences of the Go code in the DLL and the two programs: Go's own and each module's.
    $env:CGO_ENABLED = '1'
    $goRoot = (& go env GOROOT).Trim()
    Copy-Licenses $goRoot (Join-Path $licenses 'go\go') 'Go'
    $modules = @(& go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}}|{{.Dir}}{{end}}{{end}}' ./cmd/trayspool-core ./cmd/trayspool-launch ./cmd/trayspool-cert |
            Where-Object { $_ } | Sort-Object -Unique)
    if ($LASTEXITCODE -ne 0) { throw 'go list failed' }
    foreach ($m in $modules) {
        $path, $dir = $m -split '\|', 2
        Copy-Licenses $dir (Join-Path $licenses ('go\' + ($path -replace '/', '_'))) $path
    }
    New-Item -ItemType Directory -Path (Join-Path $licenses 'fonts') | Out-Null
    Copy-Item -LiteralPath (Join-Path $repo 'render\fonts\OFL.txt') -Destination (Join-Path $licenses 'fonts')

    # 3. The Flutter app, which bundles the DLL and pdfium.dll from app\windows\core.
    Push-Location $app
    try {
        Invoke-Checked 'flutter build windows' {
            flutter build windows --release --build-name $Version "--dart-define=TRAYSPOOL_VERSION=$Version"
        }
    } finally {
        Pop-Location
    }
    foreach ($f in 'trayspool.exe', 'flutter_windows.dll', 'trayspool_core.dll', 'pdfium.dll') {
        if (-not (Test-Path -LiteralPath (Join-Path $release $f))) { throw "the Flutter build has no $f in $release" }
    }
    if (@(Get-ChildItem -LiteralPath $release -Filter '*nativeapi*.dll').Count -eq 0) {
        throw "the Flutter build has no nativeapi DLL (tray and window) in $release"
    }

    # Licences of the native code the app links: nativeapi (tray and window) and the WebView2 SDK's
    # loader. Flutter's, Dart's and every Dart package's are also in data\flutter_assets\NOTICES.Z.
    $packageConfig = Join-Path $app '.dart_tool\package_config.json'
    $packages = (Get-Content -LiteralPath $packageConfig -Raw | ConvertFrom-Json).packages
    foreach ($name in 'cnativeapi', 'nativeapi') {
        $pkg = @($packages | Where-Object { $_.name -eq $name })
        if ($pkg.Count -ne 1) { throw "$name is not in $packageConfig" }
        $uri = [Uri]::new([Uri]::new($packageConfig), [string]$pkg[0].rootUri)
        Copy-Licenses $uri.LocalPath (Join-Path $licenses $name) $name
        $cxx = Join-Path $uri.LocalPath 'cxx_impl'
        if (Test-Path -LiteralPath (Join-Path $cxx 'LICENSE')) { Copy-Licenses $cxx (Join-Path $licenses "$name\cxx_impl") "$name cxx_impl" }
    }
    $webview2 = @(Get-ChildItem -LiteralPath (Join-Path $app 'build\windows\x64') -Directory -Filter 'webview2-*')
    if ($webview2.Count -ne 1) { throw 'expected one WebView2 SDK folder in app\build\windows\x64' }
    Copy-Licenses $webview2[0].FullName (Join-Path $licenses 'webview2') 'the WebView2 SDK'
    $flutterRoot = Split-Path -Parent (Split-Path -Parent (Get-Command flutter).Source)
    Copy-Licenses $flutterRoot (Join-Path $licenses 'flutter') 'Flutter'
    Copy-Licenses (Join-Path $flutterRoot 'bin\cache\dart-sdk') (Join-Path $licenses 'dart') 'the Dart SDK'
    Set-Content -LiteralPath (Join-Path $licenses 'README.txt') -Encoding Ascii -Value @(
        'Licences of the software TraySpool includes, one folder each.',
        'The licences of Flutter, its engine and every Dart package the app uses are also in',
        '..\data\flutter_assets\NOTICES.Z (a zlib-compressed text file).'
    )

    # 4. The folder users unzip: install files, launcher, certificate tool and app-<Version>,
    # with the Visual C++ runtime beside trayspool.exe (app-local, so the PC needs no VC++
    # redistributable).
    Copy-Item -LiteralPath $release -Destination $appDir -Recurse
    $crt = Find-VCRuntime
    Write-Host "Visual C++ runtime from $crt"
    foreach ($f in $vcRuntime) {
        Copy-Item -LiteralPath (Join-Path $crt $f) -Destination $appDir -Force
        if (-not (Test-Path -LiteralPath (Join-Path $appDir $f))) { throw "$f is missing from $appDir" }
    }
    $msvcLicenses = Join-Path $licenses 'msvc'
    New-Item -ItemType Directory -Path $msvcLicenses | Out-Null
    foreach ($f in @(Get-ChildItem -LiteralPath (Split-Path -Parent (Split-Path -Parent $crt)) -File |
                Where-Object { $_.Name -match '(?i)licen[cs]e|eula|redist.*\.txt' })) {
        Copy-Item -LiteralPath $f.FullName -Destination $msvcLicenses
    }
    Set-Content -LiteralPath (Join-Path $msvcLicenses 'README.txt') -Encoding Ascii -Value @(
        "$($vcRuntime -join ', ') are the Microsoft Visual C++ runtime, copied from",
        "$crt.",
        'Copyright (c) Microsoft Corporation. They are Distributable Code under the Microsoft Visual',
        'Studio license terms (https://visualstudio.microsoft.com/license-terms/), listed as',
        'redistributable in https://learn.microsoft.com/visualstudio/releases/2022/redistribution.'
    )
    Copy-Item -LiteralPath $licenses -Destination (Join-Path $appDir 'licenses') -Recurse
    foreach ($f in 'install.ps1', 'trust-cert.ps1', 'uninstall.ps1', 'Install TraySpool.cmd', 'Uninstall TraySpool.cmd') {
        Copy-Item -LiteralPath (Join-Path $repo "install\$f") -Destination $out
    }

    # 5. The zip, with / in entry names (the updater and every unzip tool expect it).
    Add-Type -AssemblyName System.IO.Compression
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $outFull = (Resolve-Path -LiteralPath $out).Path
    $stream = [IO.File]::Open($zip, [IO.FileMode]::CreateNew)
    try {
        $archive = New-Object IO.Compression.ZipArchive($stream, [IO.Compression.ZipArchiveMode]::Create)
        try {
            foreach ($f in Get-ChildItem -LiteralPath $outFull -Recurse -File) {
                $entry = "TraySpool-$Version/" + $f.FullName.Substring($outFull.Length + 1).Replace('\', '/')
                [void][IO.Compression.ZipFileExtensions]::CreateEntryFromFile($archive, $f.FullName, $entry, [IO.Compression.CompressionLevel]::Optimal)
            }
        } finally {
            $archive.Dispose()
        }
    } finally {
        $stream.Dispose()
    }
    $size = (Get-Item -LiteralPath $zip).Length
    if ($size -gt $maxZipBytes) {
        Remove-Item -LiteralPath $zip -Force
        throw ('the zip is {0:N1} MB, over the 60 MB limit' -f ($size / 1MB))
    }
    $sha = (Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash.ToLowerInvariant()
    Write-Host ''
    Write-Host ('Built {0} ({1:N1} MB)' -f $zip, ($size / 1MB))
    Write-Host "SHA-256 $sha"
    Write-Host "Manifest URL $ManifestUrl"
    Write-Host ('Updates: ' + $(if ($UpdateKey) { 'on' } else { 'off (no -UpdateKey)' }))
} finally {
    Pop-Location
    foreach ($name in $savedEnv.Keys) {
        [Environment]::SetEnvironmentVariable($name, $savedEnv[$name], 'Process')
    }
    if (Test-Path -LiteralPath $licenses) { Remove-Item -LiteralPath $licenses -Recurse -Force -ErrorAction SilentlyContinue }
}
