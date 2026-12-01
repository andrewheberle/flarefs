#Requires -Version 5.1
<#
.SYNOPSIS
  Automated checks for the S3 spike (#18), run in CI or by hand on a Windows VM.

.DESCRIPTION
  Prepares sample content, runs s3-server and s3-client on this machine,
  checks the mounted Volume, and prints a results table. Exits 1 if any check
  fails. Needs WinFsp installed and the three binaries built for Windows.

  Covers tickets #11, #12 and #15 (trace marks and the summary), plus a quick check of Share modes across
  Sessions. The full stage-1 Share mode comparison with NTFS (#13, #14) is
  run-share-checks.ps1.

.EXAMPLE
  .\checks\run-checks.ps1 -Bin .\bin -Work .\check-run
#>
[CmdletBinding()]
param(
    [string]$Bin = (Join-Path $PSScriptRoot '..\bin'),
    [string]$Work = (Join-Path $PSScriptRoot '..\check-run'),
    [int]$Port = 18080,
    [string]$Drive = 'X:',
    [string]$Drive2 = 'Z:'   # a second mount of the same Volume: a second Session
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version 3

# Resolve against PowerShell's current location. [IO.Path]::GetFullPath uses
# the process's directory, which in Windows PowerShell 5.1 is often
# C:\Windows\System32 rather than where you are.
$Bin = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($Bin)
$Work = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($Work)
$ServerExe = Join-Path $Bin 's3-server.exe'
$ClientExe = Join-Path $Bin 's3-client.exe'
$SamplesExe = Join-Path $Bin 's3-samples.exe'
$MarkExe = Join-Path $Bin 's3-mark.exe'
$SummaryExe = Join-Path $Bin 's3-summary.exe'
$Base = "http://127.0.0.1:$Port"

# --- results ---------------------------------------------------------------

$Results = New-Object System.Collections.Generic.List[object]

function Add-Result([string]$Check, [string]$Status, [string]$Detail) {
    $Results.Add([pscustomobject]@{ Check = $Check; Status = $Status; Detail = $Detail })
    $colour = @{ PASS = 'Green'; FAIL = 'Red'; INFO = 'Cyan' }[$Status]
    Write-Host ("[{0}] {1}: {2}" -f $Status, $Check, $Detail) -ForegroundColor $colour
}

# Invoke-Check runs a test block that returns a detail string on success and
# throws on failure.
function Invoke-Check([string]$Name, [scriptblock]$Test) {
    try {
        $detail = & $Test
        Add-Result $Name 'PASS' ([string]$detail)
    } catch {
        Add-Result $Name 'FAIL' $_.Exception.Message
    }
}

function Assert([bool]$Condition, [string]$Message) {
    if (-not $Condition) { throw $Message }
}

# --- helpers ---------------------------------------------------------------

# Read-Shared reads a file another process still has open for writing.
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

function Invoke-Native([string]$Exe, [string[]]$Arguments) {
    & $Exe @Arguments
    if ($LASTEXITCODE -ne 0) { throw "$Exe exited with $LASTEXITCODE" }
}

# Server-Stat asks the server directly about a path.
function Server-Stat([string]$Path) {
    Invoke-RestMethod -Uri ("$Base/v1/stat?path=" + [uri]::EscapeDataString($Path))
}

# UnixNsToUtc converts the server's Unix-nanosecond timestamps.
function UnixNsToUtc([long]$Ns) {
    New-Object DateTime ((621355968000000000 + [long][math]::Floor($Ns / 100)), [DateTimeKind]::Utc)
}

function Quote([string]$s) { '"' + $s + '"' }

# FileId reads the Windows file ID (index number) of a file or folder. fsutil
# would do this, but it insists on local NTFS volumes.
Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
using Microsoft.Win32.SafeHandles;
using FT = System.Runtime.InteropServices.ComTypes.FILETIME;

namespace FlareFSCheck {
    public static class FileId {
        [StructLayout(LayoutKind.Sequential)]
        struct ByHandleFileInformation {
            public uint Attributes;
            public FT Created, Accessed, Written;
            public uint VolumeSerial, SizeHigh, SizeLow, Links, IndexHigh, IndexLow;
        }

        [DllImport("kernel32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
        static extern SafeFileHandle CreateFileW(string name, uint access, uint share,
            IntPtr security, uint disposition, uint flags, IntPtr template);

        [DllImport("kernel32.dll", SetLastError = true)]
        static extern bool GetFileInformationByHandle(SafeFileHandle handle, out ByHandleFileInformation info);

        [DllImport("kernel32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
        static extern bool MoveFileExW(string from, string to, uint flags);

        [DllImport("kernel32.dll", SetLastError = true)]
        static extern bool SetFileTime(SafeFileHandle handle, IntPtr created, IntPtr accessed, ref long written);

        public static ulong Get(string path) {
            // FILE_READ_ATTRIBUTES, share everything, OPEN_EXISTING,
            // FILE_FLAG_BACKUP_SEMANTICS so folders open too.
            using (var h = CreateFileW(path, 0x80, 7, IntPtr.Zero, 3, 0x02000000, IntPtr.Zero)) {
                if (h.IsInvalid) throw new System.ComponentModel.Win32Exception();
                ByHandleFileInformation info;
                if (!GetFileInformationByHandle(h, out info)) throw new System.ComponentModel.Win32Exception();
                return ((ulong)info.IndexHigh << 32) | info.IndexLow;
            }
        }

        // Move renames, replacing an existing target only when asked
        // (MOVEFILE_REPLACE_EXISTING).
        public static void Move(string from, string to, bool replace) {
            if (!MoveFileExW(from, to, replace ? 1u : 0u)) throw new System.ComponentModel.Win32Exception();
        }

        // SetWriteTime sets "last written" on an open handle, as copy tools do.
        public static void SetWriteTime(SafeFileHandle handle, DateTime utc) {
            long ft = utc.ToFileTimeUtc();
            if (!SetFileTime(handle, IntPtr.Zero, IntPtr.Zero, ref ft)) throw new System.ComponentModel.Win32Exception();
        }
    }
}
'@

$script:ServerProc = $null
$script:ServerLog = Join-Path $Work 'server.log'

function Start-Server {
    $script:ServerProc = Start-Process -FilePath $ServerExe -PassThru -NoNewWindow `
        -ArgumentList @('-listen', "127.0.0.1:$Port", '-preload', (Quote $Source), '-v') `
        -RedirectStandardError $script:ServerLog -RedirectStandardOutput "$script:ServerLog.out"
    Wait-Until { try { Invoke-RestMethod "$Base/v1/volume" | Out-Null; $true } catch { $false } } 20 'the server'
}

function Stop-Server {
    if ($script:ServerProc -and -not $script:ServerProc.HasExited) {
        Stop-Process -Id $script:ServerProc.Id -Force
        $script:ServerProc.WaitForExit(10000) | Out-Null
    }
}

$script:Clients = New-Object System.Collections.Generic.List[object]

function Start-Client([string]$Name, [string[]]$Extra = @(), [string]$MountDrive = $Drive) {
    $c = [pscustomobject]@{
        Name  = $Name
        Drive = $MountDrive
        Stop  = Join-Path $Work "$Name.stop"
        Trace = Join-Path $Work "trace-$Name.csv"
        Log   = Join-Path $Work "client-$Name.log"
        Proc  = $null
    }
    Remove-Item -LiteralPath $c.Stop -ErrorAction SilentlyContinue
    $arguments = @('-server', $Base, '-mount', $MountDrive, '-session', $Name,
        '-trace', (Quote $c.Trace), '-stop-file', (Quote $c.Stop)) + $Extra
    $c.Proc = Start-Process -FilePath $ClientExe -PassThru -NoNewWindow -ArgumentList $arguments `
        -RedirectStandardError $c.Log -RedirectStandardOutput "$($c.Log).out"
    $script:Clients.Add($c)
    try {
        Wait-Until { if ($c.Proc.HasExited) { throw "client exited early: $(Read-Shared $c.Log)" }; Test-Path "$($c.Drive)\" } 30 "$MountDrive to mount"
    } catch {
        throw "starting client ${Name}: $($_.Exception.Message)"
    }
    return $c
}

function Stop-Client($c) {
    New-Item -ItemType File -Path $c.Stop -Force | Out-Null
    if (-not $c.Proc.WaitForExit(30000)) {
        Stop-Process -Id $c.Proc.Id -Force
        throw "client $($c.Name) didn't exit within 30s of the stop file"
    }
    Wait-Until { -not (Test-Path "$($c.Drive)\") } 15 "$($c.Drive) to unmount"
}

# Open-Stream opens a read/write FileStream that other handles may share. The
# arguments are typed: Windows PowerShell 5.1 can't choose between
# FileStream's FileAccess and FileSystemRights constructors when given
# strings.
function Open-Stream([string]$Path, [IO.FileMode]$Mode, [switch]$WriteThrough) {
    $options = [IO.FileOptions]::None
    if ($WriteThrough) { $options = [IO.FileOptions]::WriteThrough }
    New-Object IO.FileStream -ArgumentList $Path, $Mode, ([IO.FileAccess]::ReadWrite), ([IO.FileShare]::ReadWrite), 4096, $options
}

# Count-ServerLog counts server log lines matching a regular expression.
function Count-ServerLog([string]$Pattern) {
    ([regex]::Matches((Read-Shared $script:ServerLog), $Pattern)).Count
}

function Get-Trace($c) { Read-Shared $c.Trace | ConvertFrom-Csv }

# Get-RelativeItems lists everything under a root, keyed by path relative to it.
function Get-RelativeItems([string]$Root) {
    $len = $Root.TrimEnd('\').Length
    Get-ChildItem -LiteralPath "$($Root.TrimEnd('\'))\" -Recurse -Force | ForEach-Object {
        [pscustomobject]@{ Rel = $_.FullName.Substring($len); Item = $_ }
    }
}

# --- prepare content -------------------------------------------------------

foreach ($exe in $ServerExe, $ClientExe, $SamplesExe, $MarkExe, $SummaryExe) {
    if (-not (Test-Path -LiteralPath $exe)) { throw "missing $exe; build with: go build -o bin/ ./cmd/..." }
}
if (Test-Path "$Drive\") { throw "$Drive is already in use; pick another with -Drive" }
if (Test-Path "$Drive2\") { throw "$Drive2 is already in use; pick another with -Drive2" }

Remove-Item -LiteralPath $Work -Recurse -Force -ErrorAction SilentlyContinue
New-Item -ItemType Directory -Path $Work | Out-Null
$Seeds = Join-Path $Work 'seeds'
$Source = Join-Path $Work 'volume'
Invoke-Native $SamplesExe @('-make-seeds', $Seeds)
Invoke-Native $SamplesExe @('-seeds', $Seeds, '-out', (Join-Path $Source 'Explorer test'), '-count', '50')
New-Item -ItemType Directory -Path (Join-Path $Source 'Docs\Archive') -Force | Out-Null
Copy-Item (Join-Path $Seeds 'seed.docx') (Join-Path $Source 'Docs\Report.docx')
Copy-Item (Join-Path $Seeds 'seed.xlsx') (Join-Path $Source 'Docs\Budget.xlsx')
Copy-Item (Join-Path $Seeds 'seed.docx') (Join-Path $Source 'Docs\Archive\Old Report.docx')
$Owner = Join-Path $Source 'Docs\~$Report.docx'
Set-Content -LiteralPath $Owner -Value 'owner file'
(Get-Item -LiteralPath $Owner -Force).Attributes = 'Hidden, Archive'

# --- run -------------------------------------------------------------------

try {
    Start-Server

    # Snapshot the source after the server has loaded it. NTFS updates a
    # folder's write time shortly after files inside it change, so a snapshot
    # taken straight after preparing the content can be milliseconds stale.
    $SourceItems = @(Get-RelativeItems $Source)
    $SourceHash = @{}
    foreach ($s in $SourceItems) {
        if (-not $s.Item.PSIsContainer) { $SourceHash[$s.Rel] = (Get-FileHash -LiteralPath $s.Item.FullName).Hash }
    }

    # Default mode: network drive. Most of #11's checks run here.
    $net = Start-Client 'ci-net'

    Invoke-Check 'Session registered' {
        Assert ((Read-Shared $script:ServerLog) -match 'session "ci-net" registered') 'server log has no registration'
        'server logged the registration'
    }

    Invoke-Check 'Mounted as a network drive' {
        $disk = Get-CimInstance Win32_LogicalDisk -Filter "DeviceID='$Drive'"
        Assert ($null -ne $disk) "$Drive not listed as a logical disk"
        Assert ($disk.DriveType -eq 4) "DriveType is $($disk.DriveType), expected 4 (network)"
        "DriveType 4, provider '$($disk.ProviderName)'"
    }

    Invoke-Check 'Filesystem name is FlareFS' {
        $format = (New-Object IO.DriveInfo $Drive).DriveFormat
        Assert ($format -eq 'FlareFS') "filesystem name is '$format'"
        $format
    }

    try {
        $unc = Test-Path -LiteralPath '\\flarefs\spike\Docs'
        Add-Result 'Bare UNC path \\flarefs\spike' 'INFO' $(if ($unc) { 'resolves' } else { 'does not resolve (drive letter only)' })
    } catch {
        Add-Result 'Bare UNC path \\flarefs\spike' 'INFO' "does not resolve: $($_.Exception.Message)"
    }

    $MountItems = @(Get-RelativeItems $Drive)

    Invoke-Check 'Listing matches the source, names in stored case' {
        $diff = Compare-Object @($SourceItems.Rel) @($MountItems.Rel) -CaseSensitive
        Assert ($null -eq $diff) ("differences: " + (($diff | ForEach-Object { "$($_.SideIndicator) $($_.InputObject)" }) -join '; '))
        "$($MountItems.Count) entries"
    }

    Invoke-Check 'Lookups ignore case' {
        foreach ($p in "$Drive\DOCS\REPORT.DOCX", "$Drive\docs\archive\OLD REPORT.docx", "$Drive\explorer TEST") {
            Assert (Test-Path -LiteralPath $p) "not found: $p"
        }
        'upper- and lower-case paths resolve'
    }

    Invoke-Check 'Hidden files are hidden' {
        $owner = Get-Item -LiteralPath "$Drive\Docs\~`$Report.docx" -Force
        Assert ($owner.Attributes -band [IO.FileAttributes]::Hidden) "attributes are $($owner.Attributes)"
        $visible = @(Get-ChildItem -LiteralPath "$Drive\Docs" | Where-Object Name -like '~$*')
        Assert ($visible.Count -eq 0) 'owner file listed without -Force'
        "~`$Report.docx is $($owner.Attributes)"
    }

    $byRel = @{}
    foreach ($m in $MountItems) { $byRel[$m.Rel] = $m.Item }

    Invoke-Check 'Attributes match the source' {
        $bad = foreach ($s in $SourceItems) {
            $m = $byRel[$s.Rel]
            if ($m -and $m.Attributes -ne $s.Item.Attributes) { "$($s.Rel): $($m.Attributes) vs $($s.Item.Attributes)" }
        }
        Assert ($null -eq $bad) ($bad -join '; ')
        "$($SourceItems.Count) entries"
    }

    # Folders' written times are left out here: on the CI runner, something
    # (probably Defender scanning the new files) keeps touching the source
    # folders for a few milliseconds after the server has read them. The
    # next check compares folders' times exactly with what the server holds.
    Invoke-Check 'Created times, and files'' written times, match the source' {
        $bad = foreach ($s in $SourceItems) {
            $m = $byRel[$s.Rel]
            if (-not $m) { continue }
            if ($m.CreationTimeUtc -ne $s.Item.CreationTimeUtc) { "$($s.Rel) created $($m.CreationTimeUtc.ToString('o')) vs $($s.Item.CreationTimeUtc.ToString('o'))" }
            if (-not $s.Item.PSIsContainer -and $m.LastWriteTimeUtc -ne $s.Item.LastWriteTimeUtc) { "$($s.Rel) written $($m.LastWriteTimeUtc.ToString('o')) vs $($s.Item.LastWriteTimeUtc.ToString('o'))" }
        }
        Assert ($null -eq $bad) ($bad -join '; ')
        'exact match'
    }

    Invoke-Check 'Timestamps match what the server holds' {
        $bad = foreach ($rel in '\Docs', '\Docs\Report.docx', '\Docs\~$Report.docx', '\Explorer test') {
            $e = Server-Stat $rel
            $m = $byRel[$rel]
            if ($m.CreationTimeUtc -ne (UnixNsToUtc $e.created)) { "$rel created" }
            if ($m.LastAccessTimeUtc -ne (UnixNsToUtc $e.accessed)) { "$rel accessed" }
            if ($m.LastWriteTimeUtc -ne (UnixNsToUtc $e.written)) { "$rel written" }
        }
        Assert ($null -eq $bad) ("mismatch: " + ($bad -join ', '))
        'created, accessed and written exact for 4 entries'
    }

    Invoke-Check 'Stable ID is the Windows file ID' {
        $checked = foreach ($rel in '\Docs', '\Docs\Report.docx', '\Docs\Archive\Old Report.docx') {
            $fileId = [FlareFSCheck.FileId]::Get("$Drive$rel")
            $serverId = [uint64](Server-Stat $rel).id
            Assert ($fileId -eq $serverId) "${rel}: file ID $fileId, server ID $serverId"
            "$rel=$fileId"
        }
        $checked -join ', '
    }

    Invoke-Check 'Content reads back identical' {
        $bad = foreach ($rel in $SourceHash.Keys) {
            $h = (Get-FileHash -LiteralPath "$Drive$rel").Hash
            if ($h -ne $SourceHash[$rel]) { $rel }
        }
        Assert ($null -eq $bad) ("differs: " + ($bad -join ', '))
        "$($SourceHash.Count) files"
    }

    Invoke-Check 'Content fetched in one server call per open' {
        $reads = @(Get-Trace $net | Where-Object { $_.operation -eq 'Read' -and $_.path -eq '\Docs\Report.docx' })
        Assert ($reads.Count -gt 0) 'no Read rows for \Docs\Report.docx'
        $fetches = @($reads | Where-Object { [int]$_.server_calls -gt 0 })
        $max = ($reads | ForEach-Object { [int]$_.server_calls } | Measure-Object -Maximum).Maximum
        Assert ($max -eq 1) "a Read made $max server calls"
        Assert ($fetches.Count -ge 1) 'no Read fetched content'
        "$($reads.Count) Read rows, $($fetches.Count) with one fetch"
    }

    # --- trace marks and the summary (#15) ---------------------------------

    Invoke-Check 'A marked action is summarised from the trace' {
        Invoke-Native $MarkExe @($Drive, 'read the budget') | Out-Null
        [IO.File]::ReadAllBytes("$Drive\Docs\Budget.xlsx") | Out-Null
        Invoke-Native $MarkExe @($Drive, 'after the budget') | Out-Null
        $rows = @(Get-Trace $net)
        $marks = @($rows | Where-Object operation -eq 'MARK')
        $first = $marks | Where-Object path -eq 'read the budget' | Select-Object -First 1
        $next = $marks | Where-Object path -eq 'after the budget' | Select-Object -First 1
        Assert ($null -ne $first -and $null -ne $next) "marks in the trace: $(($marks | ForEach-Object path) -join ', ')"
        Assert (@($marks | Where-Object path -eq 'read the budget').Count -eq 1) 'the action was marked more than once'
        $from = [DateTimeOffset]::Parse($first.time); $to = [DateTimeOffset]::Parse($next.time)
        $inside = @($rows | Where-Object { $_.operation -ne 'MARK' -and ($t = [DateTimeOffset]::Parse($_.time)) -ge $from -and $t -lt $to })
        Assert (@($inside | Where-Object { $_.path -like '*.flarefs-mark*' }).Count -eq 0) 'marking added callbacks of its own to the trace'
        $calls = ($inside | Measure-Object -Property server_calls -Sum).Sum
        $summary = @(& $SummaryExe -csv $net.Trace | ConvertFrom-Csv)
        $total = $summary | Where-Object { $_.action -eq 'read the budget' -and $_.operation -eq 'TOTAL' }
        Assert ($null -ne $total) "the summary has no 'read the budget' action"
        Assert ([int]$total.callbacks -eq $inside.Count) "the summary counts $($total.callbacks) callbacks; the trace has $($inside.Count)"
        Assert ([int]$total.server_calls -eq $calls) "the summary counts $($total.server_calls) server calls; the trace has $calls"
        $reads = $summary | Where-Object { $_.action -eq 'read the budget' -and $_.operation -eq 'Read' }
        Assert ($null -ne $reads) 'the summary shows no Read for the action'
        "$($total.callbacks) callbacks and $($total.server_calls) server calls, matching the trace"
    }

    # --- writes (#12) -----------------------------------------------------
    # A second mount of the same Volume is a second Session: it sees another
    # Session's changes only after they're committed (close-to-open).
    $W = "$Drive\Write tests"
    $W2 = "$Drive2\Write tests"
    # Each network mount needs its own prefix, even for the same Volume.
    $net2 = Start-Client 'ci-net2' @('-prefix', '\flarefs\spike2') $Drive2

    Invoke-Check 'Create a folder and file, write, read back' {
        New-Item -ItemType Directory -Path $W -ErrorAction Stop | Out-Null
        [IO.File]::WriteAllText("$W\note.txt", 'first version')
        $back = [IO.File]::ReadAllText("$W\note.txt")
        Assert ($back -eq 'first version') "read back '$back'"
        'written and read back in the same Session'
    }

    Invoke-Check 'The other Session sees the file after close' {
        $back = [IO.File]::ReadAllText("$W2\note.txt")
        Assert ($back -eq 'first version') "the other Session read '$back'"
        'read back through the second mount'
    }

    Invoke-Check 'Changes stay in the Working copy until the Commit' {
        $bytes = [Text.Encoding]::UTF8.GetBytes('second version, longer')
        $fs = Open-Stream "$W\note.txt" Open -WriteThrough
        try {
            $fs.SetLength(0); $fs.Write($bytes, 0, $bytes.Length); $fs.Flush()   # to the filesystem, without FlushFileBuffers
            # This read shares write: a plain ReadAllText denies it, and the
            # writing handle on the other mount makes that a Sharing violation.
            $other = Read-Shared "$W2\note.txt"
            Assert ($other -eq 'first version') "the other Session already sees '$other' before the Commit"
            $len = (Get-Item -LiteralPath "$W\note.txt").Length
            Assert ($len -eq $bytes.Length) "this Session shows $len bytes while open, expected $($bytes.Length)"
        } finally { $fs.Dispose() }
        Wait-Until { [IO.File]::ReadAllText("$W2\note.txt") -eq 'second version, longer' } 10 'the Commit to reach the other Session'
        'the other Session saw the old content until close; this Session saw the new size'
    }

    Invoke-Check 'A Share mode is enforced across Sessions' {
        [IO.File]::WriteAllText("$W\locked.docx", 'editing')
        [IO.File]::WriteAllText("$W2\incoming.docx", 'other')
        # Office opens a document for editing like this: read and write,
        # sharing read only.
        $fs = New-Object IO.FileStream -ArgumentList "$W\locked.docx", ([IO.FileMode]::Open), ([IO.FileAccess]::ReadWrite), ([IO.FileShare]::Read)
        try {
            $why = ''
            try {
                (New-Object IO.FileStream -ArgumentList "$W2\locked.docx", ([IO.FileMode]::Open), ([IO.FileAccess]::ReadWrite), ([IO.FileShare]::ReadWrite)).Dispose()
            } catch { $e = $_.Exception; while ($e.InnerException) { $e = $e.InnerException }; $why = $e.HResult }
            Assert ($why -eq -2147024864) "opening for write through the other mount gave '$why', expected a sharing violation (0x80070020)"
            $read = Read-Shared "$W2\locked.docx"
            Assert ($read -eq 'editing') "a read-only open through the other mount read '$read'"
            $why = ''
            try { [FlareFSCheck.FileId]::Move("$W2\incoming.docx", "$W2\locked.docx", $true) } catch { $why = $_.Exception.Message }
            Assert ($why -ne '') 'the other Session replaced the open document'
        } finally { $fs.Dispose() }
        (New-Object IO.FileStream -ArgumentList "$W2\locked.docx", ([IO.FileMode]::Open), ([IO.FileAccess]::ReadWrite), ([IO.FileShare]::ReadWrite)).Dispose()
        'write refused and replace refused while open; read allowed; write allowed after close'
    }

    Invoke-Check 'A case-only rename keeps the stable ID' {
        $before = [FlareFSCheck.FileId]::Get("$W\note.txt")
        [IO.File]::Move("$W\note.txt", "$W\Note.txt")
        $listed = @(Get-ChildItem -LiteralPath $W2 -Force | ForEach-Object Name)
        Assert ($listed -ccontains 'Note.txt') "the other Session lists: $($listed -join ', ')"
        $after = [FlareFSCheck.FileId]::Get("$W\Note.txt")
        Assert ($before -eq $after) "file ID changed from $before to $after"
        "ID $after kept"
    }

    Invoke-Check 'A move across folders keeps the stable ID' {
        New-Item -ItemType Directory -Path "$W\Sub" -ErrorAction Stop | Out-Null
        $before = [FlareFSCheck.FileId]::Get("$W\Note.txt")
        $content = [IO.File]::ReadAllText("$W\Note.txt")
        [IO.File]::Move("$W\Note.txt", "$W\Sub\Moved.txt")
        Assert (-not (Test-Path -LiteralPath "$W2\Note.txt")) 'still at the old path for the other Session'
        Assert ([IO.File]::ReadAllText("$W2\Sub\Moved.txt") -eq $content) 'content differs at the new path'
        $after = [FlareFSCheck.FileId]::Get("$W\Sub\Moved.txt")
        Assert ($before -eq $after) "file ID changed from $before to $after"
        "ID $after kept"
    }

    Invoke-Check 'Replacing an existing file works only when asked' {
        [IO.File]::WriteAllText("$W\old.txt", 'old')
        [IO.File]::WriteAllText("$W\new.txt", 'new')
        $refused = $false
        try { [FlareFSCheck.FileId]::Move("$W\new.txt", "$W\old.txt", $false) } catch { $refused = $true }
        Assert $refused 'renaming onto an existing file succeeded without asking to replace'
        [FlareFSCheck.FileId]::Move("$W\new.txt", "$W\old.txt", $true)
        Assert ([IO.File]::ReadAllText("$W2\old.txt") -eq 'new') 'old.txt was not replaced'
        Assert (-not (Test-Path -LiteralPath "$W2\new.txt")) 'new.txt still exists'
        'refused without replace; replaced with it'
    }

    Invoke-Check 'Replacing a folder is refused' {
        $refused = $false; $why = ''
        try { [FlareFSCheck.FileId]::Move("$W\old.txt", "$W\Sub", $true) } catch { $refused = $true; $why = $_.Exception.Message }
        Assert $refused 'a file replaced a folder'
        Assert (Test-Path -LiteralPath "$W2\Sub" -PathType Container) 'the folder is gone'
        "refused: $($why.Trim())"
    }

    Invoke-Check 'An Office-style save replaces the original from a temp file' {
        [IO.File]::WriteAllText("$W\report.docx", 'v1')
        [IO.File]::WriteAllText("$W\~WRD0001.tmp", 'v2 saved')
        [IO.File]::Replace("$W\~WRD0001.tmp", "$W\report.docx", [NullString]::Value)   # no backup file
        Assert ([IO.File]::ReadAllText("$W2\report.docx") -eq 'v2 saved') 'the other Session sees the old content'
        Assert (-not (Test-Path -LiteralPath "$W2\~WRD0001.tmp")) 'the temp file was left behind'
        'replaced, with no temp file left'
    }

    Invoke-Check 'Attributes and explicit times reach the other Session' {
        $p = "$W\attrs.txt"; [IO.File]::WriteAllText($p, 'x')
        $t = New-Object DateTime 2020, 1, 2, 3, 4, 5, ([DateTimeKind]::Utc)
        (Get-Item -LiteralPath $p).Attributes = 'Hidden, Archive'
        [IO.File]::SetLastWriteTimeUtc($p, $t)
        [IO.File]::SetCreationTimeUtc($p, $t)
        $o = Get-Item -LiteralPath "$W2\attrs.txt" -Force
        Assert ($o.Attributes -band [IO.FileAttributes]::Hidden) "attributes are $($o.Attributes)"
        Assert ($o.LastWriteTimeUtc -eq $t) "written is $($o.LastWriteTimeUtc.ToString('o'))"
        Assert ($o.CreationTimeUtc -eq $t) "created is $($o.CreationTimeUtc.ToString('o'))"
        "Hidden; created and written $($t.ToString('o'))"
    }

    Invoke-Check 'A time set on the writing handle survives the Commit' {
        $p = "$W\explicit.txt"
        $t = New-Object DateTime 2019, 6, 7, 8, 9, 10, ([DateTimeKind]::Utc)
        $fs = Open-Stream $p Create
        try {
            $b = [Text.Encoding]::UTF8.GetBytes('content'); $fs.Write($b, 0, $b.Length); $fs.Flush()
            [FlareFSCheck.FileId]::SetWriteTime($fs.SafeFileHandle, $t)   # as copy tools do
        } finally { $fs.Dispose() }   # the Commit happens here
        Assert ([IO.File]::ReadAllText("$W2\explicit.txt") -eq 'content') 'the content was not committed'
        $o = Get-Item -LiteralPath "$W2\explicit.txt"
        Assert ($o.LastWriteTimeUtc -eq $t) "written is $($o.LastWriteTimeUtc.ToString('o')), expected $($t.ToString('o'))"
        'kept as set'
    }

    Invoke-Check 'Overwriting a file never fetches its old content' {
        [IO.File]::WriteAllText("$W\overwrite.txt", 'original content')
        $id = (Server-Stat '\Write tests\overwrite.txt').id
        $before = Count-ServerLog "GET /v1/content id=$id "
        [IO.File]::WriteAllText("$W2\overwrite.txt", 'replaced')   # the other Session, which has never read it
        $after = Count-ServerLog "GET /v1/content id=$id "
        Assert ($after -eq $before) "the old content was fetched $($after - $before) time(s)"
        Assert ([IO.File]::ReadAllText("$W\overwrite.txt") -eq 'replaced') 'the overwrite was not committed'
        'no fetch for an overwrite'
    }

    Invoke-Check 'A Handle that only reads never commits' {
        $id = (Server-Stat '\Write tests\overwrite.txt').id
        $before = Count-ServerLog "commit id=$id "
        [IO.File]::ReadAllText("$W2\overwrite.txt") | Out-Null
        Get-Item -LiteralPath "$W2\overwrite.txt" | Out-Null
        $after = Count-ServerLog "commit id=$id "
        Assert ($after -eq $before) "reading caused $($after - $before) Commit(s)"
        'no Commit'
    }

    Invoke-Check 'Deleting a non-empty folder is refused; files and empty folders delete' {
        $refused = $false
        try { [IO.Directory]::Delete($W, $false) } catch { $refused = $true }
        Assert $refused 'a non-empty folder was deleted'
        Remove-Item -LiteralPath "$W\old.txt" -ErrorAction Stop
        Assert (-not (Test-Path -LiteralPath "$W2\old.txt")) 'the other Session still sees old.txt'
        Remove-Item -LiteralPath "$W\Sub\Moved.txt" -ErrorAction Stop
        [IO.Directory]::Delete("$W\Sub", $false)
        Assert (-not (Test-Path -LiteralPath "$W2\Sub")) 'the other Session still sees Sub'
        'refused for a non-empty folder; a file and an empty folder deleted'
    }

    Stop-Client $net2

    Invoke-Check 'Clean stop drops the Session' {
        Stop-Client $net
        Assert ((Read-Shared $script:ServerLog) -match 'session "ci-net" dropped') 'server log has no drop'
        'unmounted, and the server logged the drop'
    }

    # Diagnostic flags.
    Invoke-Check '-local-disk mounts as a local disk and browses' {
        $c = Start-Client 'ci-local' @('-local-disk')
        try {
            $disk = Get-CimInstance Win32_LogicalDisk -Filter "DeviceID='$Drive'"
            Assert ($disk.DriveType -ne 4) "DriveType is still 4 (network)"
            Assert ((Get-FileHash -LiteralPath "$Drive\Docs\Report.docx").Hash -eq $SourceHash['\Docs\Report.docx']) 'content differs'
            "DriveType $($disk.DriveType)"
        } finally { Stop-Client $c }
    }

    Invoke-Check '-ntfs reports the filesystem name as NTFS' {
        $c = Start-Client 'ci-ntfs' @('-ntfs')
        try {
            $format = (New-Object IO.DriveInfo $Drive).DriveFormat
            Assert ($format -eq 'NTFS') "filesystem name is '$format'"
            Assert (Test-Path -LiteralPath "$Drive\Docs\Report.docx") 'browse failed'
            $format
        } finally { Stop-Client $c }
    }

    Invoke-Check '-latency 60ms adds 60 ms per server call' {
        $c = Start-Client 'ci-latency' @('-latency', '60ms')
        try {
            Get-ChildItem -LiteralPath "$Drive\Docs" -Force | Out-Null
            Get-FileHash -LiteralPath "$Drive\Docs\Report.docx" | Out-Null
        } finally { Stop-Client $c }
        $rows = @(Get-Trace $c | Where-Object { [int]$_.server_calls -gt 0 })
        Assert ($rows.Count -gt 0) 'no rows with server calls'
        $short = @($rows | Where-Object { [long]$_.duration_us -lt 59000 * [int]$_.server_calls })
        Assert ($short.Count -eq 0) "$($short.Count) of $($rows.Count) rows took less than 60 ms per call"
        "$($rows.Count) rows, all at least 60 ms per call"
    }

    # Last, because these stop the server.
    $down = Start-Client 'ci-down'
    $script:fsRecover = $null
    $script:fsFlush = $null
    try {
        Invoke-Check 'Unsaved changes are open when the server stops' {
            Assert (Test-Path -LiteralPath "$Drive\Docs\Report.docx") 'browse failed before stopping the server'
            $b = [Text.Encoding]::UTF8.GetBytes('unsaved work')
            $script:fsRecover = Open-Stream "$Drive\Docs\recover-me.txt" Create
            $script:fsRecover.Write($b, 0, $b.Length); $script:fsRecover.Flush()
            $script:fsFlush = Open-Stream "$Drive\Docs\flush-me.txt" Create
            $script:fsFlush.Write($b, 0, $b.Length); $script:fsFlush.Flush()
            'two files written but not yet committed'
        }

        Stop-Server

        Invoke-Check 'Unreachable server fails promptly' {
            $sw = [Diagnostics.Stopwatch]::StartNew()
            $failed = $false
            # Call .NET directly: PowerShell's own cmdlets turn any lookup
            # failure into "cannot find path", hiding the real error.
            try { [IO.File]::ReadAllBytes("$Drive\Docs\Budget.xlsx") | Out-Null } catch { $failed = $true; $msg = $_.Exception.InnerException.Message; if (-not $msg) { $msg = $_.Exception.Message } }
            $sw.Stop()
            Assert $failed 'reading succeeded with the server stopped'
            Assert ($sw.Elapsed.TotalSeconds -lt 10) "took $([int]$sw.Elapsed.TotalSeconds)s to fail"
            Assert ($msg -match 'network') "failed promptly, but not with a network error: $msg"
            "failed after $([int]$sw.Elapsed.TotalMilliseconds) ms: $($msg.Trim())"
        }

        Invoke-Check 'A failed Commit during flush is reported' {
            Assert ($null -ne $script:fsFlush) 'no open file to flush'
            $failed = $false
            try { $script:fsFlush.Flush($true) } catch { $failed = $true; $msg = $_.Exception.Message }
            Assert $failed 'flush to disk succeeded with the server stopped'
            "reported: $($msg.Trim())"
        }

        Invoke-Check 'A failed Commit at close is saved to the recovery folder' {
            Assert ($null -ne $script:fsRecover) 'no open file to close'
            $script:fsRecover.Dispose(); $script:fsRecover = $null   # cleanup's Commit fails, then Close's retry
            $recovery = Join-Path $Work 'recovery\ci-down'
            Wait-Until { @(Get-ChildItem -LiteralPath $recovery -Filter '*recover-me*' -ErrorAction SilentlyContinue).Count -gt 0 } 15 'a recovery copy'
            $copy = Get-ChildItem -LiteralPath $recovery -Filter '*recover-me*' | Select-Object -First 1
            Assert ([IO.File]::ReadAllText($copy.FullName) -eq 'unsaved work') 'the recovery copy has the wrong content'
            Assert ((Read-Shared $down.Log) -match 'COMMIT FAILED.*recover-me') 'the client log does not mention it'
            "saved to $($copy.Name)"
        }
    } finally {
        foreach ($s in $script:fsRecover, $script:fsFlush) { if ($s) { try { $s.Dispose() } catch { } } }
        Stop-Client $down
    }
} catch {
    Add-Result 'Run' 'FAIL' $_.Exception.Message
} finally {
    foreach ($c in $script:Clients) {
        if ($c.Proc -and -not $c.Proc.HasExited) { Stop-Process -Id $c.Proc.Id -Force -ErrorAction SilentlyContinue }
    }
    Stop-Server
}

# --- report ----------------------------------------------------------------

$failed = @($Results | Where-Object Status -eq 'FAIL').Count
$Results | Format-Table -AutoSize -Wrap | Out-String -Width 200 | Write-Host

if ($env:GITHUB_STEP_SUMMARY) {
    $md = @('## S3 spike checks', '', '| Result | Check | Detail |', '|---|---|---|')
    foreach ($r in $Results) {
        $icon = @{ PASS = '✅'; FAIL = '❌'; INFO = 'ℹ️' }[$r.Status]
        $md += "| $icon $($r.Status) | $($r.Check) | $(($r.Detail -replace '\|', '\|' -replace "`r?`n", ' ')) |"
    }
    $md -join "`n" | Out-File -FilePath $env:GITHUB_STEP_SUMMARY -Append -Encoding utf8
}

Write-Host "$($Results.Count) checks, $failed failed. Traces and logs are in $Work"
if ($failed -gt 0) { exit 1 }
