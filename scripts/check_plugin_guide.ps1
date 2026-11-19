# check_plugin_guide.ps1 -- verify the plugin guide is still true.
#
# WHY THIS SCRIPT EXISTS:
#   Code and docs drift apart silently. Tests only cover code, so a doc can keep
#   telling newcomers to write an API that no longer exists, and every test stays green.
#   This script fails the build when the guide and the source stop agreeing.
#
# WHAT IT CHECKS (5 gates):
#   1. clean build   : go build ./... + go vet ./...
#   2. guide tests   : go test on the packages the guide references
#   3. closed loop   : run pluginhost on a FRESH temp db; expect exactly 3 events + chain=ok
#   4. doc rot       : canonical literals from the source MUST also appear in the guide
#   5. dead links    : every relative link in *.md resolves (delegated to cmd/linkcheck)
#
# ASCII-ONLY BY DESIGN:
#   Windows PowerShell 5.1 decodes UTF-8-without-BOM scripts as ANSI, and a swallowed
#   byte can eat the next ASCII char (closing quote/brace) -> bogus parse errors.
#   Keep every byte ASCII. Assertions therefore target ASCII substrings only
#   (e.g. "events=3", "chain=ok"), never Chinese output.
#
# USAGE:
#   powershell -ExecutionPolicy Bypass -File .\scripts\check_plugin_guide.ps1
#   powershell -ExecutionPolicy Bypass -File .\scripts\check_plugin_guide.ps1 -SkipRun   # static checks only
#
# NOTE: works on Windows PowerShell 5.1 (command name: powershell) and on PowerShell 7 (pwsh).
#       Commands above use 5.1 form on purpose -- pwsh is NOT preinstalled on Windows.
#
# EXIT: 0 = all gates passed, 1 = at least one gate failed.

[CmdletBinding()]
param(
    [switch]$SkipRun,
    [string]$GuidePath = ''
)

$ErrorActionPreference = 'Stop'

$repoRoot = Split-Path -Parent $PSScriptRoot
if (-not $GuidePath) { $GuidePath = Join-Path $repoRoot 'docs\plugin-guide.md' }

$failures = New-Object System.Collections.Generic.List[string]

function Write-Gate([string]$name) { Write-Host ""; Write-Host "== $name ==" }

function Add-Failure([string]$msg) {
    $failures.Add($msg) | Out-Null
    Write-Host "  [FAIL] $msg" -ForegroundColor Red
}

function Add-Pass([string]$msg) { Write-Host "  [ok]   $msg" -ForegroundColor Green }

# Invoke-Capture runs a native command and captures its output as TEXT.
#
# WHY THIS HELPER EXISTS (2026-11-13 false failure):
#   PowerShell 5.1 decodes native-command stdout/stderr using [Console]::OutputEncoding,
#   which defaults to the OEM/ANSI code page (GBK on zh-CN). Go writes UTF-8.
#   A 3-byte Chinese char decoded as GBK can consume a FOLLOWING ASCII byte, so
#   "name=hello-world" arrived as "ame=hello-world" and the assertion failed even though
#   the program printed the right thing.
#   Fix: force UTF-8 decoding for the duration of the call, and restore afterwards.
function Invoke-Capture {
    param(
        [string]$WorkDir,
        [string[]]$ArgList
    )
    $prevEnc = [Console]::OutputEncoding
    $prevEap = $ErrorActionPreference
    try {
        [Console]::OutputEncoding = [System.Text.Encoding]::UTF8

        # NativeCommandError guard (2026-11-20):
        #   The script sets $ErrorActionPreference = 'Stop' at the top. In PS 5.1 that
        #   turns ANY stderr write from a native command into a TERMINATING error, so a
        #   child that exits non-zero aborts the script before we can read its exit code.
        #   `go run` always writes "exit status N" to stderr when the program it runs
        #   exits non-zero -- that alone was enough to kill gate 5 during the reverse test.
        #   Inside this helper we WANT the output plus the exit code, not an exception.
        $ErrorActionPreference = 'Continue'

        Push-Location $WorkDir
        try {
            # ToString() normalizes ErrorRecord (stderr) and string (stdout) alike.
            $text = (& go @ArgList 2>&1 | ForEach-Object { $_.ToString() }) -join "`n"
            $code = $LASTEXITCODE
        }
        finally { Pop-Location }
    }
    finally {
        [Console]::OutputEncoding = $prevEnc
        $ErrorActionPreference = $prevEap
    }
    return [pscustomobject]@{ Text = $text; ExitCode = $code }
}

# ---------------------------------------------------------------------------
# Gate 1: clean build
# ---------------------------------------------------------------------------
Write-Gate 'gate 1/5: build and vet'
Push-Location $repoRoot
try {
    $null = & go build ./... 2>&1
    if ($LASTEXITCODE -ne 0) { Add-Failure 'go build ./... failed' } else { Add-Pass 'go build ./...' }

    $vetOut = & go vet ./... 2>&1
    if ($LASTEXITCODE -ne 0) {
        Add-Failure 'go vet ./... reported issues'
        $vetOut | ForEach-Object { Write-Host "         $_" }
    }
    else { Add-Pass 'go vet ./... (silent)' }
}
finally { Pop-Location }

# ---------------------------------------------------------------------------
# Gate 2: tests on the packages the guide tells people to use
# ---------------------------------------------------------------------------
Write-Gate 'gate 2/5: tests for guide-referenced packages'
Push-Location $repoRoot
try {
    $pkgs = @(
        './kernel/plugin_contract',
        './plugins/hello-world',
        './cmd/pluginhost'
    )
    $testOut = & go test -count=1 $pkgs 2>&1
    if ($LASTEXITCODE -ne 0) {
        Add-Failure "go test failed: $($pkgs -join ' ')"
        $testOut | ForEach-Object { Write-Host "         $_" }
    }
    else { Add-Pass "go test ok: $($pkgs -join ' ')" }
}
finally { Pop-Location }

# ---------------------------------------------------------------------------
# Gate 3: closed loop -- fresh db => exactly 3 events, chain ok
# ---------------------------------------------------------------------------
Write-Gate 'gate 3/5: pluginhost closed loop on a fresh db'
if ($SkipRun) {
    Write-Host '  [skip] -SkipRun'
}
else {
    $tmpDb = Join-Path ([System.IO.Path]::GetTempPath()) ("tvep-guide-check-" + $PID + ".db")
    if (Test-Path -LiteralPath $tmpDb) { Remove-Item -LiteralPath $tmpDb -Force }

    $run = Invoke-Capture -WorkDir $repoRoot -ArgList @('run', './cmd/pluginhost', '-data', $tmpDb)
    $runOut = $run.Text
    $runExit = $run.ExitCode

    if ($runExit -ne 0) {
        Add-Failure "pluginhost exited $runExit"
        Write-Host $runOut
    }
    else {
        # Fresh db => hello.init + hello.greet + hello.close = 3
        if ($runOut -match 'events=3') { Add-Pass 'events=3 (init + greet + close, fresh db)' }
        else { Add-Failure "expected 'events=3' in pluginhost output" }

        if ($runOut -match 'chain=ok') { Add-Pass 'chain=ok' }
        else { Add-Failure "expected 'chain=ok' in pluginhost output" }

        # Match the bare plugin name, not 'name=hello-world': the label sits right after a
        # Chinese colon, which is exactly where mojibake swallows the next ASCII byte.
        if ($runOut -match 'hello-world') { Add-Pass 'manifest name=hello-world' }
        else { Add-Failure "expected 'hello-world' in pluginhost output" }

        if ($runOut -match 'permissions=\[audit\.write\]') { Add-Pass 'permissions=[audit.write]' }
        else { Add-Failure "expected 'permissions=[audit.write]' (least privilege)" }

        if ($failures.Count -gt 0) {
            Write-Host '  ---- captured pluginhost output ----'
            $runOut -split "`n" | ForEach-Object { Write-Host "         $_" }
            Write-Host '  ------------------------------------'
        }
    }

    # Independent verification of the same db (read-only, chain + revocations).
    $v = Invoke-Capture -WorkDir $repoRoot -ArgList @('run', './cmd/kernelctl', '-verify-only', '-json', '-data', $tmpDb)
    $vOut = $v.Text
    $vExit = $v.ExitCode

    if ($vExit -ne 0) { Add-Failure 'kernelctl -verify-only -json failed' }
    elseif ($vOut -match '"chain_ok":\s*true' -and $vOut -match '"verdict":\s*"pass"') {
        Add-Pass 'kernelctl verdict=pass, chain_ok=true'
    }
    else { Add-Failure 'kernelctl did not report verdict=pass / chain_ok=true' }

    if (Test-Path -LiteralPath $tmpDb) { Remove-Item -LiteralPath $tmpDb -Force -ErrorAction SilentlyContinue }
}

# ---------------------------------------------------------------------------
# Gate 4: doc rot -- canonical literals must exist in BOTH source and guide
#
# If you change any of these in the source, you MUST change the guide in the same
# commit; this gate is what makes that rule enforceable instead of aspirational.
# ---------------------------------------------------------------------------
Write-Gate 'gate 4/5: guide matches source (doc rot check)'

$sourcePath = Join-Path $repoRoot 'plugins\hello-world\plugin.go'
if (-not (Test-Path -LiteralPath $sourcePath)) {
    Add-Failure "missing source file: $sourcePath"
}
elseif (-not (Test-Path -LiteralPath $GuidePath)) {
    Add-Failure "missing guide file: $GuidePath"
}
else {
    $src = Get-Content -LiteralPath $sourcePath -Raw -Encoding UTF8
    $doc = Get-Content -LiteralPath $GuidePath -Raw -Encoding UTF8

    # Each literal is a load-bearing detail that newcomers copy verbatim.
    $literals = @(
        'plugin_contract "gitee.com/shenzhen-renaijiao-network_0/tvep/kernel/plugin_contract"',
        'sdk.NewManifest(',
        '"type":    string(p.manifest.Type)',
        'sdk.PermAuditWrite',
        'p.kernel = nil',
        'var _ plugin_contract.Plugin = (*Plugin)(nil)'
    )

    foreach ($lit in $literals) {
        $inSrc = $src.Contains($lit)
        $inDoc = $doc.Contains($lit)
        if ($inSrc -and $inDoc) { Add-Pass "in sync: $lit" }
        elseif (-not $inSrc) { Add-Failure "literal missing from source (guide is ahead?): $lit" }
        else { Add-Failure "literal missing from GUIDE (source changed, doc not updated): $lit" }
    }
}

# ---------------------------------------------------------------------------
# Gate 5: markdown dead links (delegated to cmd/linkcheck)
#
# WHY: a broken relative link silently wastes a reader's time, and no test covers
# docs. Renamed or deleted files leave links that still render as text but go nowhere.
#
# HOW: the check lives in cmd/linkcheck (Go). The earlier PowerShell version was
# removed because PS 5.1 parsed "... $linkCount:" as a drive reference
# (InvalidVariableReferenceWithDrive) and refused to parse the whole script.
# The Go tool has its own tests and the same contract: exit 0 = clean, 1 = dead links.
# ---------------------------------------------------------------------------
Write-Gate 'gate 5/5: markdown dead links (go run ./cmd/linkcheck)'

$linkResult = Invoke-Capture -WorkDir $repoRoot -ArgList @('run', './cmd/linkcheck')

$linkLines = @()
if ($linkResult.Text) {
    $linkLines = @(
        $linkResult.Text -split "`n" |
            ForEach-Object { $_.Trim() } |
            Where-Object { $_ -ne '' } |
            # `go run` echoes the child exit status to stderr; it is noise, not a finding.
            Where-Object { $_ -notmatch '^exit status \d+$' }
    )
}

if ($linkResult.ExitCode -eq 0) {
    $linkSummary = 'linkcheck passed'
    if ($linkLines.Count -gt 0) { $linkSummary = $linkLines[$linkLines.Count - 1].Trim() }
    Add-Pass $linkSummary
}
elseif ($linkResult.ExitCode -eq 1) {
    Add-Failure 'dead links found'
    foreach ($linkLine in $linkLines) { Write-Host ('         ' + $linkLine.Trim()) -ForegroundColor Yellow }
}
else {
    Add-Failure ('linkcheck could not run, exit code ' + $linkResult.ExitCode)
    foreach ($linkLine in $linkLines) { Write-Host ('         ' + $linkLine.Trim()) -ForegroundColor Yellow }
}

# ---------------------------------------------------------------------------
# Summary
# ---------------------------------------------------------------------------
Write-Host ''
if ($failures.Count -eq 0) {
    Write-Host 'RESULT: PASS -- guide and code agree.' -ForegroundColor Green
    exit 0
}

Write-Host ("RESULT: FAIL -- " + $failures.Count + " problem(s):") -ForegroundColor Red
foreach ($f in $failures) { Write-Host ("  - " + $f) }
Write-Host ''
Write-Host 'If gate 4 failed: update docs/plugin-guide.md in the SAME commit as the source change.'
Write-Host 'If gate 5 failed: run "go run ./cmd/linkcheck" and fix the listed links.'
exit 1
