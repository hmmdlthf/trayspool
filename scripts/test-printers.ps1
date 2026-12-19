# Creates the two file-backed test printers that the winspool tests print to:
#   "TraySpool Test Raw"          -> C:\trayspool-test\raw.prn
#   "TraySpool Test <Unicode>"    -> C:\trayspool-test\unicode.prn  (name spelled out below)
# Both use the in-box "Generic / Text Only" driver. Safe to run again: anything already right is
# left alone and anything wrong is fixed. Run in an elevated Windows PowerShell 5.1:
#   powershell -ExecutionPolicy Bypass -File scripts\test-printers.ps1
#Requires -RunAsAdministrator

$ErrorActionPreference = 'Stop'

$dir = 'C:\trayspool-test'
$driver = 'Generic / Text Only'

# Windows PowerShell 5.1 reads a .ps1 without a BOM as ANSI, so the Unicode name is built from
# code points and this file stays plain ASCII: U+00DC U+006E U+00EF "code " U+0D9A U+0DA9 U+0DDA.
$unicodeName = 'TraySpool Test ' + (-join ([char[]](0x00DC, 0x006E, 0x00EF))) + 'code ' +
    (-join ([char[]](0x0D9A, 0x0DA9, 0x0DDA)))

$printers = @(
    @{ Name = 'TraySpool Test Raw'; Port = Join-Path $dir 'raw.prn' },
    @{ Name = $unicodeName; Port = Join-Path $dir 'unicode.prn' }
)

if (-not (Test-Path -LiteralPath $dir)) {
    New-Item -ItemType Directory -Path $dir | Out-Null
}
# The spooler writes the files as SYSTEM; the tests read and delete them as the user.
# S-1-5-32-545 is BUILTIN\Users, named by SID so this works in any language.
& icacls.exe $dir /grant '*S-1-5-32-545:(OI)(CI)M' | Out-Null
if ($LASTEXITCODE -ne 0) { throw "icacls failed on $dir" }

if (-not (Get-PrinterDriver -Name $driver -ErrorAction SilentlyContinue)) {
    Add-PrinterDriver -Name $driver
}

foreach ($p in $printers) {
    if (-not (Get-PrinterPort -Name $p.Port -ErrorAction SilentlyContinue)) {
        Add-PrinterPort -Name $p.Port   # a Local Port whose name is a file path writes to that file
    }
    $existing = Get-Printer -Name $p.Name -ErrorAction SilentlyContinue
    if (-not $existing) {
        Add-Printer -Name $p.Name -DriverName $driver -PortName $p.Port
        Write-Host "Added printer '$($p.Name)' -> $($p.Port)"
    } elseif ($existing.DriverName -ne $driver -or $existing.PortName -ne $p.Port) {
        Set-Printer -Name $p.Name -DriverName $driver -PortName $p.Port
        Write-Host "Fixed printer '$($p.Name)' -> $($p.Port)"
    } else {
        Write-Host "Printer '$($p.Name)' is ready -> $($p.Port)"
    }
}
