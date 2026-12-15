# Installs TraySpool for the current Windows user, from the folder this script is in (the
# unzipped release). Safe to run again: it repairs or upgrades an existing install.
#   - the app goes to %LOCALAPPDATA%\Programs\TraySpool, its data to %LOCALAPPDATA%\TraySpool;
#   - it makes a certificate for 127.0.0.1 on this PC and asks Windows, in one admin prompt, to
#     trust that one certificate (never a certificate authority). Declining it leaves secure
#     (wss://) connections off; everything else works;
#   - TraySpool starts at sign-in and is in the Start menu.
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
$powershell = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'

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

# 3. The certificate for wss://127.0.0.1:17891, made on this PC. Its private key stays here.
$secure = 'off'
$secureWhy = ''
$thumbprint = ''
$certJson = & (Join-Path $root 'trayspool-cert.exe') make $tlsDir
if ($LASTEXITCODE -eq 0) {
    $thumbprint = [string](($certJson | Out-String) | ConvertFrom-Json).Thumbprint
} else {
    $secureWhy = 'the certificate could not be made'
}

# 4. Trust it: the one admin prompt.
if ($thumbprint) {
    if (Test-Trusted $thumbprint) {
        $secure = 'on'
    } else {
        Write-Host ''
        Write-Host 'Windows will now ask for permission to trust the certificate TraySpool just made on this PC.'
        Write-Host 'It is for 127.0.0.1 (this PC only) and is not a certificate authority. Say No to skip secure connections.'
        $trust = Join-Path $root 'trust-cert.ps1'
        $cer = Join-Path $tlsDir 'cert.cer'
        try {
            $p = Start-Process -FilePath $powershell -Verb RunAs -Wait -PassThru -ArgumentList @(
                '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', "`"$trust`"", '-CerPath', "`"$cer`"")
            if (Test-Trusted $thumbprint) {
                $secure = 'on'
            } else {
                $secureWhy = "trusting the certificate failed (exit code $($p.ExitCode))"
            }
        } catch {
            $secureWhy = 'the admin prompt was declined'
        }
    }
}

# 5. Start at sign-in, and a Start-menu shortcut, both through the launcher.
if (-not (Test-Path -LiteralPath $runKey)) { New-Item -Path $runKey | Out-Null }
Set-ItemProperty -LiteralPath $runKey -Name 'TraySpool' -Value "`"$launcher`" --background"
$shell = New-Object -ComObject WScript.Shell
$lnk = $shell.CreateShortcut($shortcut)
$lnk.TargetPath = $launcher
$lnk.Arguments = '--background'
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
