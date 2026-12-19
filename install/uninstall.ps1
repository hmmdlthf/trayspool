# Uninstalls TraySpool for the current Windows user: stops it, removes start at sign-in, the
# Start-menu shortcut and %LOCALAPPDATA%\Programs\TraySpool, and stops trusting its certificate
# (one admin prompt). Settings, allowed sites and job history in %LOCALAPPDATA%\TraySpool are
# kept unless -RemoveData is given.
# Run it with "Uninstall TraySpool.cmd", or:
#   powershell -NoProfile -ExecutionPolicy Bypass -File uninstall.ps1 [-RemoveData]
# Windows PowerShell 5.1.
param(
    [switch]$RemoveData
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

$root = Join-Path $env:LOCALAPPDATA 'Programs\TraySpool'
$dataRoot = Join-Path $env:LOCALAPPDATA 'TraySpool'
$tlsDir = Join-Path $dataRoot 'tls'
$runKey = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run'
$shortcut = Join-Path ([Environment]::GetFolderPath('Programs')) 'TraySpool.lnk'
$powershell = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'

# Invoke-TraySpoolTrust and the thumbprint helpers, loaded before the install folder goes.
. (Join-Path $PSScriptRoot 'trust-cert.ps1')

# Stops every TraySpool process started from $root (the app, its launcher) and waits for them.
function Stop-TraySpool {
    $prefix = $root.TrimEnd('\') + '\'
    $procs = @(Get-Process -Name 'trayspool', 'trayspool-launch' -ErrorAction SilentlyContinue | Where-Object {
            $_.Path -and $_.Path.StartsWith($prefix, [StringComparison]::OrdinalIgnoreCase)
        })
    if ($procs.Count -eq 0) { return }
    Write-Host 'Stopping TraySpool...'
    $procs | Stop-Process -Force -ErrorAction SilentlyContinue
    $procs | Wait-Process -Timeout 15 -ErrorAction SilentlyContinue
}

# This user's TraySpool certificates still in LocalMachine\Root: the current one in the tls
# folder and the earlier ones recorded there. Never another Windows user's.
function Get-TrustedThumbprints {
    $thumbs = @(Get-PreviousThumbprints $tlsDir)
    try {
        $cert = Get-TraySpoolCert $tlsDir
        if ($cert) { $thumbs += $cert.Thumbprint.ToUpperInvariant() }
    } catch {
        Write-Host "TraySpool's certificate file can't be read: $($_.Exception.Message)"
    }
    return @($thumbs | Sort-Object -Unique | Where-Object { Test-Path -LiteralPath "Cert:\LocalMachine\Root\$_" })
}

Write-Host "Uninstalling TraySpool for $env:USERNAME"
# Not from inside the folder being removed.
Set-Location -LiteralPath $env:TEMP

Stop-TraySpool

Remove-ItemProperty -LiteralPath $runKey -Name 'TraySpool' -ErrorAction SilentlyContinue
if (Test-Path -LiteralPath $shortcut) { Remove-Item -LiteralPath $shortcut -Force }

# This user's certificates, by thumbprint.
$certs = 'none were trusted'
$trusted = @(Get-TrustedThumbprints)
if ($trusted.Count -gt 0) {
    Write-Host 'Windows will now ask for permission to stop trusting TraySpool''s certificate.'
    $failed = Invoke-TraySpoolTrust $null $trusted
    if ($failed) { Write-Host "Not removed: $failed." }
    Update-PreviousThumbprints $tlsDir
    if (@(Get-TrustedThumbprints).Count -eq 0) {
        $certs = 'removed'
    } else {
        $certs = 'still trusted: run "Uninstall TraySpool" again and say Yes to the admin prompt'
    }
}

# The install folder. Files still in use (this script's own window, say) are removed by a hidden
# helper once they are free, for up to two minutes.
$folder = 'removed'
if (Test-Path -LiteralPath $root) {
    Remove-Item -LiteralPath $root -Recurse -Force -ErrorAction SilentlyContinue
    if (Test-Path -LiteralPath $root) {
        $literal = $root.Replace("'", "''")
        $retry = "for (`$i = 0; `$i -lt 60; `$i++) { Start-Sleep -Seconds 2; Remove-Item -LiteralPath '$literal' -Recurse -Force -ErrorAction SilentlyContinue; if (-not (Test-Path -LiteralPath '$literal')) { break } }"
        $encoded = [Convert]::ToBase64String([Text.Encoding]::Unicode.GetBytes($retry))
        Start-Process -FilePath $powershell -WindowStyle Hidden -WorkingDirectory $env:TEMP -ArgumentList @(
            '-NoProfile', '-ExecutionPolicy', 'Bypass', '-EncodedCommand', $encoded)
        $folder = 'will be removed once this window closes'
    }
}

$data = 'kept (run uninstall.ps1 -RemoveData to remove it)'
if ($RemoveData -and $certs -like 'still trusted*') {
    # The tls folder says which certificates are this user's: keep it until they are removed.
    $data = 'kept, because the certificate is still trusted'
} elseif ($RemoveData) {
    Remove-Item -LiteralPath $dataRoot -Recurse -Force -ErrorAction SilentlyContinue
    if (Test-Path -LiteralPath $dataRoot) {
        $data = 'partly removed: some files were in use. Sign out and in, then delete the folder'
    } else {
        $data = 'removed'
    }
}

Write-Host ''
Write-Host 'TraySpool is uninstalled.'
Write-Host "  Program folder ($root): $folder"
Write-Host '  Start at sign-in and Start-menu shortcut: removed'
Write-Host "  TraySpool certificate: $certs"
Write-Host "  Settings, sites and history ($dataRoot): $data"
