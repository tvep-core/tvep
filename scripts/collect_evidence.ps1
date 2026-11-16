# Collect audit evidence for investor / due-diligence review.
#
# WHY THIS FILE IS ASCII-ONLY:
#   Windows PowerShell 5.1 decodes UTF-8-without-BOM as ANSI (GBK on zh-CN), and a
#   swallowed byte can eat the next ASCII char (closing quote/brace), producing bogus
#   parse errors before any logic runs. Keep every byte ASCII.
#
# WHAT IT PRODUCES (under docs\evidence\):
#   verify-<stamp>.json   structured verification report (events / chain / revocations / security counts)
#   verify-<stamp>.txt    same check, human readable
#   health-<stamp>.json   GET /api/v1/health?deep=1 response (chain + revocation integrity)
#   manifest-<stamp>.txt  SHA256 of every file above + timestamp + tool versions
#
# WHAT IT DOES NOT PRODUCE:
#   - no signature, no third-party notarization: these are SELF-REPORTED files.
#     Anyone with file write access could regenerate them. Pair with the git commit
#     hash and the offline backup (scripts\backup_audit.ps1) for a real chain of custody.
#
# USAGE:
#   powershell -ExecutionPolicy Bypass -File .\scripts\collect_evidence.ps1
#   powershell -ExecutionPolicy Bypass -File .\scripts\collect_evidence.ps1 -Data .\data\audit.db -BaseUrl http://127.0.0.1:8080
#
# NOTE: runs on Windows PowerShell 5.1 (command name: powershell) and on PowerShell 7 (pwsh).
#       Commands above use the 5.1 form on purpose -- pwsh is NOT preinstalled on Windows.

[CmdletBinding()]
param(
    [string]$Data = '',
    [string]$BaseUrl = 'http://127.0.0.1:8080',
    [string]$OutDir = ''
)

$ErrorActionPreference = 'Stop'

$repoRoot = Split-Path -Parent $PSScriptRoot
if (-not $Data)    { $Data = Join-Path $repoRoot 'data\audit.db' }
if (-not $OutDir)  { $OutDir = Join-Path $repoRoot 'docs\evidence' }

$stamp = Get-Date -Format 'yyyyMMdd-HHmmss'
if (-not (Test-Path -LiteralPath $OutDir)) {
    New-Item -ItemType Directory -Path $OutDir -Force | Out-Null
}

$verifyJson = Join-Path $OutDir "verify-$stamp.json"
$verifyTxt  = Join-Path $OutDir "verify-$stamp.txt"
$healthJson = Join-Path $OutDir "health-$stamp.json"
$manifest   = Join-Path $OutDir "manifest-$stamp.txt"

function Write-Step([string]$msg) { Write-Host "[evidence] $msg" }

if (-not (Test-Path -LiteralPath $Data)) {
    throw "Audit db not found: $Data"
}

# ---------- 1. structured verification report ----------
Write-Step "kernelctl -verify-only -json"
Push-Location $repoRoot
try {
    $json = & go run ./cmd/kernelctl -verify-only -json -data $Data 2>&1
    $exit1 = $LASTEXITCODE
    $json | Out-File -FilePath $verifyJson -Encoding utf8

    $txt = & go run ./cmd/kernelctl -verify-only -data $Data 2>&1
    $exit2 = $LASTEXITCODE
    $txt | Out-File -FilePath $verifyTxt -Encoding utf8
}
finally {
    Pop-Location
}

Write-Step "verify exit codes: json=$exit1 text=$exit2"

# ---------- 2. live deep health (optional: needs apiserver running) ----------
$healthNote = 'skipped (server not reachable)'
try {
    $resp = & curl.exe -s --max-time 5 "$BaseUrl/api/v1/health?deep=1"
    if ($LASTEXITCODE -eq 0 -and $resp) {
        $resp | Out-File -FilePath $healthJson -Encoding utf8
        $healthNote = 'captured'
    }
}
catch {
    $healthNote = "failed: $($_.Exception.Message)"
}
Write-Step "deep health: $healthNote"

# ---------- 3. manifest with hashes ----------
$lines = New-Object System.Collections.Generic.List[string]
$lines.Add("generated_at`t$(Get-Date -Format o)")
$lines.Add("data_path`t$Data")
$lines.Add("base_url`t$BaseUrl")
$lines.Add("verify_exit_json`t$exit1")
$lines.Add("verify_exit_text`t$exit2")
$lines.Add("deep_health`t$healthNote")
$lines.Add("")

Push-Location $repoRoot
try {
    $goVer = & go version 2>&1
}
finally {
    Pop-Location
}
$lines.Add("go_version`t$goVer")

try {
    $head = & git rev-parse HEAD 2>&1
    $lines.Add("git_head`t$head")
}
catch {
    $lines.Add("git_head`tunavailable")
}

$lines.Add("")
$lines.Add("file`tsha256`tbytes")
foreach ($f in @($verifyJson, $verifyTxt, $healthJson)) {
    if (Test-Path -LiteralPath $f) {
        $h = Get-FileHash -LiteralPath $f -Algorithm SHA256
        $len = (Get-Item -LiteralPath $f).Length
        $lines.Add("$(Split-Path -Leaf $f)`t$($h.Hash)`t$len")
    }
}

$lines | Out-File -FilePath $manifest -Encoding utf8

Write-Step "done"
Get-ChildItem -LiteralPath $OutDir -Filter "*-$stamp.*" |
    Select-Object Name, Length |
    Format-Table -AutoSize

if ($exit1 -ne 0) {
    Write-Host "[evidence] WARNING: verification FAILED (json exit=$exit1) - do not hand these files out" -ForegroundColor Red
    exit 1
}
exit 0
