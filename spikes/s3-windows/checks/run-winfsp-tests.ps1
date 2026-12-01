#Requires -Version 5.1
<#
.SYNOPSIS
  Runs WinFsp's winfsp-tests suite against the spike's mounted Volume (#19).

.DESCRIPTION
  Starts s3-server (with an empty Volume) and s3-client on this machine, then
  runs each winfsp-tests test on its own, in its own fresh folder on the
  mounted drive, so one failure or hang doesn't affect the rest. Writes
  results to a CSV and a table.

  The Volume is mounted as a local disk here: the suite tests filesystem
  behaviour, and on a network drive Windows adds the share prefix to file
  names, which some tests don't expect. run-checks.ps1 covers network-drive
  mounting.

  Gating: the run fails only if a test listed in the expected-pass file
  fails, times out, or no longer exists. Tests in the exclude file are not
  run. Every other test is reported for information, so the expected list
  can grow as the spike gains writes (#12) and Share modes (#13, #14).

.EXAMPLE
  .\checks\run-winfsp-tests.ps1 -Bin .\bin -TestsDir .\winfsp-tests -Work .\winfsp-run
#>
[CmdletBinding()]
param(
    [string]$Bin = (Join-Path $PSScriptRoot '..\bin'),
    [Parameter(Mandatory = $true)][string]$TestsDir,
    [string]$Work = (Join-Path $PSScriptRoot '..\winfsp-run'),
    [string]$Expected = (Join-Path $PSScriptRoot 'winfsp-tests-expected.txt'),
    [string]$Exclude = (Join-Path $PSScriptRoot 'winfsp-tests-exclude.txt'),
    [int]$Port = 18081,
    [string]$Drive = 'Y:',
    [int]$TimeoutSeconds = 60
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version 3

# Resolve against PowerShell's current location. [IO.Path]::GetFullPath uses
# the process's directory, which in Windows PowerShell 5.1 is often
# C:\Windows\System32 rather than where you are.
function Resolve-FullPath([string]$Path) { $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($Path) }
$Bin = Resolve-FullPath $Bin
$Work = Resolve-FullPath $Work
$TestsDir = Resolve-FullPath $TestsDir
$Expected = Resolve-FullPath $Expected
$Exclude = Resolve-FullPath $Exclude
$ServerExe = Join-Path $Bin 's3-server.exe'
$ClientExe = Join-Path $Bin 's3-client.exe'
$TestExe = Join-Path $TestsDir 'winfsp-tests-x64.exe'
$Base = "http://127.0.0.1:$Port"
$TestArgs = @('--external', '--resilient', '--case-insensitive-cmp')

function Read-List([string]$Path) {
    if (-not (Test-Path -LiteralPath $Path)) { return @() }
    @(Get-Content -LiteralPath $Path | ForEach-Object { ($_ -replace '#.*$', '').Trim() } | Where-Object { $_ })
}

function Read-Shared([string]$Path) {
    if (-not (Test-Path -LiteralPath $Path)) { return '' }
    $fs = [IO.File]::Open($Path, 'Open', 'Read', 'ReadWrite')
    try { return (New-Object IO.StreamReader($fs)).ReadToEnd() } finally { $fs.Dispose() }
}

function Wait-Until([scriptblock]$Condition, [int]$Seconds, [string]$What) {
    $deadline = (Get-Date).AddSeconds($Seconds)
    while (-not (& $Condition)) {
        if ((Get-Date) -gt $deadline) { throw "timed out after ${Seconds}s waiting for $What" }
        Start-Sleep -Milliseconds 250
    }
}

function Quote([string]$s) { '"' + $s + '"' }

# Get-TraceRows counts the client's trace rows so far. The difference across a
# test shows whether it touched the mounted filesystem at all: some tests
# pass by doing nothing in external mode.
$TracePath = Join-Path $Work 'trace-winfsp-tests.csv'
function Get-TraceRows {
    $text = Read-Shared $TracePath
    if (-not $text) { return 0 }
    return ($text -split "`n").Count
}

foreach ($exe in $ServerExe, $ClientExe, $TestExe) {
    if (-not (Test-Path -LiteralPath $exe)) { throw "missing $exe" }
}

# winfsp-tests needs WinFsp's DLL beside it. Copy it from the WinFsp install
# if it isn't there.
$TestDll = Join-Path $TestsDir 'winfsp-x64.dll'
if (-not (Test-Path -LiteralPath $TestDll)) {
    $installDir = $null
    foreach ($key in 'HKLM:\SOFTWARE\WOW6432Node\WinFsp', 'HKLM:\SOFTWARE\WinFsp') {
        $prop = Get-ItemProperty -Path $key -Name InstallDir -ErrorAction SilentlyContinue
        if ($prop) { $installDir = $prop.InstallDir; break }
    }
    if (-not $installDir) { $installDir = 'C:\Program Files (x86)\WinFsp\' }
    $sourceDll = Join-Path $installDir 'bin\winfsp-x64.dll'
    if (-not (Test-Path -LiteralPath $sourceDll)) { throw "winfsp-x64.dll is not in $TestsDir and WinFsp's copy wasn't found at $sourceDll; is WinFsp installed?" }
    Copy-Item -LiteralPath $sourceDll -Destination $TestDll
    Write-Host "Copied $sourceDll next to winfsp-tests"
}
if (Test-Path "$Drive\") { throw "$Drive is already in use; pick another with -Drive" }

Remove-Item -LiteralPath $Work -Recurse -Force -ErrorAction SilentlyContinue
New-Item -ItemType Directory -Path (Join-Path $Work 'volume') -Force | Out-Null
New-Item -ItemType Directory -Path (Join-Path $Work 'output') -Force | Out-Null

# @() keeps an empty list an array; a function returning nothing gives $null.
$expectedList = @(Read-List $Expected)
$excludeList = @(Read-List $Exclude)

$server = $null
$client = $null
$stopFile = Join-Path $Work 'client.stop'
$results = New-Object System.Collections.Generic.List[object]

try {
    # The list of tests comes from the binary itself.
    # Run it as a separate process with its output in files: Windows
    # PowerShell 5.1 can turn a native program's stderr into errors.
    $listOut = Join-Path $Work 'output\list.txt'
    $lp = Start-Process -FilePath $TestExe -ArgumentList '--list' -PassThru -NoNewWindow `
        -RedirectStandardOutput $listOut -RedirectStandardError "$listOut.err"
    $null = $lp.Handle   # see the note on ExitCode below
    $lp.WaitForExit()
    $listText = ((Read-Shared $listOut) + "`n" + (Read-Shared "$listOut.err")).Trim()
    $listed = @($listText -split "`r?`n" | ForEach-Object { $_.Trim() } | Where-Object { $_ -match '^[A-Za-z0-9_]+$' })
    if ($listed.Count -eq 0) {
        $code = '0x{0:X8}' -f [uint32]([int64]$lp.ExitCode -band 0xFFFFFFFF)
        $hint = ''
        if ($code -eq '0xC0000135') { $hint = ' (a DLL is missing: is winfsp-x64.dll next to winfsp-tests-x64.exe?)' }
        throw "winfsp-tests --list returned no tests; exit code $code$hint. Output: $listText"
    }
    Write-Host "winfsp-tests lists $($listed.Count) tests; $($excludeList.Count) excluded; $($expectedList.Count) expected to pass"

    $server = Start-Process -FilePath $ServerExe -PassThru -NoNewWindow `
        -ArgumentList @('-listen', "127.0.0.1:$Port", '-preload', (Quote (Join-Path $Work 'volume'))) `
        -RedirectStandardError (Join-Path $Work 'server.log') -RedirectStandardOutput (Join-Path $Work 'server.out')
    Wait-Until { try { Invoke-RestMethod "$Base/v1/volume" | Out-Null; $true } catch { $false } } 20 'the server'

    $client = Start-Process -FilePath $ClientExe -PassThru -NoNewWindow `
        -ArgumentList @('-server', $Base, '-mount', $Drive, '-session', 'winfsp-tests', '-local-disk',
            '-trace', (Quote $TracePath), '-stop-file', (Quote $stopFile)) `
        -RedirectStandardError (Join-Path $Work 'client.log') -RedirectStandardOutput (Join-Path $Work 'client.out')
    Wait-Until { if ($client.HasExited) { throw "client exited: $(Read-Shared (Join-Path $Work 'client.log'))" }; Test-Path "$Drive\" } 30 "$Drive to mount"

    # Baseline: starting any process whose working directory is on the mount
    # costs a few hundred callbacks (Windows looks in the current directory
    # while loading the program). Measure it with a test that does nothing on
    # the filesystem, and report each test's callbacks above it.
    $baselineTest = 'version_test'
    $before = Get-TraceRows
    # Measured in a fresh folder, like the tests: starting a process from a
    # subfolder costs a few more callbacks than from the root.
    New-Item -ItemType Directory -Path "$Drive\t-baseline" -Force | Out-Null
    $p = Start-Process -FilePath $TestExe -PassThru -NoNewWindow -WorkingDirectory "$Drive\t-baseline\" `
        -ArgumentList ($TestArgs + $baselineTest) -RedirectStandardOutput (Join-Path $Work 'output\baseline.txt') -RedirectStandardError (Join-Path $Work 'output\baseline.err')
    if (-not $p.WaitForExit($TimeoutSeconds * 1000)) { Stop-Process -Id $p.Id -Force }
    $script:Baseline = (Get-TraceRows) - $before
    Write-Host "Baseline: $script:Baseline callbacks for starting a test process with no filesystem work ($baselineTest)"

    foreach ($name in $listed) {
        if ($excludeList -contains $name) {
            $results.Add([pscustomobject]@{ Test = $name; Result = 'excluded'; Seconds = 0; Output = '' })
            continue
        }
        if ($client.HasExited) {
            $results.Add([pscustomobject]@{ Test = $name; Result = 'not run (client exited)'; Seconds = 0; Output = '' })
            continue
        }
        $out = Join-Path $Work "output\$name.txt"
        $callsBefore = (Get-TraceRows)
        $sw = [Diagnostics.Stopwatch]::StartNew()
        # Each test gets its own fresh folder: the tests use fixed file names,
        # so one that aborts part-way would otherwise leave files behind that
        # make later tests fail with "name already exists".
        $testDir = "$Drive\t-$name"
        New-Item -ItemType Directory -Path $testDir -Force | Out-Null
        $p = Start-Process -FilePath $TestExe -PassThru -NoNewWindow -WorkingDirectory "$testDir\" `
            -ArgumentList ($TestArgs + $name) -RedirectStandardOutput $out -RedirectStandardError "$out.err"
        # Windows PowerShell 5.1 leaves ExitCode empty unless the process
        # handle is opened while the process is still running.
        $null = $p.Handle
        if ($p.WaitForExit($TimeoutSeconds * 1000)) {
            $p.WaitForExit()
            $exitCode = $p.ExitCode
            if ($null -ne $exitCode) {
                $result = if ($exitCode -eq 0) { 'pass' } else { "fail ($exitCode)" }
            } else {
                # Still no exit code: judge by the output. winfsp-tests prints
                # OK for a passing test and ASSERT(...) failed for a failure.
                $o = (Read-Shared $out) + (Read-Shared "$out.err")
                $result = if ($o -match '\bOK\b' -and $o -notmatch 'ASSERT\(') { 'pass' } else { 'fail (no exit code)' }
            }
        } else {
            Stop-Process -Id $p.Id -Force -ErrorAction SilentlyContinue
            $result = 'timeout'
        }
        $sw.Stop()
        $callbacks = [math]::Max(0, (Get-TraceRows) - $callsBefore - $script:Baseline)
        $text = ((Read-Shared $out) + (Read-Shared "$out.err")).Trim()
        $results.Add([pscustomobject]@{ Test = $name; Result = $result; Callbacks = $callbacks; Seconds = [math]::Round($sw.Elapsed.TotalSeconds, 1); Output = $text })
        $last = ''
        if ($result -ne 'pass') { $last = ($text -split "`r?`n" | Where-Object { $_.Trim() } | Select-Object -Last 1) }
        Write-Host ("{0,-40} {1,-16} callbacks={2,-6} {3}" -f $name, $result, $callbacks, $last)
    }
} finally {
    if ($client -and -not $client.HasExited) {
        New-Item -ItemType File -Path $stopFile -Force | Out-Null
        if (-not $client.WaitForExit(30000)) { Stop-Process -Id $client.Id -Force -ErrorAction SilentlyContinue }
    }
    if ($server -and -not $server.HasExited) { Stop-Process -Id $server.Id -Force -ErrorAction SilentlyContinue }
}

# --- report and gate ---------------------------------------------------------

$results | Export-Csv -NoTypeInformation -Path (Join-Path $Work 'winfsp-tests-results.csv')

$passed = @($results | Where-Object Result -eq 'pass')
$ran = @($results | Where-Object { $_.Result -ne 'excluded' -and $_.Result -notlike 'not run*' })
$problems = New-Object System.Collections.Generic.List[string]
foreach ($name in $expectedList) {
    $r = $results | Where-Object Test -eq $name | Select-Object -First 1
    if (-not $r) { $problems.Add("$name is expected to pass but winfsp-tests no longer lists it") }
    elseif ($r.Result -ne 'pass') { $problems.Add("$name is expected to pass but was: $($r.Result)") }
}
# Only passes that actually reached the filesystem are worth gating on. A
# couple of callbacks either side of the baseline is noise.
$minCallbacks = 3
$newPasses = @($passed | Where-Object { $expectedList -notcontains $_.Test -and $_.Callbacks -ge $minCallbacks } | ForEach-Object Test)
$idlePasses = @($passed | Where-Object { $_.Callbacks -lt $minCallbacks } | ForEach-Object Test)
if ($idlePasses.Count -gt 0) {
    Write-Host "Passed with no filesystem work above the baseline (skipped for an external filesystem):"
    $idlePasses | ForEach-Object { Write-Host "  $_" }
}

Write-Host ""
Write-Host "$($passed.Count) of $($ran.Count) tests passed ($($results.Count - $ran.Count) excluded or not run)."
if ($newPasses.Count -gt 0) {
    Write-Host "Passing but not yet on the expected list (add them to $Expected):"
    $newPasses | ForEach-Object { Write-Host "  $_" }
}
$gaps = @($ran | Where-Object { $_.Result -ne 'pass' -and $expectedList -notcontains $_.Test } | ForEach-Object Test)
if ($gaps.Count -gt 0) {
    Write-Host "Failing but not gated (known gaps or not yet working; see $Expected):"
    $gaps | ForEach-Object { Write-Host "  $_" }
}
foreach ($p in $problems) { Write-Host "REGRESSION: $p" -ForegroundColor Red }
Write-Host ""
if ($problems.Count -gt 0) {
    Write-Host "RESULT: FAIL ($($problems.Count) of $($expectedList.Count) expected tests did not pass)" -ForegroundColor Red
} else {
    Write-Host "RESULT: PASS (all $($expectedList.Count) expected tests passed)" -ForegroundColor Green
}

if ($env:GITHUB_STEP_SUMMARY) {
    $md = @('## winfsp-tests', '',
        "**$($passed.Count) of $($ran.Count)** tests passed; $($expectedList.Count) are on the expected-pass list. Callbacks are counted above a baseline of $script:Baseline for starting a test process.", '')
    if ($problems.Count -gt 0) { $md += '### ❌ Regressions'; $md += ''; $md += ($problems | ForEach-Object { "- $_" }); $md += '' }
    if ($newPasses.Count -gt 0) { $md += '### Passing but not yet expected'; $md += ''; $md += ($newPasses | ForEach-Object { "- ``$_``" }); $md += '' }
    $md += '<details><summary>All results</summary>'; $md += ''
    $md += '| Test | Result | Callbacks | Seconds |'; $md += '|---|---|---|---|'
    $md += ($results | ForEach-Object { $cb = if ($_.PSObject.Properties['Callbacks']) { $_.Callbacks } else { '' }; "| ``$($_.Test)`` | $($_.Result) | $cb | $($_.Seconds) |" })
    $md += ''; $md += '</details>'
    $md -join "`n" | Out-File -FilePath $env:GITHUB_STEP_SUMMARY -Append -Encoding utf8
}

if ($problems.Count -gt 0) { exit 1 }
