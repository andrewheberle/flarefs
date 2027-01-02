# Runs the harness with one attribute on a GitHub runner, and prints what
# Defender and the copying tools do with it, as Markdown.
#
#   .\ci-windows.ps1 -Exe s9.exe -Attr none -Out results
#
# It changes Defender's settings and puts the EICAR test file on C:, so
# don't run it on a PC.
param(
    [Parameter(Mandatory)][string]$Exe,
    [Parameter(Mandatory)][ValidateSet('none', 'recall', 'offline')][string]$Attr,
    [Parameter(Mandatory)][string]$Out
)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $false
New-Item -ItemType Directory -Force $Out | Out-Null
$log = Join-Path $Out "windows-$Attr.log"
$unc = '\\flarefs\s9'
$mp = Get-ChildItem "$env:ProgramData\Microsoft\Windows Defender\Platform\*\MpCmdRun.exe" -ErrorAction SilentlyContinue | Sort-Object FullName | Select-Object -Last 1
$mpcmd = if ($mp) { $mp.FullName } else { "$env:ProgramFiles\Windows Defender\MpCmdRun.exe" }

# Whatever a section started has to finish in it.
function Mark([string]$name, [int]$settle = 4) {
    Start-Sleep $settle
    Test-Path "X:\s9-mark-$name" | Out-Null
}
function Try-It([string]$what, [scriptblock]$do) {
    try { & $do } catch { "- $what failed: $($_.Exception.Message)" }
}

"## Windows, attribute ``$Attr``"
''
$os = Get-CimInstance Win32_OperatingSystem
"$($os.Caption) $($os.Version), $env:PROCESSOR_ARCHITECTURE"
''
'### Defender as the runner has it'
''
$p = Get-MpPreference
$s = Get-MpComputerStatus
"- Real-time protection: $($s.RealTimeProtectionEnabled); mode $($s.AMRunningMode); platform $($s.AMProductVersion)"
"- DisableScanningNetworkFiles: $($p.DisableScanningNetworkFiles); DisableScanningMappedNetworkDrivesForFullScan: $($p.DisableScanningMappedNetworkDrivesForFullScan)"
"- Exclusions: $($p.ExclusionPath -join ', ')"
''

$mount = Start-Process $Exe -PassThru -NoNewWindow -RedirectStandardOutput (Join-Path $Out "mount-$Attr.txt") -ArgumentList 'mount', '--at', 'X:', '--attr', $Attr, '--log', "`"$log`""
for ($i = 0; $i -lt 50 -and -not (Test-Path X:\Probe); $i++) { Start-Sleep -Milliseconds 300 }
if (-not (Test-Path X:\Probe)) { throw 'the mount did not start' }

'### Where the attribute shows'
''
Mark 'attributes'
$c = Join-Path $env:RUNNER_TEMP "s9-$Attr"
New-Item -ItemType Directory -Force $c | Out-Null
'| File | By name | Of an open file | In its folder''s listing |'
'|---|---|---|---|'
"| on the mount, by X: | $(& $Exe probe attrs X:\Probe\probe-01.txt) |"
"| on the mount, by $unc | $(& $Exe probe attrs $unc\Probe\probe-01.txt) |"
& $Exe probe copy X:\Probe\probe-01.txt "$c\probe-01.txt"
"| on a local drive, by CopyFileEx | $(& $Exe probe attrs "$c\probe-01.txt") |"
robocopy X:\Probe $c probe-02.txt /r:0 /w:0 | Out-Null
"| on a local drive, by robocopy | $(& $Exe probe attrs "$c\probe-02.txt") |"
Copy-Item X:\Probe\probe-03.txt $c
"| on a local drive, by Copy-Item | $(& $Exe probe attrs "$c\probe-03.txt") |"
cmd /c copy X:\Probe\probe-04.txt $c | Out-Null
"| on a local drive, by cmd's copy | $(& $Exe probe attrs "$c\probe-04.txt") |"
& $Exe probe copy "$c\probe-01.txt" X:\back.txt
"| copied back to the mount by CopyFileEx | $(& $Exe probe attrs X:\back.txt) |"
robocopy X:\Probe "$c\xa" *.txt /xa:O /r:0 /w:0 | Out-Null
''
"robocopy /xa:O copied $(@(Get-ChildItem "$c\xa" -ErrorAction SilentlyContinue).Count) of 20 text files."
''

'### Thumbnails'
''
Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
public static class Thumb {
    [ComImport, Guid("bcc18b79-ba16-442f-80c4-8a59c30c463b"), InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]
    interface IShellItemImageFactory { [PreserveSig] int GetImage(long size, int flags, out IntPtr bitmap); }
    [DllImport("shell32.dll", CharSet = CharSet.Unicode, PreserveSig = true)]
    static extern int SHCreateItemFromParsingName(string path, IntPtr ctx, ref Guid iid, [MarshalAs(UnmanagedType.Interface)] out IShellItemImageFactory item);
    // SIIGBF_THUMBNAILONLY: fails rather than give the type's icon.
    public static string Get(string path) {
        var iid = typeof(IShellItemImageFactory).GUID;
        IShellItemImageFactory item;
        int hr = SHCreateItemFromParsingName(path, IntPtr.Zero, ref iid, out item);
        if (hr != 0) return "no item, 0x" + hr.ToString("x8");
        IntPtr bitmap;
        hr = item.GetImage(256L | (256L << 32), 8, out bitmap);
        return hr == 0 ? "a thumbnail" : "none, 0x" + hr.ToString("x8");
    }
}
'@
Mark 'thumbnails'
Copy-Item X:\Pictures\photo-02.jpg $c
"- control, a copy on a local drive: $([Thumb]::Get("$c\photo-02.jpg"))"
"- on the mount: $([Thumb]::Get('X:\Pictures\photo-01.jpg'))"
''

# The EICAR test file, in two parts so that this script isn't taken for it.
$eicar = 'X5O!P%@AP[4\PZX54(P^)7CC)7}$' + 'EICAR-STANDARD-ANTIVIRUS-TEST-FILE!$H+H*'
function Test-Eicar([string]$dir) {
    $f = Join-Path $dir 's9-eicar.com'
    try {
        [IO.File]::WriteAllText($f, $eicar)
        Start-Sleep 3
        [IO.File]::ReadAllText($f) | Out-Null
        'not stopped'
    } catch { "stopped ($($_.Exception.GetBaseException().Message.Trim()))" }
}

'### Real-time protection'
''
foreach ($on in $false, $true) {
    $name = if ($on) { 'rtp-on' } else { 'rtp-off' }
    Try-It "turning real-time protection to $on" { Set-MpPreference -DisableRealtimeMonitoring (-not $on) -ErrorAction Stop }
    if ($on) {
        foreach ($e in @($p.ExclusionPath)) { if ($e) { Try-It "removing the exclusion of $e" { Remove-MpPreference -ExclusionPath $e -ErrorAction Stop } } }
    }
    for ($i = 0; $i -lt 30 -and (Get-MpComputerStatus).RealTimeProtectionEnabled -ne $on; $i++) { Start-Sleep 2 }
    "- asked for $on, and it is $((Get-MpComputerStatus).RealTimeProtectionEnabled)"
    $n = if ($on) { 5 } else { 9 }
    $f = 0..3 | ForEach-Object { '{0:00}' -f ($n + $_) }
    Mark "$name-open-drive"
    & $Exe probe open "X:\Probe\probe-$($f[0]).exe" "X:\Probe\probe-$($f[0]).txt" | Out-Null
    Mark "$name-open-unc"
    & $Exe probe open "$unc\Probe\probe-$($f[1]).exe" "$unc\Probe\probe-$($f[1]).txt" | Out-Null
    Mark "$name-copy"
    & $Exe probe copy "X:\Probe\probe-$($f[2]).exe" "$c\copy-$($f[2]).exe"
    & $Exe probe copy "X:\Probe\probe-$($f[2]).txt" "$c\copy-$($f[2]).txt"
    Mark "$name-run"
    & "X:\Probe\probe-$($f[3]).exe" report nothing 2>&1 | Out-Null
    Mark "$name-eicar"
    "  - EICAR on a local drive $(Test-Eicar $c)"
    "  - EICAR on X: $(Test-Eicar 'X:\')"
    "  - EICAR on ${unc}: $(Test-Eicar "$unc\Probe")"
}
Remove-Item X:\s9-eicar.com, "$unc\Probe\s9-eicar.com" -ErrorAction SilentlyContinue
''

'### Scans'
''
function Scan([string]$name, [string[]]$with) {
    Mark $name
    $t = [Diagnostics.Stopwatch]::StartNew()
    $o = & $mpcmd -Scan @with -DisableRemediation 2>&1 | Out-String
    "- ${name}: exit code $LASTEXITCODE after $([int]$t.Elapsed.TotalSeconds) s. $(($o.Trim() -split "`r?`n" | Where-Object { $_ }) -join ' / ')"
}
Scan 'custom-scan-drive' '-ScanType', '3', '-File', 'X:\'
Scan 'custom-scan-unc' '-ScanType', '3', '-File', $unc
# With the local drives left out, a full scan ends in minutes here.
Add-MpPreference -ExclusionPath 'C:\', 'D:\'
Set-MpPreference -DisableScanningMappedNetworkDrivesForFullScan $true
Scan 'full-scan-mapped-off' '-ScanType', '2'
Set-MpPreference -DisableScanningMappedNetworkDrivesForFullScan $false
Scan 'full-scan-mapped-on' '-ScanType', '2'
if ($Attr -eq 'none') {
    $demand = "$unc\:{ScanTrigger:OnDemand}"
    Add-MpPreference -ExclusionPath $demand
    Scan 'custom-scan-drive-excluded-on-demand' '-ScanType', '3', '-File', 'X:\'
    Scan 'custom-scan-unc-excluded-on-demand' '-ScanType', '3', '-File', $unc
    Mark 'open-excluded-on-demand'
    & $Exe probe open "$unc\Probe\probe-15.exe" "X:\Probe\probe-16.exe" | Out-Null
    Mark 'settle'
    Remove-MpPreference -ExclusionPath $demand
    Add-MpPreference -ExclusionPath $unc
    Scan 'custom-scan-drive-excluded' '-ScanType', '3', '-File', 'X:\'
    Scan 'custom-scan-unc-excluded' '-ScanType', '3', '-File', $unc
    Mark 'settle-2'
    Remove-MpPreference -ExclusionPath $unc
}
''

'### Left alone'
''
"- Windows Search: $((Get-Service WSearch -ErrorAction SilentlyContinue).Status)"
Mark 'left-alone'
Start-Sleep 60
''

'### What was read'
''
Mark 'stop'
if (-not $mount.WaitForExit(20000)) { throw 'the mount did not stop' }
& $Exe report $log
