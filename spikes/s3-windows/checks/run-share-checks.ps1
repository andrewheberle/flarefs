#Requires -Version 5.1
<#
.SYNOPSIS
  Stage-1 Share mode checks for the S3 spike (#13, #14): two Sessions against
  local NTFS.

.DESCRIPTION
  Runs s3-server and two s3-client mounts of the same Volume on this machine
  (two Sessions), then compares every case with the same case on a local NTFS
  folder:

    open            first handle (read/write/delete access x Share mode, 64)
                    against second handle (64 x open, overwrite, supersede):
                    12,288 pairs
    rename-over     renaming a file onto one that's open (64 first handles)
    rename-folder   renaming a folder with a file open inside it (64)
    delete-pending  marking an open file for deletion, then probing it (64)
    plain-delete    DeleteFileW while another handle is open (reported only)

  NTFS results come from both handles in this one process; Volume results
  have the first handle on one mount and the second on the other. Outcomes
  that differ only because an open skipped the server (see api.SkipsServer)
  are expected deviations. Any other difference is a mismatch, and the script
  exits 1.

  The cases themselves are in Stage1.cs.

.EXAMPLE
  .\checks\run-share-checks.ps1 -Bin .\bin -Work .\share-run

.EXAMPLE
  .\checks\run-share-checks.ps1 -Bin .\bin -Step 7   # every 7th open pair
#>
[CmdletBinding()]
param(
    [string]$Bin = (Join-Path $PSScriptRoot '..\bin'),
    [string]$Work = (Join-Path $PSScriptRoot '..\share-run'),
    [int]$Port = 18082,
    [string]$DriveA = 'X:',
    [string]$DriveB = 'Z:',
    [int]$Step = 1   # run every Step-th open pair; 1 runs them all
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version 3

$Bin = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($Bin)
$Work = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($Work)
$ServerExe = Join-Path $Bin 's3-server.exe'
$ClientExe = Join-Path $Bin 's3-client.exe'
$Base = "http://127.0.0.1:$Port"

foreach ($exe in $ServerExe, $ClientExe) {
    if (-not (Test-Path -LiteralPath $exe)) { throw "missing $exe; build with: go build -o bin/ ./cmd/..." }
}
foreach ($d in $DriveA, $DriveB) {
    if (Test-Path "$d\") { throw "$d is already in use; pick others with -DriveA and -DriveB" }
}

Add-Type -Path (Join-Path $PSScriptRoot 'Stage1.cs')

function Quote([string]$s) { '"' + $s + '"' }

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

Remove-Item -LiteralPath $Work -Recurse -Force -ErrorAction SilentlyContinue
New-Item -ItemType Directory -Path $Work | Out-Null
$Ntfs = Join-Path $Work 'ntfs'
New-Item -ItemType Directory -Path $Ntfs | Out-Null
$ServerLog = Join-Path $Work 'server.log'

$server = $null
$clients = New-Object System.Collections.Generic.List[object]

function Start-Client([string]$Name, [string]$Drive, [string]$Prefix) {
    $c = [pscustomobject]@{
        Name = $Name; Drive = $Drive
        Stop = Join-Path $Work "$Name.stop"
        Log  = Join-Path $Work "client-$Name.log"
        Proc = $null
    }
    $arguments = @('-server', $Base, '-mount', $Drive, '-session', $Name, '-prefix', $Prefix,
        '-trace', (Quote (Join-Path $Work "trace-$Name.csv")), '-stop-file', (Quote $c.Stop))
    $c.Proc = Start-Process -FilePath $ClientExe -PassThru -NoNewWindow -ArgumentList $arguments `
        -RedirectStandardError $c.Log -RedirectStandardOutput "$($c.Log).out"
    $clients.Add($c)
    Wait-Until { if ($c.Proc.HasExited) { throw "client $Name exited early: $(Read-Shared $c.Log)" }; Test-Path "$Drive\" } 30 "$Drive to mount"
    return $c
}

$rows = New-Object System.Collections.Generic.List[object]
$started = Get-Date
try {
    $server = Start-Process -FilePath $ServerExe -PassThru -NoNewWindow `
        -ArgumentList @('-listen', "127.0.0.1:$Port") `
        -RedirectStandardError $ServerLog -RedirectStandardOutput "$ServerLog.out"
    Wait-Until { try { Invoke-RestMethod "$Base/v1/volume" | Out-Null; $true } catch { $false } } 20 'the server'

    $a = Start-Client 'share-a' $DriveA '\flarefs\share-a'
    $b = Start-Client 'share-b' $DriveB '\flarefs\share-b'
    foreach ($d in "$Ntfs\open", "$Ntfs\names", "$DriveA\open", "$DriveA\names") {
        New-Item -ItemType Directory -Path $d -Force | Out-Null
    }

    Write-Host "open matrix (every ${Step}th pair)..."
    $t = Get-Date
    $rows.AddRange([FlareFSStage1.Engine]::OpenMatrix("$Ntfs\open\file.bin", "$DriveA\open\file.bin", "$DriveB\open\file.bin", $Step))
    Write-Host ("  {0} pairs in {1:n0}s" -f $rows.Count, ((Get-Date) - $t).TotalSeconds)

    Write-Host "rename and delete cases..."
    $t = Get-Date
    $rows.AddRange([FlareFSStage1.Engine]::NamespaceCases("$Ntfs\names", "$DriveA\names", "$DriveB\names"))
    $rows.Add([FlareFSStage1.Engine]::PlainDelete("$Ntfs\names", "$DriveA\names", "$DriveB\names"))
    Write-Host ("  done in {0:n0}s" -f ((Get-Date) - $t).TotalSeconds)
} finally {
    foreach ($c in $clients) {
        New-Item -ItemType File -Path $c.Stop -Force | Out-Null
    }
    foreach ($c in $clients) {
        if (-not $c.Proc.WaitForExit(30000)) { Stop-Process -Id $c.Proc.Id -Force -ErrorAction SilentlyContinue }
    }
    if ($server -and -not $server.HasExited) { Stop-Process -Id $server.Id -Force -ErrorAction SilentlyContinue }
}

# --- report ------------------------------------------------------------------

$rows | Export-Csv -NoTypeInformation -Path (Join-Path $Work 'share-checks.csv')

$summary = $rows | Group-Object Case | ForEach-Object {
    $g = $_.Group
    [pscustomobject]@{
        Case       = $_.Name
        Cases      = $g.Count
        Match      = @($g | Where-Object Verdict -eq 'match').Count
        Deviation  = @($g | Where-Object Verdict -eq 'deviation').Count
        Mismatch   = @($g | Where-Object Verdict -eq 'MISMATCH').Count
    }
}
$summary | Format-Table -AutoSize | Out-String -Width 200 | Write-Host

$mismatches = @($rows | Where-Object Verdict -eq 'MISMATCH')
if ($mismatches.Count -gt 0) {
    Write-Host "Mismatches (first 50 of $($mismatches.Count); all are in share-checks.csv):" -ForegroundColor Red
    $mismatches | Select-Object -First 50 Case, First, Second, Ntfs, Volume |
        Format-Table -AutoSize -Wrap | Out-String -Width 250 | Write-Host
}
$plain = $rows | Where-Object Case -eq 'plain-delete' | Select-Object -First 1
if ($plain) {
    Write-Host "DeleteFileW while another handle is open (reported, not gated):"
    Write-Host "  NTFS:   $($plain.Ntfs)"
    Write-Host "  Volume: $($plain.Volume)"
}
$refusals = ([regex]::Matches((Read-Shared $ServerLog), 'REFUSED')).Count
Write-Host ("Server refusals logged: {0}. Total time {1:n0}s." -f $refusals, ((Get-Date) - $started).TotalSeconds)

if ($env:GITHUB_STEP_SUMMARY) {
    $md = @('## Stage-1 Share mode checks', '',
        '| Case | Cases | Match | Expected deviation | Mismatch |', '|---|---|---|---|---|')
    foreach ($s in $summary) {
        $icon = if ($s.Mismatch -gt 0) { '❌' } else { '✅' }
        $md += "| $icon $($s.Case) | $($s.Cases) | $($s.Match) | $($s.Deviation) | $($s.Mismatch) |"
    }
    if ($mismatches.Count -gt 0) {
        $md += ''; $md += '<details><summary>Mismatches (first 100)</summary>'; $md += ''
        $md += '| Case | First | Second | NTFS | Volume |'; $md += '|---|---|---|---|---|'
        $md += ($mismatches | Select-Object -First 100 | ForEach-Object { "| $($_.Case) | ``$($_.First)`` | ``$($_.Second)`` | $($_.Ntfs) | $($_.Volume) |" })
        $md += ''; $md += '</details>'
    }
    if ($plain) { $md += ''; $md += "DeleteFileW while another handle is open (not gated): NTFS ``$($plain.Ntfs)``; Volume ``$($plain.Volume)``" }
    $md -join "`n" | Out-File -FilePath $env:GITHUB_STEP_SUMMARY -Append -Encoding utf8
}

Write-Host ""
if ($mismatches.Count -gt 0) {
    Write-Host "RESULT: FAIL ($($mismatches.Count) mismatches with NTFS)" -ForegroundColor Red
    exit 1
}
Write-Host "RESULT: PASS (no mismatches with NTFS)" -ForegroundColor Green
