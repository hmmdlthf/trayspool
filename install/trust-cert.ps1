# Trusts TraySpool's local certificate on this PC, or stops trusting it. It needs admin rights:
# install.ps1 and uninstall.ps1 start it elevated, which is the one admin prompt.
#   trust-cert.ps1 -CerPath <cert.cer>   add it to Trusted Root (LocalMachine\Root) and remove
#                                        older TraySpool certificates
#   trust-cert.ps1 -Remove               remove every TraySpool certificate from there
# It only ever adds the self-signed 127.0.0.1 certificate trayspool-cert made on this PC: it
# refuses a certificate authority, a certificate with another subject, or one not self-signed.
# Windows PowerShell 5.1.
param(
    [Parameter(Mandatory = $true, ParameterSetName = 'Trust')][string]$CerPath,
    [Parameter(Mandatory = $true, ParameterSetName = 'Remove')][switch]$Remove
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

$subject = 'CN=TraySpool local (127.0.0.1)'

$store = New-Object Security.Cryptography.X509Certificates.X509Store('Root', 'LocalMachine')
try {
    $store.Open([Security.Cryptography.X509Certificates.OpenFlags]::ReadWrite)
    $keep = ''
    if (-not $Remove) {
        $cert = New-Object Security.Cryptography.X509Certificates.X509Certificate2($CerPath)
        if ($cert.Subject -ne $subject -or $cert.Issuer -ne $subject) {
            throw "$CerPath is not TraySpool's self-signed certificate (subject '$($cert.Subject)', issuer '$($cert.Issuer)')"
        }
        foreach ($ext in $cert.Extensions) {
            if ($ext -is [Security.Cryptography.X509Certificates.X509BasicConstraintsExtension] -and $ext.CertificateAuthority) {
                throw "$CerPath is a certificate authority; TraySpool never trusts one"
            }
        }
        $keep = $cert.Thumbprint
    }
    foreach ($old in @($store.Certificates)) {
        if ($old.Subject -eq $subject -and $old.Thumbprint -ne $keep) {
            $store.Remove($old)
            Write-Host "Removed TraySpool certificate $($old.Thumbprint)"
        }
    }
    if ($keep) {
        $store.Add($cert)
        Write-Host "Trusted TraySpool certificate $keep for 127.0.0.1"
    }
} catch {
    # This window closes when the script ends: show the error first.
    Write-Host "TraySpool could not change the trusted certificates: $($_.Exception.Message)"
    Read-Host 'Press Enter to close'
    exit 1
} finally {
    $store.Close()
}
