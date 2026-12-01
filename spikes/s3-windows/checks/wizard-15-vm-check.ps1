#Requires -Version 5.1
<#
.SYNOPSIS
  Wizard for #15's VM check: mark an action, open a document in Word, and
  confirm s3-summary's counts match the trace rows between the marks.

.DESCRIPTION
  Run it on a Windows VM where s3-client already has the Volume mounted. It
  walks you through each step, one screen at a time, does the counting for
  you, and ends with PASS or FAIL and a line to paste into #15.

  What "the counts match the trace rows" means: s3-summary only adds up
  rows of the trace CSV. For the marked action, the number of rows between
  the two MARK rows (by time) must equal the summary's callbacks, the sum of
  their server_calls column its server calls, and the rows grouped by
  operation its per-operation table.

.EXAMPLE
  .\checks\wizard-15-vm-check.ps1
  .\checks\wizard-15-vm-check.ps1 -Drive X: -Trace C:\s3\results\trace-VM1.csv
#>
[CmdletBinding()]
param(
    [string]$Bin = (Join-Path $PSScriptRoot '..\bin'),
    [string]$Drive = 'X:',
    [string]$Trace = '',
    [string]$Document = ''
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version 3

# ---------------------------------------------------------------------------
# Wizard library: one stage per screen, progress, confirmations, summary.
# ---------------------------------------------------------------------------

$script:TotalStages = 0
$script:StageIndex = 0
$script:Notes = New-Object System.Collections.Generic.List[string]

function Clear-Screen { try { Clear-Host } catch { } }

function Banner([string]$Title, [string[]]$Lines) {
    Clear-Screen
    Write-Host ""
    Write-Host "  $Title" -ForegroundColor Cyan
    Write-Host "  $script:TotalStages stages" -ForegroundColor DarkGray
    Write-Host ""
    foreach ($l in $Lines) { Write-Host "  $l" -ForegroundColor DarkGray }
    Write-Host ""
    Pause-Step 'Ready to start? Press Enter'
}

function Stage([string]$Name) {
    Clear-Screen
    $script:StageIndex++
    Write-Host ""
    Write-Host ("  > Stage {0}/{1} - {2}" -f $script:StageIndex, $script:TotalStages, $Name) -ForegroundColor Cyan
    Write-Host ""
}

function Say([string]$Text)  { Write-Host "  $Text" }
function Step([string]$Text) { Write-Host "  * " -ForegroundColor Cyan -NoNewline; Write-Host $Text }
function Note([string]$Text) { Write-Host "  $Text" -ForegroundColor DarkGray }
function Warn([string]$Text) { Write-Host "  ! $Text" -ForegroundColor Yellow }
function Good([string]$Text) { Write-Host "  OK $Text" -ForegroundColor Green }
function Bad([string]$Text)  { Write-Host "  X  $Text" -ForegroundColor Red }

function Pause-Step([string]$Prompt = 'Press Enter to continue') {
    Write-Host "  $Prompt " -ForegroundColor DarkGray -NoNewline
    [void](Read-Host)
}

function Confirm-Step([string]$Question) {
    Write-Host "  ? $Question [y/N] " -ForegroundColor Yellow -NoNewline
    return ((Read-Host) -match '^[Yy]')
}

function Ask([string]$Prompt, [string]$Default) {
    if ($Default) { Write-Host "  $Prompt " -NoNewline; Write-Host "[Enter keeps $Default] " -ForegroundColor DarkGray -NoNewline }
    else { Write-Host "  $Prompt " -NoNewline }
    $v = Read-Host
    if (-not $v) { return $Default }
    return $v.Trim().Trim('"')
}

function Stop-Wizard([string]$Why) {
    Write-Host ""
    Bad $Why
    Write-Host ""
    exit 1
}

# ---------------------------------------------------------------------------
# Helpers for this check
# ---------------------------------------------------------------------------

$Bin = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($Bin)
$MarkExe = Join-Path $Bin 's3-mark.exe'
$SummaryExe = Join-Path $Bin 's3-summary.exe'
$Drive = $Drive.TrimEnd('\')

# Read-Trace reads the trace CSV while the client still has it open.
function Read-Trace([string]$Path) {
    $fs = [IO.File]::Open($Path, 'Open', 'Read', 'ReadWrite')
    try { $text = (New-Object IO.StreamReader($fs)).ReadToEnd() } finally { $fs.Dispose() }
    return @($text | ConvertFrom-Csv)
}

function Find-Mark($Rows, [string]$Action) {
    return @($Rows | Where-Object { $_.operation -eq 'MARK' -and $_.path -eq $Action })
}

function Invoke-Mark([string]$Action) {
    $out = & $MarkExe $Drive $Action 2>&1
    if ($LASTEXITCODE -ne 0) { Stop-Wizard "s3-mark failed: $out" }
    Good "$out"
}

# Unique names, so marks from earlier runs in the same trace can't be confused.
$stamp = Get-Date -Format 'HHmmss'
$StartAction = "vm-check open $stamp"
$EndAction = "vm-check done $stamp"

# ---------------------------------------------------------------------------
# STAGES
# ---------------------------------------------------------------------------

$script:TotalStages = 7

Banner "#15 VM check: s3-summary matches the trace" @(
    "This marks an action, opens a document in Word while it's marked, marks",
    "the end, then counts the trace rows between the two marks itself and",
    "compares them with what s3-summary reports. You open and close Word;",
    "the wizard does everything else. Stop any time with Ctrl+C."
)

# --- 1 ---------------------------------------------------------------------
Stage 'Find the tools, the mount and the trace'
foreach ($exe in $MarkExe, $SummaryExe) {
    if (-not (Test-Path -LiteralPath $exe)) { Stop-Wizard "missing $exe. Build with: go build -o bin/ ./cmd/... (or pass -Bin)" }
}
Good "found s3-mark and s3-summary in $Bin"
if (-not (Test-Path "$Drive\")) { Stop-Wizard "$Drive isn't mounted. Start s3-client first (or pass -Drive)." }
Good "$Drive is mounted"

if (-not $Trace) {
    $candidates = @(foreach ($dir in (Get-Location).Path, (Join-Path $PSScriptRoot '..'), 'C:\s3\results', 'C:\s3') {
            if (Test-Path -LiteralPath $dir) { Get-ChildItem -LiteralPath $dir -Filter 'trace-*.csv' -File -ErrorAction SilentlyContinue }
        }) | Sort-Object LastWriteTime -Descending
    if ($candidates.Count -gt 0) { $Trace = $candidates[0].FullName }
}
Say "The trace is the CSV the client writes, named in its -trace flag, or"
Say "trace-<session>-<time>.csv in the folder you started s3-client from."
$Trace = Ask "Trace CSV for the client mounted on ${Drive}:" $Trace
if (-not $Trace -or -not (Test-Path -LiteralPath $Trace)) { Stop-Wizard "trace not found: $Trace" }
$Trace = (Resolve-Path -LiteralPath $Trace).Path
Good "using $Trace"

if (-not $Document) {
    if (Test-Path -LiteralPath "$Drive\Docs\Report.docx") { $Document = "$Drive\Docs\Report.docx" }
}
$Document = Ask 'Word document to open:' $Document
if (-not $Document -or -not (Test-Path -LiteralPath $Document)) { Stop-Wizard "document not found: $Document" }
Good "will open $Document"
Write-Host ""
Pause-Step

# --- 2 ---------------------------------------------------------------------
Stage 'Close Word'
Say "Word must not already be running, so the trace shows a clean open."
while (Get-Process WINWORD -ErrorAction SilentlyContinue) {
    Warn 'Word is running (WINWORD.EXE). Close every Word window; check Task Manager for a background WINWORD.EXE.'
    Pause-Step 'Press Enter when Word is closed'
}
Good 'Word is not running'
Write-Host ""
Pause-Step

# --- 3 ---------------------------------------------------------------------
Stage 'Mark the start of the action'
Say "Marking `"$StartAction`" on $Drive ..."
Invoke-Mark $StartAction
Start-Sleep -Milliseconds 300
if ((Find-Mark (Read-Trace $Trace) $StartAction).Count -ne 1) {
    Stop-Wizard "the mark didn't appear in $Trace. That trace probably belongs to another client or run: check the client's -trace flag and run the wizard again with -Trace."
}
Good 'the MARK row is in the trace'
Write-Host ""
Pause-Step 'Press Enter, then the wizard opens the document'

# --- 4 ---------------------------------------------------------------------
Stage 'Open the document in Word'
Start-Process -FilePath $Document
Step 'Wait until the document has fully opened in Word.'
Step 'If a yellow Protected View bar appears, click Enable Editing.'
Step "Don't type or save anything: the action is just opening it."
Write-Host ""
Pause-Step 'Press Enter once the document is open and Word is idle'

# --- 5 ---------------------------------------------------------------------
Stage 'Mark the end, then close Word'
Say "Marking `"$EndAction`", so the action has an end ..."
Invoke-Mark $EndAction
Write-Host ""
Step 'Now close Word (no need to save). Closing is after the end mark, so it is not counted.'
while (Get-Process WINWORD -ErrorAction SilentlyContinue) {
    Pause-Step 'Press Enter when Word is closed'
}
Good 'Word is closed'
Write-Host ""
Pause-Step

# --- 6 ---------------------------------------------------------------------
Stage 'Compare the summary with the trace rows'
$rows = Read-Trace $Trace
$startRow = Find-Mark $rows $StartAction | Select-Object -First 1
$endRow = Find-Mark $rows $EndAction | Select-Object -First 1
if (-not $startRow -or -not $endRow) { Stop-Wizard 'one of the marks is missing from the trace' }
$from = [DateTimeOffset]::Parse($startRow.time)
$to = [DateTimeOffset]::Parse($endRow.time)
$inside = @($rows | Where-Object {
        $_.operation -ne 'MARK' -and ($t = [DateTimeOffset]::Parse($_.time)) -ge $from -and $t -lt $to
    })
$byHandCalls = [int](($inside | Measure-Object -Property server_calls -Sum).Sum)
$byHandOps = @{}
foreach ($g in ($inside | Group-Object operation)) { $byHandOps[$g.Name] = $g.Count }

$summaryCsv = & $SummaryExe -csv $Trace 2>&1
if ($LASTEXITCODE -ne 0) { Stop-Wizard "s3-summary failed: $summaryCsv" }
$summary = @($summaryCsv | ConvertFrom-Csv | Where-Object action -eq $StartAction)
$total = $summary | Where-Object operation -eq 'TOTAL' | Select-Object -First 1
if (-not $total) { Stop-Wizard "s3-summary has no `"$StartAction`" action" }
$sumOps = @{}
foreach ($s in ($summary | Where-Object operation -ne 'TOTAL')) { $sumOps[$s.operation] = [int]$s.callbacks }

$failures = New-Object System.Collections.Generic.List[string]
$table = New-Object System.Collections.Generic.List[object]
$table.Add([pscustomobject]@{ What = 'callbacks (rows)'; Trace = $inside.Count; Summary = [int]$total.callbacks })
$table.Add([pscustomobject]@{ What = 'server calls'; Trace = $byHandCalls; Summary = [int]$total.server_calls })
foreach ($op in (@($byHandOps.Keys) + @($sumOps.Keys) | Sort-Object -Unique)) {
    $a = if ($byHandOps.ContainsKey($op)) { $byHandOps[$op] } else { 0 }
    $b = if ($sumOps.ContainsKey($op)) { $sumOps[$op] } else { 0 }
    $table.Add([pscustomobject]@{ What = "  $op"; Trace = $a; Summary = $b })
}
foreach ($r in $table) {
    if ($r.Trace -ne $r.Summary) { $failures.Add("$($r.What.Trim()): trace $($r.Trace), summary $($r.Summary)") }
}
$table | Format-Table @{ n = 'Count'; e = { $_.What } }, @{ n = 'From the trace rows'; e = { $_.Trace } },
    @{ n = 'From s3-summary'; e = { $_.Summary } }, @{ n = 'Match'; e = { if ($_.Trace -eq $_.Summary) { 'same' } else { 'DIFFERENT' } } } -AutoSize |
    Out-String -Width 200 | Write-Host
Note "Rows counted: those with a start time from the first mark up to the second, MARK rows excluded."
Write-Host ""
if ($failures.Count -eq 0) { Good 'every count matches' } else { foreach ($f in $failures) { Bad $f } }
Write-Host ""
Pause-Step

# --- 7 ---------------------------------------------------------------------
Stage 'Result'
$result = if ($failures.Count -eq 0) { 'PASS' } else { 'FAIL' }
$line = "VM check: marked ""$StartAction"", opened $(Split-Path -Leaf $Document) in Word, marked the end. " +
    "s3-summary reported $($total.callbacks) callbacks and $($total.server_calls) server calls; " +
    "the trace rows between the marks: $($inside.Count) callbacks and $byHandCalls server calls, " +
    "$($byHandOps.Count) operations. $result."
$reportPath = [IO.Path]::ChangeExtension($Trace, ".vm-check-$stamp.txt")
@($line, '', ($table | Format-Table -AutoSize | Out-String -Width 200), '', ($summaryCsv -join "`r`n")) |
    Out-File -FilePath $reportPath -Encoding utf8
if ($failures.Count -eq 0) {
    Write-Host "  PASS: s3-summary matches the trace" -ForegroundColor Green
} else {
    Write-Host "  FAIL: $($failures.Count) count(s) differ" -ForegroundColor Red
}
Write-Host ""
Say 'For #15, paste this:'
Write-Host ""
Write-Host "  $line"
Write-Host ""
Note "Saved, with the full comparison and the summary CSV, to $reportPath"
Write-Host ""
if ($failures.Count -gt 0) { exit 1 }
