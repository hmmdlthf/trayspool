# Installs TraySpool for the current Windows user, from the folder this script is in (the
# unzipped release). Safe to run again: it repairs or upgrades an existing install.
#   - the app goes to %LOCALAPPDATA%\Programs\TraySpool, its data to %LOCALAPPDATA%\TraySpool;
#   - it makes a certificate for 127.0.0.1 on this PC and asks Windows, in one admin prompt, to
#     trust that one certificate (never a certificate authority) in LocalMachine\Root.
#     Declining it leaves secure (wss://) connections off; everything else works;
#   - TraySpool starts at sign-in, hidden in the tray, and is in the Start menu.
# Run it with "Install TraySpool.cmd", or:
#   powershell -NoProfile -ExecutionPolicy Bypass -File install.ps1
# Windows PowerShell 5.1. Runs as the user, without admin rights.

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

$root = Join-Path $env:LOCALAPPDATA 'Programs\TraySpool'
$tlsDir = Join-Path $env:LOCALAPPDATA 'TraySpool\tls'
$launcher = Join-Path $root 'trayspool-launch.exe'
$runKey = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run'
$shortcut = Join-Path ([Environment]::GetFolderPath('Programs')) 'TraySpool.lnk'

# Test-TraySpoolCert, Invoke-TraySpoolTrust and the thumbprint helpers.
. (Join-Path $PSScriptRoot 'trust-cert.ps1')

# Stops every TraySpool process started from $root (the app, its launcher) and waits for them.
function Stop-TraySpool {
    $prefix = $root.TrimEnd('\') + '\'
    $procs = @(Get-Process -Name 'trayspool', 'trayspool-launch' -ErrorAction SilentlyContinue | Where-Object {
            $_.Path -and $_.Path.StartsWith($prefix, [StringComparison]::OrdinalIgnoreCase)
        })
    if ($procs.Count -eq 0) { return }
    Write-Host 'Stopping the running TraySpool...'
    $procs | Stop-Process -Force -ErrorAction SilentlyContinue
    $procs | Wait-Process -Timeout 15 -ErrorAction SilentlyContinue
}

function Test-Trusted([string]$Thumbprint) {
    return [bool](Test-Path -LiteralPath "Cert:\LocalMachine\Root\$Thumbprint")
}

$here = $PSScriptRoot
$appFolders = @(Get-ChildItem -LiteralPath $here -Directory | Where-Object { $_.Name -match '^app-\d+\.\d+\.\d+$' })
if ($appFolders.Count -ne 1 -or -not (Test-Path -LiteralPath (Join-Path $appFolders[0].FullName 'trayspool.exe'))) {
    throw "Run this from the unzipped TraySpool folder: $here should hold one app-<version> folder with trayspool.exe in it."
}
$appName = $appFolders[0].Name
$version = $appName.Substring(4)
if ([IO.Path]::GetFullPath($here).TrimEnd('\') -ieq [IO.Path]::GetFullPath($root).TrimEnd('\')) {
    throw 'Run "Install TraySpool" from the folder you unzipped, not from the installed TraySpool folder.'
}

Write-Host "Installing TraySpool $version for $env:USERNAME"

# 1. Stop a running TraySpool.
Stop-TraySpool

# 2. Copy the files, point "current" at this version, and unblock them (they came from a download).
New-Item -ItemType Directory -Path $root -Force | Out-Null
foreach ($old in Get-ChildItem -LiteralPath $root -Directory | Where-Object { $_.Name -match '^app-\d+\.\d+\.\d+(\.tmp)?$' -or $_.Name -eq 'download' }) {
    Remove-Item -LiteralPath $old.FullName -Recurse -Force -ErrorAction SilentlyContinue
}
if (Test-Path -LiteralPath (Join-Path $root $appName)) {
    throw "Could not replace $(Join-Path $root $appName): a file in it is in use. Close TraySpool and run the installer again."
}
Copy-Item -LiteralPath $appFolders[0].FullName -Destination (Join-Path $root $appName) -Recurse
foreach ($f in 'trayspool-launch.exe', 'trayspool-cert.exe', 'trust-cert.ps1', 'uninstall.ps1', 'Uninstall TraySpool.cmd') {
    Copy-Item -LiteralPath (Join-Path $here $f) -Destination $root -Force
}
[IO.File]::WriteAllText((Join-Path $root 'current'), $appName)
Get-ChildItem -LiteralPath $root -Recurse -File | Unblock-File

# 3. The certificate for wss://127.0.0.1:17891, made on this PC. Its private key stays here. When
# it replaces an older one, the older thumbprint is recorded so that step 4 untrusts it.
$secure = 'off'
$secureWhy = ''
$cert = $null
$before = $null
try { $before = Get-TraySpoolCert $tlsDir } catch { $before = $null }
$certJson = & (Join-Path $root 'trayspool-cert.exe') make $tlsDir
if ($LASTEXITCODE -ne 0) {
    $secureWhy = 'the certificate could not be made'
} else {
    $thumbprint = [string](($certJson | Out-String) | ConvertFrom-Json).Thumbprint
    try { $cert = Get-TraySpoolCert $tlsDir } catch { $cert = $null }
    if ($before -and $before.Thumbprint -ne $thumbprint) { Add-PreviousThumbprint $tlsDir $before.Thumbprint }
    if (-not $cert -or $cert.Thumbprint -ne $thumbprint) {
        $secureWhy = 'the certificate file does not match the certificate that was made'
        $cert = $null
    } else {
        $why = Test-TraySpoolCert $cert
        if ($why) {
            $secureWhy = "the certificate is not valid: $why"
            $cert = $null
        }
    }
}

# 4. Trust it, and untrust this user's older ones: the one admin prompt, only when needed.
if ($cert) {
    $stale = @(Get-PreviousThumbprints $tlsDir | Where-Object { Test-Trusted $_ })
    if ((Test-Trusted $cert.Thumbprint) -and $stale.Count -eq 0) {
        $secure = 'on'
    } else {
        Write-Host ''
        Write-Host 'Windows will now ask for permission to trust the certificate TraySpool just made on this PC.'
        Write-Host 'It is for 127.0.0.1 (this PC only) and is not a certificate authority. Say No to skip secure connections.'
        $failed = Invoke-TraySpoolTrust $cert $stale
        Update-PreviousThumbprints $tlsDir
        if (Test-Trusted $cert.Thumbprint) {
            $secure = 'on'
        } elseif ($failed) {
            $secureWhy = $failed
        } else {
            $secureWhy = 'the certificate was not added'
        }
    }
}

# 5. Start at sign-in (hidden, in the tray), and a Start-menu shortcut that opens the window,
# both through the launcher.
if (-not (Test-Path -LiteralPath $runKey)) { New-Item -Path $runKey | Out-Null }
Set-ItemProperty -LiteralPath $runKey -Name 'TraySpool' -Value "`"$launcher`" --background"
$shell = New-Object -ComObject WScript.Shell
$lnk = $shell.CreateShortcut($shortcut)
$lnk.TargetPath = $launcher
$lnk.WorkingDirectory = $root
$lnk.Description = 'TraySpool: print from websites to this computer''s printers'
$lnk.Save()

# 6. Start it.
Start-Process -FilePath $launcher -ArgumentList '--background' -WorkingDirectory $root

Write-Host ''
Write-Host "TraySpool $version is installed and running. Its icon is in the notification area, by the clock."
Write-Host "  Installed in:      $root"
Write-Host '  Starts at sign-in: yes'
Write-Host '  Print address:     ws://127.0.0.1:17890'
if ($secure -eq 'on') {
    Write-Host '  Secure connections: on (wss://127.0.0.1:17891)'
} else {
    Write-Host "  Secure connections: off ($secureWhy). Sites on http and most https sites still work."
    Write-Host '  To turn them on, run "Install TraySpool" again and say Yes to the admin prompt.'
}
