# Checks the Windows setup the way a user gets it, on a Windows machine.
#   smoke.ps1 -Step install -Setup <HeardThat-Setup-Windows-x64.exe> -Version 1.2.3
#       silent install, check the files, shortcuts and Settings > Apps entry, then run
#       the installed app headless and ask it how it is
#   smoke.ps1 -Step uninstall
#       silent uninstall, and check that it is all gone
param(
  [Parameter(Mandatory)][ValidateSet('install', 'uninstall')][string]$Step,
  [string]$Setup,
  [string]$Version
)
$ErrorActionPreference = 'Stop'
$dir = Join-Path $env:LOCALAPPDATA 'Programs\Heard That'
$key = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\HeardThat'
$menu = Join-Path ([Environment]::GetFolderPath('Programs')) 'Heard That.lnk'
$desk = Join-Path ([Environment]::GetFolderPath('Desktop')) 'Heard That.lnk'
function Fail($why) { Write-Host "FAIL: $why"; exit 1 }

if ($Step -eq 'install') {
  $p = Start-Process -FilePath $Setup -ArgumentList '/S' -Wait -PassThru
  if ($p.ExitCode -ne 0) { Fail "setup ended with $($p.ExitCode)" }
  foreach ($f in 'Heard That.exe', 'Uninstall.exe', 'LICENSE', 'THIRD-PARTY-LICENSES.txt', 'engine\ffmpeg.exe',
      'engine\onnxruntime.dll', 'engine\sherpa-onnx-c-api.dll', 'engine\silero_vad.onnx') {
    if (-not (Test-Path (Join-Path $dir $f))) { Fail "missing $f" }
  }
  Write-Host "ok: files in $dir"
  $shell = New-Object -ComObject WScript.Shell
  foreach ($l in $menu, $desk) {
    if (-not (Test-Path $l)) { Fail "missing shortcut $l" }
    $t = $shell.CreateShortcut($l).TargetPath
    if ($t -ne (Join-Path $dir 'Heard That.exe')) { Fail "shortcut $l points at $t" }
  }
  Write-Host "ok: Start menu and desktop shortcuts"
  $r = Get-ItemProperty $key
  if ($r.DisplayName -ne 'Heard That') { Fail "DisplayName is $($r.DisplayName)" }
  if ($r.DisplayVersion -ne $Version) { Fail "DisplayVersion is $($r.DisplayVersion), want $Version" }
  if (-not (Test-Path ($r.UninstallString.Trim('"')))) { Fail "UninstallString $($r.UninstallString) is not there" }
  if (-not $r.QuietUninstallString) { Fail 'no QuietUninstallString' }
  Write-Host "ok: Settings > Apps entry, version $($r.DisplayVersion)"

  $data = Join-Path $env:RUNNER_TEMP 'heard-that-smoke'
  if (-not $env:RUNNER_TEMP) { $data = Join-Path $env:TEMP 'heard-that-smoke' }
  Remove-Item -Recurse -Force $data -ErrorAction SilentlyContinue
  New-Item -ItemType Directory $data | Out-Null
  $app = Start-Process -FilePath (Join-Path $dir 'Heard That.exe') -ArgumentList '-serve', '127.0.0.1:0', '-data', $data -PassThru
  $run = Join-Path $data 'running.json'
  for ($i = 0; -not (Test-Path $run); $i++) {
    if ($i -gt 150 -or $app.HasExited) { Fail 'the installed app did not start' }
    Start-Sleep -Milliseconds 200
  }
  Start-Sleep -Milliseconds 300
  $j = Get-Content $run -Raw | ConvertFrom-Json
  $s = Invoke-RestMethod -Uri "http://$($j.host)/api/start" -Headers @{ 'X-Key' = $j.key }
  Stop-Process -Id $app.Id -Force
  if ($s.version -ne $Version) { Fail "the app says version $($s.version)" }
  if ($s.broken) { Fail 'the app cannot find its engine' }
  Write-Host "ok: the installed app started and answered as version $($s.version)"
  exit 0
}

$u = Join-Path $dir 'Uninstall.exe'
Get-Process | Where-Object { $_.Path -like "$dir\*" } | Stop-Process -Force
$p = Start-Process -FilePath $u -ArgumentList '/S' -Wait -PassThru
if ($p.ExitCode -ne 0) { Fail "uninstall ended with $($p.ExitCode)" }
# The uninstaller runs on from a copy of itself, so wait for it.
for ($i = 0; (Test-Path $dir) -or (Test-Path $key); $i++) {
  if ($i -gt 120) { Fail 'the uninstaller left things behind' }
  Start-Sleep -Milliseconds 500
}
if ((Test-Path $menu) -or (Test-Path $desk)) { Fail 'shortcuts left behind' }
Write-Host 'ok: uninstalled, nothing left behind'
