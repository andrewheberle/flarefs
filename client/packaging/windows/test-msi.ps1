# Tests the FlareFS MSI (ADR 0033) on a disposable Windows machine, such as a
# CI runner. Run it elevated.
#
# With -WithoutWinFsp, it checks the MSI refuses to install while WinFsp is
# missing. Otherwise, with WinFsp installed, it installs the MSI and checks
# the exe, WinFsp's notice, PATH and the WinFsp Launcher class, then
# uninstalls it and checks nothing is left. Given -PreviousMsi, it then
# installs that, upgrades it to the MSI, checks the result, and uninstalls
# again.
#
# Usage:
#   packaging/windows/test-msi.ps1 -Msi flarefs.msi -Version 1.2.3 -WithoutWinFsp
#   packaging/windows/test-msi.ps1 -Msi flarefs.msi -Version 1.2.3 [-PreviousMsi previous.msi]
#
# get-previous-msi.ps1 downloads the previous release's MSI.
param(
    [Parameter(Mandatory = $true)]
    [string]$Msi,

    # the MSI's version, major.minor.patch
    [Parameter(Mandatory = $true)]
    [string]$Version,

    [string]$PreviousMsi,

    [switch]$WithoutWinFsp
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

$Msi = (Resolve-Path $Msi).Path
$installDir = Join-Path $env:ProgramFiles 'FlareFS'
$exe = Join-Path $installDir 'flarefs.exe'
$launcherKey = 'HKLM:\SOFTWARE\WOW6432Node\WinFsp\Services\flarefs'
$productKey = 'HKLM:\SOFTWARE\Andrew Heberle\FlareFS'
$winfspKey = 'HKLM:\SOFTWARE\WOW6432Node\WinFsp'
# what NOTICE.txt holds, and flarefs version and --help end with
$winfspNotice = @(
    'WinFsp - Windows File System Proxy, Copyright (C) Bill Zissimopoulos'
    'https://github.com/winfsp/winfsp'
)
# msiexec's verbose logs, which CI uploads when a test fails
$logDir = if ($env:RUNNER_TEMP) { $env:RUNNER_TEMP } else { $env:TEMP }

function Assert-True([bool]$Condition, [string]$Message) {
    if (-not $Condition) {
        throw "FAIL: $Message"
    }
    Write-Output "ok: $Message"
}

# Invoke-Msiexec runs msiexec quietly and returns its exit code.
function Invoke-Msiexec([string[]]$Arguments, [string]$Log) {
    $p = Start-Process -FilePath msiexec.exe -ArgumentList ($Arguments + @('/qn', '/l*v', "`"$Log`"")) -Wait -PassThru
    return $p.ExitCode
}

function Install-Msi([string]$Path, [string]$Name) {
    $log = Join-Path $logDir "msi-$Name.log"
    $code = Invoke-Msiexec -Arguments @('/i', "`"$Path`"") -Log $log
    if ($code -ne 0) {
        Get-Content $log -Tail 60
        throw "msiexec /i $Path exited with $code"
    }
}

function Uninstall-Msi([string]$Path) {
    $log = Join-Path $logDir 'msi-uninstall.log'
    $code = Invoke-Msiexec -Arguments @('/x', "`"$Path`"") -Log $log
    if ($code -ne 0) {
        Get-Content $log -Tail 60
        throw "msiexec /x $Path exited with $code"
    }
}

function Get-RegistryValue([string]$Path, [string]$Name) {
    $item = Get-ItemProperty -LiteralPath $Path -Name $Name -ErrorAction SilentlyContinue
    if ($null -eq $item) {
        return $null
    }
    return $item.$Name
}

# Get-MachinePath gives the machine's PATH entries, as the registry holds
# them, rather than this process's copy.
function Get-MachinePath {
    return [Environment]::GetEnvironmentVariable('Path', 'Machine') -split ';' | Where-Object { $_ }
}

# Get-FlareFSInstalls lists the FlareFS products Programs and Features shows.
# PowerShell unrolls an empty list returned to nothing, so callers wrap it in
# @() before counting.
function Get-FlareFSInstalls {
    $keys = 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\*'
    return @(Get-ItemProperty -Path $keys -ErrorAction SilentlyContinue |
        Where-Object { $_.PSObject.Properties['DisplayName'] -and $_.DisplayName -eq 'FlareFS' })
}

function Assert-Installed([string]$WantVersion) {
    Assert-True (Test-Path -LiteralPath $exe -PathType Leaf) "flarefs.exe installed in $installDir"
    Assert-True (Test-Path -LiteralPath (Join-Path $installDir 'LICENSE.txt') -PathType Leaf) 'LICENSE.txt installed'
    $noticeFile = Join-Path $installDir 'NOTICE.txt'
    Assert-True (Test-Path -LiteralPath $noticeFile -PathType Leaf) 'NOTICE.txt installed'
    $notice = @(Get-Content -LiteralPath $noticeFile)
    Assert-True (($notice -join "`n") -ceq ($winfspNotice -join "`n")) "NOTICE.txt has WinFsp's notice"

    $fileVersion = (Get-Item -LiteralPath $exe).VersionInfo.FileVersionRaw.ToString()
    Assert-True ($fileVersion -eq "$WantVersion.0") "flarefs.exe has file version $WantVersion.0 (got $fileVersion)"

    $printed = @(& $exe version)
    Assert-True ($LASTEXITCODE -eq 0) 'flarefs.exe version runs'
    Write-Output '-- flarefs version' $printed '--'
    Assert-True ($printed.Count -eq 3 -and $printed[0].Contains($WantVersion)) 'flarefs version prints the version on its first line'
    Assert-True (($printed[1..2] -join "`n") -ceq ($winfspNotice -join "`n")) "flarefs version ends with WinFsp's notice"
    $printed = @(& $exe --help)
    Assert-True ($LASTEXITCODE -eq 0) 'flarefs.exe --help runs'
    Write-Output '-- flarefs --help' $printed '--'
    Assert-True (($printed[-2..-1] -join "`n") -ceq ($winfspNotice -join "`n")) "flarefs --help ends with WinFsp's notice"

    $installs = @(Get-FlareFSInstalls)
    Assert-True ($installs.Count -eq 1) "one FlareFS install registered (got $($installs.Count))"
    Assert-True ($installs[0].DisplayVersion -eq $WantVersion) "the install is version $WantVersion (got $($installs[0].DisplayVersion))"

    $want = $installDir + '\'
    Assert-True ((Get-MachinePath) -contains $want) "the machine PATH has $want"

    $values = @{
        Executable  = $exe
        CommandLine = 'mount %1 %2'
        RunAs       = '.'
        Recovery    = 1
        Credentials = 0
        Security    = 'D:P(A;;RP;;;WD)'
    }
    foreach ($name in $values.Keys) {
        $got = Get-RegistryValue $launcherKey $name
        Assert-True ($got -eq $values[$name]) "Launcher class value $name is $($values[$name]) (got $got)"
    }
}

function Assert-Uninstalled {
    Assert-True (-not (Test-Path -LiteralPath $installDir)) "$installDir removed"
    Assert-True (@(Get-FlareFSInstalls).Count -eq 0) 'no FlareFS install registered'
    $gone = @(Get-MachinePath | Where-Object { $_.TrimEnd('\') -eq $installDir })
    Assert-True ($gone.Count -eq 0) "the machine PATH has no $installDir"
    Assert-True (-not (Test-Path -LiteralPath $launcherKey)) 'the Launcher class removed'
    Assert-True (-not (Test-Path -LiteralPath $productKey)) "$productKey removed"
}

if ($WithoutWinFsp) {
    Write-Output '== refused without WinFsp'
    Assert-True (-not (Test-Path -LiteralPath $winfspKey)) 'WinFsp is not installed'
    $log = Join-Path $logDir 'msi-without-winfsp.log'
    $code = Invoke-Msiexec -Arguments @('/i', "`"$Msi`"") -Log $log
    # 1603 is a fatal error, which a failed launch condition gives
    Assert-True ($code -eq 1603) "msiexec exited with 1603 (got $code)"
    $text = Get-Content -Raw -LiteralPath $log
    Assert-True ($text.Contains('FlareFS needs WinFsp')) 'the log gives the WinFsp message'
    Assert-Uninstalled
    return
}

Assert-True (Test-Path -LiteralPath $winfspKey) 'WinFsp is installed'

Write-Output '== fresh install'
Install-Msi -Path $Msi -Name 'install'
Assert-Installed -WantVersion $Version
Uninstall-Msi -Path $Msi
Assert-Uninstalled

if ($PreviousMsi) {
    $PreviousMsi = (Resolve-Path $PreviousMsi).Path
    Write-Output "== upgrade from $PreviousMsi"
    Install-Msi -Path $PreviousMsi -Name 'previous'
    Install-Msi -Path $Msi -Name 'upgrade'
    Assert-Installed -WantVersion $Version
    Uninstall-Msi -Path $Msi
    Assert-Uninstalled
} else {
    Write-Output '== no previous MSI, so no upgrade test'
}
