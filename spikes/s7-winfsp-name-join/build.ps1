# Builds s7.exe with Visual Studio's C++ compiler, from s7.cpp and the memfs
# sample in a checkout of WinFsp's source, against the installed WinFsp SDK.
#
#   .\build.ps1 -WinFspSource C:\src\winfsp [-Out s7.exe]
param(
    [Parameter(Mandatory)][string]$WinFspSource,
    [string]$Out = (Join-Path $PSScriptRoot 's7.exe')
)
$ErrorActionPreference = 'Stop'

$memfs = Join-Path $WinFspSource 'tst\memfs\memfs.cpp'
if (-not (Test-Path $memfs)) { throw "no memfs sample at $memfs" }

$winfsp = Join-Path ${env:ProgramFiles(x86)} 'WinFsp'
if (-not (Test-Path (Join-Path $winfsp 'inc\winfsp\winfsp.h'))) {
    throw "the WinFsp SDK isn't installed: install WinFsp with its Developer feature"
}

$vswhere = Join-Path ${env:ProgramFiles(x86)} 'Microsoft Visual Studio\Installer\vswhere.exe'
$vs = & $vswhere -latest -products * -requires Microsoft.VisualStudio.Component.VC.Tools.x86.x64 -property installationPath
if (-not $vs) { throw "Visual Studio with its C++ tools isn't installed" }
Import-Module (Join-Path $vs 'Common7\Tools\Microsoft.VisualStudio.DevShell.dll')
Enter-VsDevShell -VsInstallPath $vs -SkipAutomaticLocation -DevCmdArguments '-arch=x64 -host_arch=x64' | Out-Null

$obj = Join-Path ([System.IO.Path]::GetTempPath()) "s7-obj-$PID"
New-Item -ItemType Directory -Force $obj | Out-Null
try {
    & cl /nologo /W3 /O2 /EHsc /MT /DNDEBUG `
        "/I$(Join-Path $winfsp 'inc')" "/I$(Join-Path $WinFspSource 'tst\memfs')" `
        "/Fo$(Join-Path $obj 's7.obj')" "/Fe$Out" (Join-Path $PSScriptRoot 's7.cpp') `
        /link "/LIBPATH:$(Join-Path $winfsp 'lib')" winfsp-x64.lib delayimp.lib `
        /DELAYLOAD:winfsp-x64.dll advapi32.lib version.lib
    if ($LASTEXITCODE -ne 0) { throw "cl failed with $LASTEXITCODE" }
} finally {
    Remove-Item -Recurse -Force $obj
}
