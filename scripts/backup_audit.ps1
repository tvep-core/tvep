<#
.SYNOPSIS
    TVEP 2.0 audit-db cold backup: exclusive snapshot -> verify copy -> record hash -> rotate.

.DESCRIPTION
    WHY THIS FILE IS ASCII-ONLY (do not "restore" Chinese messages):
      Windows PowerShell 5.1 reads .ps1 files using the system ANSI code page (GBK on zh-CN)
      unless the file has a UTF-8 BOM. A UTF-8-without-BOM script containing non-ASCII text is
      mis-decoded into mojibake, and a swallowed trailing byte can eat the NEXT ASCII byte
      (a closing quote or brace), which surfaces as a bogus "unexpected token" parse error
      before any logic runs. Keeping every byte ASCII makes this script work under
      both Windows PowerShell 5.1 and PowerShell 7+ regardless of code page.
      If you want Chinese output, run it with pwsh 7 AND convert the file to UTF-8 with BOM.

    Design constraints (three of them; each one came from a real failure):

      1) bbolt is page-based. Copying while a writer is active can yield an INCONSISTENT
         snapshot. This script tries to take an exclusive read handle (FileShare.None) first.
         If it cannot, a writer exists: wait, then fail. Never "just copy it anyway".
         A bad backup is worse than no backup, because it makes people believe they have one.

      2) After copying, the copy MUST be opened and its hash chain recomputed
         (kernelctl -verify-only). If verification fails, delete the copy and exit 1.

      3) Every backup appends events / bytes / SHA256 to manifest.tsv, so you can later prove
         "how many events existed at backup time, and whether the copy was modified".

    Scope: single-node MVP. Multi-writer scenarios require an audit service
    (see docs/decisions.md decision 8 and README evolution plan).
    Do not run this concurrently on a shared network drive.

.PARAMETER DataPath
    Audit db path. Default: <repo>\data\audit.db

.PARAMETER BackupDir
    Backup directory. Default: <repo>\backup (excluded by .gitignore)

.PARAMETER Keep
    How many recent backups to keep. Default: 14

.PARAMETER KernelCtl
    Optional: path to a compiled kernelctl.exe. If omitted, uses <repo>\bin\kernelctl.exe
    when present, otherwise falls back to `go run ./cmd/kernelctl` (compiles first, slower).

.PARAMETER LockTimeoutMs
    Milliseconds to wait for the exclusive handle. Default: 5000

.EXAMPLE
    powershell -ExecutionPolicy Bypass -File .\scripts\backup_audit.ps1

.EXAMPLE
    powershell -ExecutionPolicy Bypass -File .\scripts\backup_audit.ps1 -Keep 30 -KernelCtl .\bin\kernelctl.exe

.NOTES
    Runs on Windows PowerShell 5.1 (command name: powershell) and on PowerShell 7 (pwsh).
    Examples above use the 5.1 form on purpose -- pwsh is NOT preinstalled on Windows.
    -ExecutionPolicy Bypass is required because the default policy (Restricted) blocks local .ps1.
#>
[CmdletBinding()]
param(
    [string]$DataPath,
    [string]$BackupDir,
    [int]$Keep = 14,
    [string]$KernelCtl = '',
    [int]$LockTimeoutMs = 5000
)

$ErrorActionPreference = 'Stop'

# Exit-code contract (so scheduled tasks / monitoring can tell the cases apart):
#   0 = success
#   1 = copy verification failed (bad copy removed)
#   2 = could not acquire exclusive handle (a writer holds the db) or other precondition error
# A single trap collapses every terminating error into one clean line, so scheduled-task
# logs do not fill up with PowerShell stack traces.
# NOTE: keep this file ASCII-only. Windows PowerShell 5.1 decodes UTF-8-without-BOM as ANSI,
#       and a swallowed trailing byte can eat the NEXT byte (e.g. the closing brace),
#       producing bogus "unexpected token" parse errors. See header for details.
trap {
    Write-Host "[backup] FAILED: $($_.Exception.Message)" -ForegroundColor Red
    exit 2
}

$repoRoot = Split-Path -Parent $PSScriptRoot
if (-not $DataPath) { $DataPath = Join-Path $repoRoot 'data\audit.db' }
if (-not $BackupDir) { $BackupDir = Join-Path $repoRoot 'backup' }

function Write-Step([string]$Message) { Write-Host "[backup] $Message" }

if (-not (Test-Path -LiteralPath $DataPath)) {
    throw "Audit db not found: $DataPath (run 'go run ./cmd/kernelctl' once to create it)."
}
if ($Keep -lt 1) { throw "-Keep must be >= 1 (got $Keep)." }

if (-not (Test-Path -LiteralPath $BackupDir)) {
    New-Item -ItemType Directory -Path $BackupDir | Out-Null
    Write-Step "created backup dir: $BackupDir"
}

# ---------- 1. exclusive read handle ----------
function Get-ExclusiveReadStream {
    param([string]$Path, [int]$TimeoutMs)

    $sw = [System.Diagnostics.Stopwatch]::StartNew()
    $lastError = $null
    while ($sw.ElapsedMilliseconds -lt $TimeoutMs) {
        try {
            return [System.IO.File]::Open(
                $Path,
                [System.IO.FileMode]::Open,
                [System.IO.FileAccess]::Read,
                [System.IO.FileShare]::None
            )
        }
        catch {
            $lastError = $_.Exception.Message
            Start-Sleep -Milliseconds 250
        }
    }
    throw "Cannot acquire exclusive read handle on '$Path'. A writer may still hold it. Stop the writer and retry. Last error: $lastError"
}

# ---------- 2. cold backup ----------
$stamp = Get-Date -Format 'yyyyMMdd-HHmmss'
$dest = Join-Path $BackupDir "audit-$stamp.db"
Write-Step "source: $DataPath"
Write-Step "dest:   $dest"

$srcStream = Get-ExclusiveReadStream -Path $DataPath -TimeoutMs $LockTimeoutMs
try {
    $dstStream = [System.IO.File]::Create($dest)
    try {
        $srcStream.CopyTo($dstStream)
    }
    finally {
        $dstStream.Dispose()
    }
}
finally {
    $srcStream.Dispose()
}

$sizeBytes = (Get-Item -LiteralPath $dest).Length
Write-Step "copied: $sizeBytes bytes"

# ---------- 3. verify the copy ----------
$exe = $null
if ($KernelCtl) {
    if (-not (Test-Path -LiteralPath $KernelCtl)) { throw "-KernelCtl not found: $KernelCtl" }
    $exe = $KernelCtl
}
else {
    $candidate = Join-Path $repoRoot 'bin\kernelctl.exe'
    if (Test-Path -LiteralPath $candidate) { $exe = $candidate }
}

Push-Location $repoRoot
try {
    if ($exe) {
        $output = & $exe -verify-only -data $dest 2>&1
    }
    else {
        $output = & go run ./cmd/kernelctl -verify-only -data $dest 2>&1
    }
    $exitCode = $LASTEXITCODE
}
finally {
    Pop-Location
}

if ($exitCode -ne 0) {
    Remove-Item -LiteralPath $dest -Force -ErrorAction SilentlyContinue
    Write-Step "verify FAILED (exit $exitCode); removed the bad copy"
    $output | ForEach-Object { Write-Host $_ }
    exit 1
}

# Parse the ASCII marker emitted by kernelctl (`events=<n>`), never the localized label.
$events = 'unknown'
foreach ($line in $output) {
    if ("$line" -match 'events=(\d+)') { $events = $Matches[1] }
}
if ($events -eq 'unknown') {
    Write-Step "WARN: could not parse events=<n> from kernelctl output; check kernelctl version."
}
Write-Step "verify OK: events=$events, chain consistent"

# ---------- 4. manifest ----------
$hash = (Get-FileHash -LiteralPath $dest -Algorithm SHA256).Hash
$manifest = Join-Path $BackupDir 'manifest.tsv'
if (-not (Test-Path -LiteralPath $manifest)) {
    Add-Content -LiteralPath $manifest -Value "backup_time`tevents`tbytes`tsha256`tfile" -Encoding UTF8
}
$record = "{0}`t{1}`t{2}`t{3}`t{4}" -f $stamp, $events, $sizeBytes, $hash, (Split-Path -Leaf $dest)
Add-Content -LiteralPath $manifest -Value $record -Encoding UTF8

# ---------- 5. rotation ----------
$old = Get-ChildItem -LiteralPath $BackupDir -Filter 'audit-*.db' |
    Sort-Object LastWriteTime -Descending |
    Select-Object -Skip $Keep
foreach ($file in $old) {
    Remove-Item -LiteralPath $file.FullName -Force
    Write-Step "rotated out: $($file.Name)"
}

Write-Step "done. kept latest $Keep, manifest: $manifest"
exit 0
