# Shared by install.ps1 and uninstall.ps1, which dot-source it from their own folder:
#   . (Join-Path $PSScriptRoot 'trust-cert.ps1')
# It trusts TraySpool's local certificate in LocalMachine\Root, or stops trusting it, through one
# elevated PowerShell (the one admin prompt). The elevated PowerShell reads no file: its whole
# script, with the certificate (DER, base64) and the thumbprints, is built here, in memory, and
# passed as -EncodedCommand. It only adds the certificate trayspool-cert makes: self-signed
# "CN=TraySpool local (127.0.0.1)", not a CA, SAN exactly IP:127.0.0.1 and DNS:localhost, an
# ECDSA P-256 key, valid for at most 5 years. It only removes certificates by thumbprint: this
# user's current one and the earlier ones recorded in this user's tls folder, never another
# Windows user's. Windows PowerShell 5.1.

$TraySpoolCertSubject = 'CN=TraySpool local (127.0.0.1)'

# Test-TraySpoolCert returns '' for a certificate TraySpool may trust, otherwise why not. It runs
# here and again, from this same text, inside the elevated PowerShell.
$TraySpoolCertCheck = @'
# Reads a DER length at $Pos (a [ref]) and moves $Pos past it.
function Read-DerLength([byte[]]$Bytes, [ref]$Pos) {
    $n = [int]$Bytes[$Pos.Value]
    $Pos.Value = $Pos.Value + 1
    if ($n -lt 0x80) { return $n }
    $count = $n - 0x80
    if ($count -lt 1 -or $count -gt 2) { throw 'bad DER length' }
    $n = 0
    for ($k = 0; $k -lt $count; $k++) {
        $n = ($n * 256) + [int]$Bytes[$Pos.Value]
        $Pos.Value = $Pos.Value + 1
    }
    return $n
}

# The names in a subjectAltName extension's value (GeneralNames, a SEQUENCE OF GeneralName):
# "DNS:<name>" for dNSName [2], "IP:<a.b.c.d>" for a 4-byte iPAddress [7], "other:<tag>" otherwise.
function Get-SanNames([byte[]]$Der) {
    if ($Der.Length -lt 2 -or $Der[0] -ne 0x30) { throw 'the SAN is not a sequence' }
    $pos = 1
    $len = Read-DerLength $Der ([ref]$pos)
    $end = $pos + $len
    if ($end -ne $Der.Length) { throw 'the SAN has a bad length' }
    $names = @()
    while ($pos -lt $end) {
        $tag = [int]$Der[$pos]
        $pos = $pos + 1
        $len = Read-DerLength $Der ([ref]$pos)
        if ($len -lt 1 -or $pos + $len -gt $end) { throw 'the SAN has a bad name' }
        $value = [byte[]]($Der[$pos..($pos + $len - 1)])
        $pos = $pos + $len
        if ($tag -eq 0x82) {
            $names += 'DNS:' + [Text.Encoding]::ASCII.GetString($value)
        } elseif ($tag -eq 0x87 -and $len -eq 4) {
            $names += 'IP:' + ($value -join '.')
        } else {
            $names += ('other:{0:X2}' -f $tag)
        }
    }
    return $names
}

function Test-TraySpoolCert([Security.Cryptography.X509Certificates.X509Certificate2]$Cert) {
    $subject = 'CN=TraySpool local (127.0.0.1)'
    if ($Cert.Subject -ne $subject -or $Cert.Issuer -ne $subject) {
        return "it is not TraySpool's self-signed certificate (subject '$($Cert.Subject)', issuer '$($Cert.Issuer)')"
    }
    if ($Cert.HasPrivateKey) { return 'it carries a private key' }
    if ($Cert.PublicKey.Oid.Value -ne '1.2.840.10045.2.1' -or
        [BitConverter]::ToString($Cert.PublicKey.EncodedParameters.RawData) -ne '06-08-2A-86-48-CE-3D-03-01-07') {
        return 'its key is not ECDSA P-256'
    }
    if (($Cert.NotAfter - $Cert.NotBefore).TotalDays -gt 1828) { return 'it is valid for more than 5 years' }
    $basic = @($Cert.Extensions | Where-Object { $_ -is [Security.Cryptography.X509Certificates.X509BasicConstraintsExtension] })
    if ($basic.Count -ne 1 -or $basic[0].CertificateAuthority) { return 'it is, or may be, a certificate authority' }
    $san = @($Cert.Extensions | Where-Object { $_.Oid.Value -eq '2.5.29.17' })
    if ($san.Count -ne 1) { return 'it has no subject alternative name' }
    try {
        $names = @(Get-SanNames $san[0].RawData)
    } catch {
        return "its subject alternative name can't be read: $($_.Exception.Message)"
    }
    $sorted = ($names | Sort-Object) -join ','
    if ($sorted -ne 'DNS:localhost,IP:127.0.0.1') { return "its names are '$sorted', not IP:127.0.0.1 and DNS:localhost only" }
    return ''
}
'@
. ([ScriptBlock]::Create($TraySpoolCertCheck))

# This user's TraySpool certificate in $TlsDir (cert.cer), or $null when there is none.
function Get-TraySpoolCert([string]$TlsDir) {
    $cer = Join-Path $TlsDir 'cert.cer'
    if (-not (Test-Path -LiteralPath $cer -PathType Leaf)) { return $null }
    return New-Object Security.Cryptography.X509Certificates.X509Certificate2(, [IO.File]::ReadAllBytes($cer))
}

# $TlsDir\previous-thumbprints.txt lists this user's earlier certificates, one thumbprint a line,
# until they are no longer trusted.
function Get-PreviousThumbprintFile([string]$TlsDir) { return (Join-Path $TlsDir 'previous-thumbprints.txt') }

function Get-PreviousThumbprints([string]$TlsDir) {
    $file = Get-PreviousThumbprintFile $TlsDir
    if (-not (Test-Path -LiteralPath $file)) { return @() }
    return @(Get-Content -LiteralPath $file | ForEach-Object { $_.Trim().ToUpperInvariant() } |
            Where-Object { $_ -match '^[0-9A-F]{40}$' } | Sort-Object -Unique)
}

function Add-PreviousThumbprint([string]$TlsDir, [string]$Thumbprint) {
    if ($Thumbprint -notmatch '^[0-9A-F]{40}$') { return }
    $all = @(@(Get-PreviousThumbprints $TlsDir) + $Thumbprint | Sort-Object -Unique)
    [IO.File]::WriteAllLines((Get-PreviousThumbprintFile $TlsDir), [string[]]$all)
}

# Keeps in the previous-thumbprints file only those still in LocalMachine\Root.
function Update-PreviousThumbprints([string]$TlsDir) {
    $file = Get-PreviousThumbprintFile $TlsDir
    $left = @(Get-PreviousThumbprints $TlsDir | Where-Object { Test-Path -LiteralPath "Cert:\LocalMachine\Root\$_" })
    if ($left.Count -eq 0) {
        Remove-Item -LiteralPath $file -Force -ErrorAction SilentlyContinue
    } else {
        [IO.File]::WriteAllLines($file, [string[]]$left)
    }
}

# Runs one elevated PowerShell that removes from LocalMachine\Root the certificates whose
# thumbprints are in $Remove (and only those with TraySpool's subject), then, when $Cert is
# given, checks it again and adds it. Returns '' when that worked, otherwise why not.
function Invoke-TraySpoolTrust([Security.Cryptography.X509Certificates.X509Certificate2]$Cert, [string[]]$Remove) {
    $der = ''
    $add = ''
    if ($Cert) {
        $der = [Convert]::ToBase64String($Cert.RawData)
        $add = $Cert.Thumbprint.ToUpperInvariant()
    }
    $thumbs = @($Remove | ForEach-Object { ([string]$_).ToUpperInvariant() } |
            Where-Object { $_ -and $_ -ne $add } | Sort-Object -Unique)
    # Only base64 and hex go into the script text.
    if ($der -notmatch '^[A-Za-z0-9+/=]*$' -or $add -notmatch '^([0-9A-F]{40})?$') { throw 'bad certificate data' }
    foreach ($t in $thumbs) { if ($t -notmatch '^[0-9A-F]{40}$') { throw "bad thumbprint '$t'" } }
    $removeList = ($thumbs | ForEach-Object { "'$_'" }) -join ','

    $script = $TraySpoolCertCheck + @"

Set-StrictMode -Version Latest
`$ErrorActionPreference = 'Stop'
`$subject = 'CN=TraySpool local (127.0.0.1)'
`$der = '$der'
`$add = '$add'
`$remove = @($removeList)
`$store = New-Object Security.Cryptography.X509Certificates.X509Store('Root', 'LocalMachine')
try {
    `$store.Open([Security.Cryptography.X509Certificates.OpenFlags]::ReadWrite)
    `$cert = `$null
    if (`$der) {
        `$cert = New-Object Security.Cryptography.X509Certificates.X509Certificate2(, [Convert]::FromBase64String(`$der))
        `$why = Test-TraySpoolCert `$cert
        if (`$why) { throw "TraySpool will not trust this certificate: `$why" }
        if (`$cert.Thumbprint -ne `$add) { throw 'the certificate is not the one asked for' }
    }
    foreach (`$t in `$remove) {
        foreach (`$c in @(`$store.Certificates.Find([Security.Cryptography.X509Certificates.X509FindType]::FindByThumbprint, `$t, `$false))) {
            if (`$c.Subject -eq `$subject) {
                `$store.Remove(`$c)
                Write-Host "Removed TraySpool certificate `$t"
            }
        }
    }
    if (`$cert) {
        `$store.Add(`$cert)
        Write-Host "Trusted TraySpool certificate `$add for 127.0.0.1"
    }
} catch {
    Write-Host "TraySpool could not change the trusted certificates: `$(`$_.Exception.Message)"
    Read-Host 'Press Enter to close'
    exit 1
} finally {
    `$store.Close()
}
exit 0
"@
    $encoded = [Convert]::ToBase64String([Text.Encoding]::Unicode.GetBytes($script))
    $powershell = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
    try {
        $p = Start-Process -FilePath $powershell -Verb RunAs -Wait -PassThru -ArgumentList @(
            '-NoProfile', '-ExecutionPolicy', 'Bypass', '-EncodedCommand', $encoded)
    } catch {
        return 'the admin prompt was declined'
    }
    if ($p.ExitCode -ne 0) { return "changing the trusted certificates failed (exit code $($p.ExitCode))" }
    return ''
}
