# Downloads the MSI of the release before the build under test, for
# test-msi.ps1 to upgrade from (ADR 0033): the latest published release, not
# a draft, with a version below the build's. Pre-releases count, as every
# release is one while the version is 0.x. The MSI is checked against that
# release's checksums.txt.
#
# Prints the MSI's path, or nothing when there's no such release or it has
# no MSI, as releases before #202 have none.
#
# Usage (needs gh, with GH_TOKEN):
#   packaging/windows/get-previous-msi.ps1 -Repository owner/repo -Version 1.2.3 -OutDir dir
param(
    [Parameter(Mandatory = $true)]
    [string]$Repository,

    # the build's version, major.minor.patch
    [Parameter(Mandatory = $true)]
    [string]$Version,

    [Parameter(Mandatory = $true)]
    [string]$OutDir
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

$build = [version]$Version

$tags = gh api --paginate "repos/$Repository/releases" --jq '.[] | select(.draft == false) | .tag_name'
if ($LASTEXITCODE -ne 0) {
    throw "listing the releases of $Repository failed"
}

$previous = @($tags) |
    Where-Object { $_ -match '^v\d+\.\d+\.\d+$' } |
    ForEach-Object { [version]$_.Substring(1) } |
    Where-Object { $_ -lt $build } |
    Sort-Object -Descending |
    Select-Object -First 1
if ($null -eq $previous) {
    Write-Host "::notice::no release of $Repository below $Version, so no upgrade test"
    return
}

$tag = "v$previous"
$name = "flarefs_${previous}_windows_amd64.msi"
$assets = gh release view $tag --repo $Repository --json assets --jq '.assets[].name'
if ($LASTEXITCODE -ne 0) {
    throw "reading the assets of $tag failed"
}
if (@($assets) -notcontains $name) {
    Write-Host "::notice::$tag has no MSI, so no upgrade test"
    return
}

New-Item -ItemType Directory -Force -Path $OutDir | Out-Null
gh release download $tag --repo $Repository --dir $OutDir --pattern $name --pattern checksums.txt --clobber | Out-Host
if ($LASTEXITCODE -ne 0) {
    throw "downloading $name from $tag failed"
}

# checksums.txt lines are "<sha256>  <file name>"
$msi = Join-Path $OutDir $name
$line = Get-Content (Join-Path $OutDir 'checksums.txt') |
    Where-Object { ($_ -split '\s+', 2)[1] -eq $name } |
    Select-Object -First 1
if ($null -eq $line) {
    throw "$name is not in the checksums.txt of $tag"
}
$want = ($line -split '\s+', 2)[0].ToLowerInvariant()
$got = (Get-FileHash -Algorithm SHA256 -LiteralPath $msi).Hash.ToLowerInvariant()
if ($got -ne $want) {
    throw "$name has sha256 $got, but the checksums.txt of $tag has $want"
}
Write-Host "previous release: $tag, $name matches its checksums.txt"

Write-Output $msi
