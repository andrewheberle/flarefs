# Installs the pinned WinFsp release, with its driver and DLLs only. Needs
# an elevated prompt.
$ErrorActionPreference = 'Stop'

# WinFsp 2.2 (WinFsp 2026), as in spike S7.
$msiUrl = 'https://github.com/winfsp/winfsp/releases/download/v2.2/winfsp-2.2.26323.msi'
$msiSha256 = '36ce01f9eedbbe6842b7fb4bedc79d7d4f71983e8aceb6877b46a07b331c7e19'

$temp = [System.IO.Path]::GetTempPath()
$msi = Join-Path $temp 'winfsp-2.2.26323.msi'
$ProgressPreference = 'SilentlyContinue'
Invoke-WebRequest -UseBasicParsing -Uri $msiUrl -OutFile $msi
$hash = (Get-FileHash -Algorithm SHA256 $msi).Hash.ToLowerInvariant()
if ($hash -ne $msiSha256) { throw "the MSI's SHA-256 is $hash, not $msiSha256" }

$log = Join-Path $temp 'winfsp-install.log'
$p = Start-Process msiexec.exe -Wait -PassThru -ArgumentList @('/i', "`"$msi`"", '/qn', '/norestart', '/l*v', "`"$log`"")
if ($p.ExitCode -notin 0, 3010) { throw "msiexec failed with $($p.ExitCode); see $log" }
Write-Host 'WinFsp 2.2 is installed.'
