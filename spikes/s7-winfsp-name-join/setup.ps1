# Installs the pinned WinFsp release with its SDK (the Developer feature),
# and fetches WinFsp's source at that release's commit into -Source.
#
#   .\setup.ps1 -Source C:\src\winfsp
#
# Needs an elevated prompt, git, and a machine without WinFsp, or with this
# same release.
param(
    [Parameter(Mandatory)][string]$Source
)
$ErrorActionPreference = 'Stop'

# WinFsp 2.2 (WinFsp 2026), the latest release on 2026-12-24. Its tag v2.2
# is this commit, which was also master's.
$commit = 'ada6de157df4fa99f5a866b6ac7af66918d6d838'
$msiUrl = 'https://github.com/winfsp/winfsp/releases/download/v2.2/winfsp-2.2.26323.msi'
$msiSha256 = '36ce01f9eedbbe6842b7fb4bedc79d7d4f71983e8aceb6877b46a07b331c7e19'

$msi = Join-Path ([System.IO.Path]::GetTempPath()) 'winfsp-2.2.26323.msi'
Invoke-WebRequest -Uri $msiUrl -OutFile $msi
$hash = (Get-FileHash -Algorithm SHA256 $msi).Hash.ToLowerInvariant()
if ($hash -ne $msiSha256) { throw "the MSI's SHA-256 is $hash, not $msiSha256" }

# The SDK is the Developer feature, at install level 1000.
$log = Join-Path ([System.IO.Path]::GetTempPath()) 'winfsp-install.log'
$p = Start-Process msiexec.exe -Wait -PassThru -ArgumentList @('/i', "`"$msi`"", '/qn', '/norestart', 'INSTALLLEVEL=1000', '/l*v', "`"$log`"")
if ($p.ExitCode -notin 0, 3010) { throw "msiexec failed with $($p.ExitCode); see $log" }
$sdk = Join-Path ${env:ProgramFiles(x86)} 'WinFsp\lib\winfsp-x64.lib'
if (-not (Test-Path $sdk)) { throw "WinFsp installed without its SDK; see $log" }

New-Item -ItemType Directory -Force $Source | Out-Null
git -C $Source init --quiet
git -C $Source fetch --quiet --depth 1 https://github.com/winfsp/winfsp $commit
if ($LASTEXITCODE -ne 0) { throw 'git fetch failed' }
git -C $Source checkout --quiet FETCH_HEAD
if ($LASTEXITCODE -ne 0) { throw 'git checkout failed' }
