#Requires -RunAsAdministrator
<#
.SYNOPSIS
Registers the FlareFS client with the WinFsp Launcher, so Windows' "Map
network drive" and "net use" mount Volumes as \\flarefs\<volume-id>.

.DESCRIPTION
Writes HKLM\SOFTWARE\WOW6432Node\WinFsp\Services\flarefs (ADR 0032). The
Launcher then starts "flarefs.exe mount \flarefs\<volume-id> <drive>" as the
user who maps a drive, restarts it if it crashes, and stops it when the drive
is disconnected. Each user runs "flarefs login" first, as the mount can't
prompt. See README.md beside this script.

Run it as an administrator. It replaces an earlier registration.

.PARAMETER Executable
The full path of flarefs.exe. By default, flarefs.exe beside this script, or
else the one on PATH. Keep it in a folder only administrators can change,
such as under Program Files, as it runs as every user who maps a drive.

.PARAMETER Uninstall
Removes the registration instead. Mounts already running carry on until
they're disconnected.

.EXAMPLE
.\flarefs-launcher.ps1 -Executable 'C:\Program Files\FlareFS\flarefs.exe'

.EXAMPLE
.\flarefs-launcher.ps1 -Uninstall
#>
[CmdletBinding()]
param(
    [string] $Executable,
    [switch] $Uninstall
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

$classKey = 'HKLM:\SOFTWARE\WOW6432Node\WinFsp\Services\flarefs'

if ($Uninstall) {
    if (Test-Path -LiteralPath $classKey) {
        Remove-Item -LiteralPath $classKey -Recurse
        Write-Host 'Removed the flarefs class from the WinFsp Launcher.'
    } else {
        Write-Host 'The flarefs class is not registered with the WinFsp Launcher.'
    }
    return
}

if (-not (Get-Service -Name 'WinFsp.Launcher' -ErrorAction SilentlyContinue)) {
    throw 'WinFsp is not installed: install it from https://winfsp.dev, such as with "winget install WinFsp.WinFsp", then run this again.'
}

if (-not $Executable) {
    $beside = Join-Path $PSScriptRoot 'flarefs.exe'
    $onPath = Get-Command -Name 'flarefs.exe' -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
    if (Test-Path -LiteralPath $beside -PathType Leaf) {
        $Executable = $beside
    } elseif ($onPath) {
        $Executable = $onPath.Source
    } else {
        throw "Can't find flarefs.exe beside this script or on PATH: give its path with -Executable."
    }
}
if (-not (Test-Path -LiteralPath $Executable -PathType Leaf)) {
    throw "$Executable is not a file."
}
$Executable = (Resolve-Path -LiteralPath $Executable).ProviderPath

# A registration of its own, with no values left from an earlier one.
if (Test-Path -LiteralPath $classKey) {
    Remove-Item -LiteralPath $classKey -Recurse
}
New-Item -Path $classKey -Force | Out-Null
$values = @(
    # %1 is the remote name, \flarefs\<volume-id>, and %2 the drive letter.
    @{ Name = 'Executable'; Type = 'String'; Value = $Executable },
    @{ Name = 'CommandLine'; Type = 'String'; Value = 'mount %1 %2' },
    # As the user who maps the drive, so the drive letter is theirs alone and
    # the client reads their credential and folders.
    @{ Name = 'RunAs'; Type = 'String'; Value = '.' },
    # Start a client that crashed again.
    @{ Name = 'Recovery'; Type = 'DWord'; Value = 1 },
    # The credential comes from "flarefs login" (ADR 0031), not a prompt.
    @{ Name = 'Credentials'; Type = 'DWord'; Value = 0 },
    # Any user may start a mount. The Launcher lets the user who started one
    # stop and query it, and nobody else.
    @{ Name = 'Security'; Type = 'String'; Value = 'D:P(A;;RP;;;WD)' }
)
foreach ($v in $values) {
    New-ItemProperty -LiteralPath $classKey -Name $v.Name -PropertyType $v.Type -Value $v.Value -Force | Out-Null
}

Write-Host "Registered $Executable with the WinFsp Launcher as the flarefs class."
Write-Host 'Next, as each user: run "flarefs login <server-url>", then map \\flarefs\<volume-id> to a drive letter,'
Write-Host 'with "Map network drive" or "net use X: \\flarefs\<volume-id> /persistent:yes".'
