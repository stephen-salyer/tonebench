# A PC that already has an old Equalizer APO (1.3.2) and the Tonebench beta that
# couldn't handle it. The new version must update both and really work.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$apo = "$env:ProgramFiles\EqualizerAPO"
$app = "$env:LOCALAPPDATA\Programs\Tonebench"
$data = "$env:APPDATA\Tonebench"
function Ask($path, $body) {
  $s = (Get-Content "$data\session") -split ' '
  Invoke-RestMethod "http://$($s[1])$path" -Method Post -Headers @{ 'X-Token' = $s[0] } -Body $body -SkipHttpErrorCheck -TimeoutSec 400
}
function Check($ok, $what) {
  if ($ok) { "ok: $what"; return }
  Get-Content "$data\tonebench.log", "$apo\Tonebench-setup.log" -ErrorAction Ignore
  try { Ask '/api/state' | Select-Object needsSetup, device, devices, ask, apo, error | ConvertTo-Json -Depth 4 } catch { "$_" }
  throw "FAILED: $what"
}
function Ready($old) {
  for ($i = 0; $i -lt 60; $i++) {
    Start-Sleep 1
    $new = Get-Content "$data\session" -ErrorAction Ignore
    if ($new -and $new -ne $old) { try { Ask '/api/state' | Out-Null; break } catch {} }
  }
  Start-Sleep 2
}
function Level($hz) { [double](python .github/tone.py $hz | Select-Object -Last 1) }

curl.exe -sSL -o old.exe 'https://downloads.sourceforge.net/project/equalizerapo/1.3.2/EqualizerAPO64-1.3.2.exe'
"old installer: $((Get-Item old.exe).Length) bytes"
$p = Start-Process "$PWD\old.exe" -ArgumentList '/S' -PassThru
for ($i = 0; $i -lt 60 -and -not $p.HasExited; $i++) { Start-Sleep 1; Get-Process Configurator -ErrorAction Ignore | Stop-Process -Force }
Check ((Test-Path "$apo\Configurator.exe") -and -not (Test-Path "$apo\DeviceSelector.exe")) 'old Equalizer APO is installed'
Set-Content "$apo\config\config.txt" 'Preamp: -3 dB'

curl.exe -sSL -o beta2.zip 'https://github.com/stephen-salyer/tonebench/releases/download/v2.0.0-beta.2/Tonebench-2.0.0-beta.2.zip'
Expand-Archive beta2.zip beta2
Start-Process "$PWD\beta2\Tonebench.exe"; Ready
$r = Ask '/api/install' '{"autostart":false,"autoSwitch":false}'
"beta.2 said: $($r.error)"
"beta.2 Devices button said: $((Ask '/api/devices' '{}').error)"
Get-Process Configurator, DeviceSelector -ErrorAction Ignore | Stop-Process -Force

$old = Get-Content "$data\session"
Start-Process "$PWD\dist\Tonebench.exe"; Ready $old
$st = Ask '/api/state'
Check ($st.apo.old -and $st.needsSetup) "the new version sees it is old ($($st.appVersion))"
$t = Get-Date
$r = Ask '/api/setup' '{}'
"setup took $([int]((Get-Date) - $t).TotalSeconds) s"
Get-Content "$apo\Tonebench-setup.log" -ErrorAction Ignore
Check ($r.appVersion -and -not $r.needsSetup -and -not $r.apo.old) "updated it: $r"
Check ((Test-Path "$apo\DeviceSelector.exe") -and -not (Test-Path "$apo\Configurator.exe")) 'Equalizer APO is current'
Check (-not $r.state.recheck -and -not $r.error) 'no restart of Windows asked'
Check ($r.device.attached -and -not $r.state.ownEngine) 'on for the headphones, and still the user''s own Equalizer APO'
Check ((Get-Content "$apo\config\config.txt" -Raw) -match 'Preamp: -3 dB') 'their settings are kept'
Ask '/api/link' '{"keep":false}' | Out-Null
Ask '/api/preset/apply' '{"name":"Flat"}' | Out-Null; Start-Sleep 2
$flat = Level 1000
$s = (Ask '/api/state').state.sound
$s.bands = @(@{ on = $true; type = 'PK'; freq = 1000; gain = -12; q = 1 }); $s.autoPreamp = $false; $s.preamp = 0; $s.dyn.on = $false
Ask '/api/sound' (@{ sound = $s; enabled = $true; active = '' } | ConvertTo-Json -Depth 6) | Out-Null; Start-Sleep 2
$cut = Level 1000
Check ($flat -gt -60 -and [Math]::Abs(($cut - $flat) + 12) -lt 1) "EQ lowers 1 kHz by 12 dB (measured $([Math]::Round($cut - $flat, 1)))"
