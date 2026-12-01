# Offline tests for install.ps1 on Windows: a staged release folder with a
# real mewla.exe, a checked SHA-256, the zip layout guard, PATH and the swap
# over a running mewla.exe. Usage: install_ps1_test.ps1 -Binary <mewla.exe>
param([Parameter(Mandatory = $true)][string]$Binary)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version 2.0
$repo = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$installer = Join-Path $repo 'install.ps1'
$root = Join-Path ([IO.Path]::GetTempPath()) ('mewla-ps1-test-' + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $root | Out-Null
Add-Type -AssemblyName System.IO.Compression
Add-Type -AssemblyName System.IO.Compression.FileSystem
$failures = 0
$savedPath = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment').GetValue('Path', '', 'DoNotExpandEnvironmentNames')

function Stage([string]$Name, [hashtable]$Entries, [string]$Sums) {
  $dir = Join-Path $root $Name
  New-Item -ItemType Directory -Path $dir | Out-Null
  $zipPath = Join-Path $dir 'mewla-windows-amd64.zip'
  $zip = [IO.Compression.ZipFile]::Open($zipPath, 'Create')
  foreach ($entry in $Entries.GetEnumerator()) {
    if ($entry.Value -is [string] -and (Test-Path -LiteralPath $entry.Value)) {
      [void][IO.Compression.ZipFileExtensions]::CreateEntryFromFile($zip, $entry.Value, $entry.Key)
    } else {
      $writer = New-Object IO.StreamWriter($zip.CreateEntry($entry.Key).Open())
      $writer.Write([string]$entry.Value); $writer.Close()
    }
  }
  $zip.Dispose()
  if ([string]::IsNullOrEmpty($Sums)) {
    $hash = (Get-FileHash -Algorithm SHA256 -LiteralPath $zipPath).Hash.ToLowerInvariant()
    $Sums = "$hash  mewla-windows-amd64.zip`n0000000000000000000000000000000000000000000000000000000000000000  mewla-linux-amd64.tar.gz`n"
  }
  [IO.File]::WriteAllText((Join-Path $dir 'SHA256SUMS'), $Sums)
  return $dir
}

# Runs install.ps1 the way `irm | iex` does, in a fresh powershell.exe.
function Install([hashtable]$Env) {
  $vars = @{ MEWLA_INSTALL_FROM = ''; MEWLA_INSTALL_DIR = ''; MEWLA_NO_START = '1'; MEWLA_NO_PATH_UPDATE = '1'; MEWLA_DRY_RUN = ''; MEWLA_VERSION = ''; MEWLA_NO_TELEMETRY = ''; MEWLA_STATE_ROOT = '' }
  foreach ($k in $Env.Keys) { $vars[$k] = $Env[$k] }
  foreach ($k in $vars.Keys) { [Environment]::SetEnvironmentVariable($k, $vars[$k], 'Process') }
  $previous = $ErrorActionPreference
  $ErrorActionPreference = 'Continue'
  $output = & powershell.exe -NoProfile -ExecutionPolicy Bypass -Command "Get-Content -Raw '$installer' | Invoke-Expression" 2>&1 | Out-String
  $code = $LASTEXITCODE
  $ErrorActionPreference = $previous
  return @{ Code = $code; Output = $output }
}

function Check([string]$Name, [bool]$Ok, [string]$Detail) {
  if ($Ok) { Write-Host "ok   $Name" } else { Write-Host "FAIL $Name`n$Detail"; $script:failures++ }
}

# A program that holds a file the way an antivirus scan does (open, no
# delete sharing, so it cannot be renamed): `hold <path> <seconds>` writes
# <path>.held once it holds it. As a release's mewla.exe, its --help leaves
# such a hold on itself, so the install's last rename cannot happen.
$holderSource = @'
using System; using System.Diagnostics; using System.IO; using System.Threading;
public static class Holder {
  public static int Main(string[] args) {
    if (args.Length == 3 && args[0] == "hold") {
      using (var f = new FileStream(args[1], FileMode.Open, FileAccess.Read, FileShare.Read)) {
        File.WriteAllText(args[1] + ".held", "");
        Thread.Sleep(int.Parse(args[2]) * 1000);
      }
      return 0;
    }
    if (args.Length == 1 && args[0] == "--help") {
      string self = Process.GetCurrentProcess().MainModule.FileName;
      var start = new ProcessStartInfo(self, "hold \"" + self + "\" 120");
      start.UseShellExecute = true; start.WindowStyle = ProcessWindowStyle.Hidden;
      Process.Start(start);
      for (int i = 0; i < 200 && !File.Exists(self + ".held"); i++) Thread.Sleep(50);
    }
    return 0;
  }
}
'@
$holder = Join-Path $root 'holder.exe'
Add-Type -TypeDefinition $holderSource -OutputAssembly $holder -OutputType ConsoleApplication
function Hold([string]$Path, [int]$Seconds) {
  Remove-Item -LiteralPath "$Path.held" -ErrorAction SilentlyContinue
  $p = Start-Process -FilePath $holder -ArgumentList 'hold', "`"$Path`"", $Seconds -PassThru -WindowStyle Hidden
  for ($i = 0; $i -lt 200 -and -not (Test-Path -LiteralPath "$Path.held"); $i++) { Start-Sleep -Milliseconds 50 }
  return $p
}
function Same([string]$A, [string]$B) { (Test-Path -LiteralPath $A) -and (Get-FileHash -LiteralPath $A).Hash -eq (Get-FileHash -LiteralPath $B).Hash }
function Runs([string]$Exe) {
  if (-not (Test-Path -LiteralPath $Exe)) { return $false }
  $null = & $Exe version 2>&1
  return $LASTEXITCODE -eq 0
}
function Asides([string]$Dir) { @(Get-ChildItem -LiteralPath $Dir -Filter 'mewla.exe.old-*').Count }

try {
  $good = @{ 'LICENSE' = 'l'; 'NOTICE' = 'n'; 'TRADEMARKS.md' = 't'; 'mewla.exe' = $Binary }
  $dir = Stage 'good' $good $null
  $installDir = Join-Path $root 'Programs\Mewla'

  $r = Install @{ MEWLA_INSTALL_FROM = $dir; MEWLA_INSTALL_DIR = $installDir; MEWLA_DRY_RUN = '1' }
  Check 'dry run changes nothing' ($r.Code -eq 0 -and $r.Output -match 'No files were changed' -and -not (Test-Path $installDir)) $r.Output

  $r = Install @{ MEWLA_INSTALL_FROM = $dir; MEWLA_INSTALL_DIR = $installDir; MEWLA_NO_PATH_UPDATE = '0' }
  $exe = Join-Path $installDir 'mewla.exe'
  Check 'installs from a staged release' ($r.Code -eq 0 -and (Test-Path $exe) -and $r.Output -match 'Installed Mewla') $r.Output
  Check 'says it sends anonymous usage counts and how to turn them off' ($r.Output -match 'anonymous usage counts \(never your content\)\. Turn them off: mewla telemetry off') $r.Output
  $userPath = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment').GetValue('Path', '', 'DoNotExpandEnvironmentNames')
  Check 'adds the folder to the user PATH once' (@(@($userPath -split ';') | Where-Object { $_ -ieq $installDir }).Count -eq 1) $userPath
  $version = & $exe version 2>&1 | Out-String
  Check 'the installed mewla.exe runs' ($LASTEXITCODE -eq 0) $version
  Check 'no staging files are left' (@(Get-ChildItem $installDir -Force | Where-Object { $_.Name -like '.mewla-install-*' }).Count -eq 0) ''

  # MEWLA_NO_TELEMETRY=1 turns counts off with the installed binary before Mewla starts
  # (in a state root of its own, so a run on a person's computer leaves theirs alone).
  $stateRoot = Join-Path $root 'state-root'
  $r = Install @{ MEWLA_INSTALL_FROM = $dir; MEWLA_INSTALL_DIR = $installDir; MEWLA_NO_TELEMETRY = '1'; MEWLA_STATE_ROOT = $stateRoot }
  [Environment]::SetEnvironmentVariable('MEWLA_STATE_ROOT', $stateRoot, 'Process')
  $status = & $exe telemetry status 2>&1 | Out-String
  [Environment]::SetEnvironmentVariable('MEWLA_STATE_ROOT', $null, 'Process')
  Check 'MEWLA_NO_TELEMETRY=1 turns usage counts off' ($r.Code -eq 0 -and $r.Output -match 'Anonymous usage counts are off' -and $status -match 'Usage counts are off\. Turn on') "$($r.Output)`n$status"

  # A second install over a running mewla.exe moves it aside instead of
  # failing: a long-running program stands in for the running daemon.
  $runDir = Join-Path $root 'running'
  New-Item -ItemType Directory -Path $runDir | Out-Null
  Copy-Item (Join-Path $env:SystemRoot 'System32\PING.EXE') (Join-Path $runDir 'mewla.exe')
  $hold = Start-Process -FilePath (Join-Path $runDir 'mewla.exe') -ArgumentList '-n', '60', '127.0.0.1' -PassThru -WindowStyle Hidden
  Start-Sleep -Milliseconds 500
  $r = Install @{ MEWLA_INSTALL_FROM = $dir; MEWLA_INSTALL_DIR = $runDir }
  $swapped = (Get-FileHash (Join-Path $runDir 'mewla.exe')).Hash -eq (Get-FileHash $Binary).Hash
  $aside = @(Get-ChildItem $runDir -Filter 'mewla.exe.old-*').Count
  Check 'installs over a running mewla.exe by moving it aside' ($r.Code -eq 0 -and $swapped -and $aside -eq 1 -and -not $hold.HasExited) "$($r.Output) swapped=$swapped aside=$aside"
  Stop-Process -Id $hold.Id -Force -ErrorAction SilentlyContinue

  $r = Install @{ MEWLA_INSTALL_FROM = $dir; MEWLA_INSTALL_DIR = $installDir; MEWLA_NO_PATH_UPDATE = '0' }
  Check 'reinstall succeeds' ($r.Code -eq 0) $r.Output
  $userPath = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment').GetValue('Path', '', 'DoNotExpandEnvironmentNames')
  Check 'PATH entry is not duplicated' (@(@($userPath -split ';') | Where-Object { $_ -ieq $installDir }).Count -eq 1) $userPath

  # A newer release: the same program with bytes appended, so which one is in
  # place shows in its hash.
  $newer = Join-Path $root 'newer.exe'
  Copy-Item $Binary $newer
  [IO.File]::AppendAllText($newer, 'newer build')
  $next = Stage 'next' @{ 'LICENSE' = 'l'; 'NOTICE' = 'n'; 'TRADEMARKS.md' = 't'; 'mewla.exe' = $newer } $null

  # Over a mewla.exe that just ran (the person ran it a moment ago).
  $null = & $exe version 2>&1
  $r = Install @{ MEWLA_INSTALL_FROM = $next; MEWLA_INSTALL_DIR = $installDir }
  Check 'reinstalls over a mewla.exe that just ran' ($r.Code -eq 0 -and (Same $exe $newer) -and (Runs $exe)) $r.Output

  # While Mewla itself runs from the installed mewla.exe (an install folder and
  # a state root of its own).
  $daemonDir = Join-Path $root 'daemon'
  $r = Install @{ MEWLA_INSTALL_FROM = $dir; MEWLA_INSTALL_DIR = $daemonDir }
  $daemonExe = Join-Path $daemonDir 'mewla.exe'
  $daemonRoot = Join-Path $root 'daemon-root'
  [Environment]::SetEnvironmentVariable('MEWLA_STATE_ROOT', $daemonRoot, 'Process')
  [Environment]::SetEnvironmentVariable('MEWLA_NO_AUTOUPDATE', '1', 'Process')
  $daemon = Start-Process -FilePath $daemonExe -ArgumentList 'serve', '-state-dir', "`"$daemonRoot\state`"", '-addr', '127.0.0.1:19876', '-loopback-only' -PassThru -WindowStyle Hidden
  [Environment]::SetEnvironmentVariable('MEWLA_STATE_ROOT', $null, 'Process')
  [Environment]::SetEnvironmentVariable('MEWLA_NO_AUTOUPDATE', $null, 'Process')
  $up = $false
  for ($i = 0; $i -lt 120 -and -not $up -and -not $daemon.HasExited; $i++) {
    try { Invoke-RestMethod -Uri 'http://127.0.0.1:19876/health' -TimeoutSec 2 | Out-Null; $up = $true } catch { Start-Sleep -Milliseconds 500 }
  }
  $r = Install @{ MEWLA_INSTALL_FROM = $next; MEWLA_INSTALL_DIR = $daemonDir }
  Check 'reinstalls while Mewla runs from mewla.exe' ($up -and $r.Code -eq 0 -and (Same $daemonExe $newer) -and (Runs $daemonExe) -and -not $daemon.HasExited -and (Asides $daemonDir) -eq 1) "$($r.Output) up=$up exited=$($daemon.HasExited) asides=$(Asides $daemonDir)"
  # Mewla and what it started (its session host runs from the same file).
  Get-Process -Name mewla -ErrorAction SilentlyContinue | Where-Object { $_.Path -and $_.Path -like (Join-Path $daemonDir 'mewla.exe*') } | Stop-Process -Force -ErrorAction SilentlyContinue

  # An antivirus scanning the installed mewla.exe for a few seconds.
  $scan = Hold $exe 3
  $r = Install @{ MEWLA_INSTALL_FROM = $dir; MEWLA_INSTALL_DIR = $installDir }
  Check 'waits out a scan holding the installed mewla.exe' ($r.Code -eq 0 -and (Same $exe $Binary)) $r.Output
  Stop-Process -Id $scan.Id -Force -ErrorAction SilentlyContinue
  Wait-Process -Id $scan.Id -Timeout 15 -ErrorAction SilentlyContinue
  # A file deleted while held disappears when the hold ends.
  if (-not (Test-Path -LiteralPath $exe)) { Check 'a reinstall never leaves no mewla.exe' $false "$exe is gone"; Copy-Item $Binary $exe }

  # Failure half way: the installed mewla.exe is already aside when the new one
  # cannot take its name. The old one goes back, exactly as it was, and runs.
  $before = (Get-FileHash -LiteralPath $exe).Hash
  $asidesBefore = Asides $installDir
  $stuck = Stage 'stuck' @{ 'LICENSE' = 'l'; 'NOTICE' = 'n'; 'TRADEMARKS.md' = 't'; 'mewla.exe' = $holder } $null
  $r = Install @{ MEWLA_INSTALL_FROM = $stuck; MEWLA_INSTALL_DIR = $installDir }
  $after = if (Test-Path -LiteralPath $exe) { (Get-FileHash -LiteralPath $exe).Hash } else { "gone" }
  Check 'a failure half way leaves the installed mewla.exe as it was' ($r.Code -ne 0 -and $r.Output -match 'the installed Mewla is unchanged' -and $after -eq $before -and (Runs $exe) -and (Asides $installDir) -eq $asidesBefore) "$($r.Output) before=$before after=$after asides=$asidesBefore->$(Asides $installDir)"
  Get-Process -Name holder, '.mewla-install-*' -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue

  $bad = Stage 'badsum' $good ("0" * 64 + "  mewla-windows-amd64.zip`n")
  $r = Install @{ MEWLA_INSTALL_FROM = $bad; MEWLA_INSTALL_DIR = (Join-Path $root 'bad1') }
  Check 'refuses a SHA-256 mismatch' ($r.Code -ne 0 -and $r.Output -match 'SHA-256 mismatch' -and -not (Test-Path (Join-Path $root 'bad1\mewla.exe'))) $r.Output

  $dup = Stage 'dupsum' $good $null
  $line = (Get-Content (Join-Path $dup 'SHA256SUMS'))[0]
  [IO.File]::WriteAllText((Join-Path $dup 'SHA256SUMS'), "$line`n$line`n")
  $r = Install @{ MEWLA_INSTALL_FROM = $dup; MEWLA_INSTALL_DIR = (Join-Path $root 'bad2') }
  Check 'refuses two SHA-256 entries for the archive' ($r.Code -ne 0 -and $r.Output -match 'exactly one') $r.Output

  $extra = $good.Clone(); $extra['evil.dll'] = 'x'
  $r = Install @{ MEWLA_INSTALL_FROM = (Stage 'extra' $extra $null); MEWLA_INSTALL_DIR = (Join-Path $root 'bad3') }
  Check 'refuses an extra archive entry' ($r.Code -ne 0 -and $r.Output -match 'unexpected archive layout' -and -not (Test-Path (Join-Path $root 'bad3\evil.dll'))) $r.Output

  $nested = @{ 'LICENSE' = 'l'; 'NOTICE' = 'n'; 'TRADEMARKS.md' = 't'; 'bin/mewla.exe' = $Binary }
  $r = Install @{ MEWLA_INSTALL_FROM = (Stage 'nested' $nested $null); MEWLA_INSTALL_DIR = (Join-Path $root 'bad4') }
  Check 'refuses a nested mewla.exe' ($r.Code -ne 0 -and $r.Output -match 'unexpected archive layout') $r.Output

  $broken = @{ 'LICENSE' = 'l'; 'NOTICE' = 'n'; 'TRADEMARKS.md' = 't'; 'mewla.exe' = 'not a program' }
  $keepDir = Join-Path $root 'keep'
  New-Item -ItemType Directory -Path $keepDir | Out-Null
  Copy-Item $Binary (Join-Path $keepDir 'mewla.exe')
  $r = Install @{ MEWLA_INSTALL_FROM = (Stage 'broken' $broken $null); MEWLA_INSTALL_DIR = $keepDir }
  $kept = (Get-FileHash (Join-Path $keepDir 'mewla.exe')).Hash -eq (Get-FileHash $Binary).Hash
  Check 'a binary that does not run leaves the old install' ($r.Code -ne 0 -and $kept) $r.Output

  $r = Install @{ MEWLA_VERSION = 'v1.02.3'; MEWLA_INSTALL_DIR = (Join-Path $root 'bad5') }
  Check 'refuses a malformed version' ($r.Code -ne 0 -and $r.Output -match 'invalid version') $r.Output

  $r = Install @{ MEWLA_INSTALL_DIR = $env:SystemRoot; MEWLA_DRY_RUN = '1' }
  Check 'refuses a system folder' ($r.Code -ne 0 -and $r.Output -match 'system folder') $r.Output
} catch {
  Write-Host "FAIL the test itself stopped: $($_.Exception.Message)`n$($_.ScriptStackTrace)"
  $failures++
} finally {
  $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', $true)
  $key.SetValue('Path', $savedPath, [Microsoft.Win32.RegistryValueKind]::ExpandString)
  $key.Close()
  Remove-Item -LiteralPath $root -Recurse -Force -ErrorAction SilentlyContinue
}
if ($failures -gt 0) { Write-Host "$failures install.ps1 test(s) failed"; exit 1 }
Write-Host 'install.ps1 tests passed'
# The last refused install left a non-zero $LASTEXITCODE; this run passed.
exit 0
