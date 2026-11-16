<#
gen_sbom.ps1 - generate a minimal SPDX 2.3 JSON SBOM from the Go module graph.

DESIGN CONSTRAINTS:
  - Zero external dependencies: uses `go list -m`, part of the Go toolchain.
  - Offline: reads the local module graph; no network access, no downloads.
  - Deterministic scope: dependency name + version + relationship only.

SCOPE LIMITATIONS:
  - No checksums: SPDX package/file checksums require artifact hashes; this reads the
    module graph only, so entries carry no PackageChecksum.
  - Licenses are "NOASSERTION": automatic license detection is out of scope; supply
    SPDX license expressions by review when an assessor requires them.
  - Not a vulnerability scan: pair with `govulncheck` for CVE coverage.

USAGE (Windows PowerShell 5.1):
  powershell -ExecutionPolicy Bypass -File .\scripts\gen_sbom.ps1
  powershell -ExecutionPolicy Bypass -File .\scripts\gen_sbom.ps1 -OutPath .\sbom.spdx.json

EXIT: 0 = written, 1 = failure
#>

[CmdletBinding()]
param(
    [string]$OutPath = ''
)

$ErrorActionPreference = 'Stop'

$repoRoot = Split-Path -Parent $PSScriptRoot
if (-not $OutPath) { $OutPath = Join-Path $repoRoot 'sbom.spdx.json' }

# ---------------------------------------------------------------- read modules
Push-Location $repoRoot
try {
    $raw = & go list -m -f '{{.Path}}|{{.Version}}|{{.Main}}' all 2>$null
    $code = $LASTEXITCODE
}
finally { Pop-Location }

if ($code -ne 0) {
    Write-Host '[FAIL] go list failed. Run inside the module root (needs go.mod).' -ForegroundColor Red
    exit 1
}

# ---------------------------------------------------------------- build SPDX
$packages = New-Object System.Collections.Generic.List[object]
$relationships = New-Object System.Collections.Generic.List[object]
$mainId = 'SPDXRef-Package-tvep'
$count = 0

foreach ($line in $raw) {
    if ([string]::IsNullOrWhiteSpace($line)) { continue }
    $parts = $line.Split('|')
    if ($parts.Count -lt 3) { continue }

    $path   = $parts[0].Trim()
    $ver    = $parts[1].Trim()
    $isMain = ($parts[2].Trim() -eq 'true')
    if ($ver -eq '') { $ver = 'devel' }

    # SPDX IDs allow only [A-Za-z0-9.-]
    $safe = ($path -replace '[^A-Za-z0-9.\-]', '-')
    $sid  = "SPDXRef-Package-$safe"
    $name = $path
    $comment = 'go module dependency'
    if ($isMain) { $name = 'tvep'; $sid = $mainId; $comment = 'main module (this repository)' }

    $packages.Add([pscustomobject]([ordered]@{
        SPDXID           = $sid
        name             = $name
        versionInfo      = $ver
        downloadLocation = 'NOASSERTION'
        filesAnalyzed    = $false
        licenseConcluded = 'NOASSERTION'
        licenseDeclared  = 'NOASSERTION'
        copyrightText    = 'NOASSERTION'
        comment          = $comment
    }))

    if ($isMain) {
        $relationships.Add([pscustomobject]([ordered]@{
            spdxElementId      = 'SPDXRef-DOCUMENT'
            relationshipType   = 'DESCRIBES'
            relatedSpdxElement = $sid
        }))
    }
    else {
        $relationships.Add([pscustomobject]([ordered]@{
            spdxElementId      = $mainId
            relationshipType   = 'DEPENDS_ON'
            relatedSpdxElement = $sid
        }))
    }
    $count++
}

if ($count -eq 0) {
    Write-Host '[FAIL] module graph is empty; nothing to write.' -ForegroundColor Red
    exit 1
}

$created = (Get-Date).ToUniversalTime().ToString('yyyy-MM-ddTHH:mm:ssZ')
$stamp   = (Get-Date).ToUniversalTime().ToString('yyyyMMddTHHmmssZ')
$ns      = "https://gitee.com/shenzhen-renaijiao-network_0/tvep/sbom/$stamp"

$doc = [pscustomobject]([ordered]@{
    spdxVersion       = 'SPDX-2.3'
    dataLicense       = 'CC0-1.0'
    SPDXID            = 'SPDXRef-DOCUMENT'
    name              = 'tvep-sbom'
    documentNamespace = $ns
    creationInfo      = [pscustomobject]([ordered]@{
        created  = $created
        creators = @('Tool: scripts/gen_sbom.ps1')
        comment  = 'Generated from the Go module graph (go list -m all). No checksums; licenses NOASSERTION.'
    })
    packages          = $packages
    relationships     = $relationships
})

$json = $doc | ConvertTo-Json -Depth 10

# UTF-8 without BOM (PS 5.1 default would add a BOM, which some SBOM parsers reject)
$utf8 = New-Object System.Text.UTF8Encoding($false)
[System.IO.File]::WriteAllText($OutPath, $json, $utf8)

Write-Host ("[OK] wrote {0} ({1} packages)" -f $OutPath, $count) -ForegroundColor Green
exit 0
