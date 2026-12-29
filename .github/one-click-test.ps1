# Clicks the Install button (through the same request the window sends) on a PC
# without Equalizer APO, then checks with real sound that the EQ is running.
$ErrorActionPreference = 'Stop'
$apo = "$env:ProgramFiles\EqualizerAPO"
$app = "$env:LOCALAPPDATA\Programs\Tonebench"
$data = "$env:APPDATA\Tonebench"

function Check($ok, $what) {
  if ($ok) { "ok: $what"; return }
  '--- log'; Get-Content "$data\tonebench.log" -ErrorAction Ignore
  '--- state'; try { Ask '/api/state' | Select-Object needsSetup, device, apo, error | ConvertTo-Json -Depth 4 } catch { "$_" }
  '--- device'; reg query "HKLM\SOFTWARE\EqualizerAPO" /s
  $id = (Ask '/api/state').device.id
  reg query "HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\MMDevices\Audio\Render\$id\FxProperties"
  reg query "HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Audio"
  '--- engine log'; Get-ChildItem "$env:windir\ServiceProfiles\LocalService\AppData\Local\Temp\*", "$env:windir\Temp\*" -Filter '*EqualizerAPO*' -ErrorAction Ignore | ForEach-Object { $_.FullName; Get-Content $_ -Tail 20 }
  '--- loaded'; $j = Start-Job { Set-Location $using:PWD; python .github/tone.py 1000 }; Start-Sleep 3
  Get-Process audiodg -ErrorAction Ignore | Format-Table Id, StartTime; tasklist /m EqualizerAPO.dll; tasklist /m TonebenchDynamics*; Receive-Job $j -Wait
  '--- config'; Get-Content "$apo\config\config.txt", "$apo\config\Tonebench.txt"; icacls "$apo\config"
  '--- events'; Get-WinEvent -LogName 'Microsoft-Windows-Audio/Operational', 'Microsoft-Windows-CodeIntegrity/Operational' -MaxEvents 25 -ErrorAction Ignore | Format-List TimeCreated, Id, Message | Out-String -Width 220
  throw "FAILED: $what"
}
function Ask($path, $body) {
  $s = (Get-Content "$data\session") -split ' '
  Invoke-RestMethod "http://$($s[1])$path" -Method Post -Headers @{ 'X-Token' = $s[0] } -Body $body -SkipHttpErrorCheck -TimeoutSec 400
}
function Sound($bands, $dyn) {
  $s = (Ask '/api/state').state.sound
  $s.bands = @($bands); $s.autoPreamp = $false; $s.preamp = 0
  $s.dyn.on = $dyn; $s.dyn.thr = -40; $s.dyn.ratio = 4; $s.dyn.makeup = 0
  Ask '/api/sound' (@{ sound = $s; enabled = $true; active = '' } | ConvertTo-Json -Depth 6) | Out-Null
  Start-Sleep 2
}
function Level($hz) { [double](python .github/tone.py $hz | Select-Object -Last 1) }

Check (-not (Test-Path $apo)) 'Equalizer APO is not here yet'
Start-Process "$PWD\dist\Tonebench.exe"
for ($i = 0; $i -lt 60 -and -not (Test-Path "$data\session"); $i++) { Start-Sleep 1 }
Start-Sleep 3
$st = Ask '/api/state'
Check ($st.install -and -not $st.apo.found -and $st.device.id) "offers to install, for $($st.device.name)"
Check (-not (Test-Path $app)) 'nothing installed before the button'

$t = Get-Date
$r = Ask '/api/install' '{"autostart":true,"autoSwitch":false}'
"install took $([int]((Get-Date) - $t).TotalSeconds) s"
Check ($r.appVersion) "the button worked: $r"
Check (Test-Path "$apo\EqualizerAPO.dll") 'Equalizer APO installed'
Check (-not (Get-Process DeviceSelector, EqualizerAPO -ErrorAction Ignore)) 'no other windows left open'
Check ($r.device.attached) 'turned on for the headphones'
"stages used: $((Get-Item "HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\MMDevices\Audio\Render\$($r.device.id)\FxProperties" | ForEach-Object { $k = $_; $k.GetValueNames() | Where-Object { "$($k.GetValue($_))" -match 'EACD2258|EC1CC9CE' } }) -join ' ')"
Check (-not $r.error -and -not $r.state.recheck) "no restart of Windows needed $($r.error)"
$r.devices | ForEach-Object { "device: $($_.name), playing $($_.current), on $($_.attached), virtual $($_.virtual)" }
Get-Content "$apo\Tonebench-setup.log"
Check (-not (Get-ItemProperty 'HKLM:\SOFTWARE\EqualizerAPO').DeviceTestPipeName) 'test switched off again'
Check (-not $r.needsSetup -and $r.apo.link -eq 'ok') 'nothing left to set up'
Check ($r.autostart -and (Test-Path "$app\Tonebench.exe")) 'Tonebench installed, starts with Windows as chosen'
Check (-not (Get-ChildItem $env:ProgramFiles -Filter 'TonebenchSetup-*')) 'download cleaned up'

Sound @() $false
$flat = Level 1000; $bass = Level 100
Check ($flat -gt -60) "sound is playing ($flat dB)"
Sound @(@{ on = $true; type = 'PK'; freq = 1000; gain = -12; q = 1 }) $false
$cut = Level 1000; $bassCut = Level 100
Check ([Math]::Abs(($cut - $flat) + 12) -lt 1) "EQ lowers 1 kHz by 12 dB (measured $([Math]::Round($cut - $flat, 1)))"
Check ([Math]::Abs($bassCut - $bass) -lt 1) "and leaves 100 Hz alone (measured $([Math]::Round($bassCut - $bass, 1)))"
Sound @() $true
$comp = Level 1000
Check ([Math]::Abs(($comp - $flat) + 21) -lt 2) "compressor turns a loud tone down by 21 dB (measured $([Math]::Round($comp - $flat, 1)))"
Ask '/api/preset/apply' '{"name":"Flat"}' | Out-Null; Start-Sleep 2
Check ([Math]::Abs((Level 1000) - $flat) -lt 1) 'and Flat puts it back'

# Devices
$id = $r.device.id
$r = Ask '/api/device/off' (@{ device = $id } | ConvertTo-Json)
Check (-not $r.device.attached -and -not $r.ask) 'a device can be turned off, without being asked about it again'
Sound @(@{ on = $true; type = 'PK'; freq = 1000; gain = -12; q = 1 }) $false
Check ([Math]::Abs((Level 1000) - $flat) -lt 1) 'and its sound is untouched'
$r = Ask '/api/setup' (@{ device = $id } | ConvertTo-Json)
Check ($r.device.attached -and -not $r.state.recheck) 'and on again'
Check ([Math]::Abs((Level 1000) - $flat + 12) -lt 1) 'with the EQ'
$r = Ask '/api/setup' (@{ device = $id; repair = $true } | ConvertTo-Json)
Check ($r.device.attached -and -not $r.state.recheck) 'repair'
Check ([Math]::Abs((Level 1000) - $flat + 12) -lt 1) 'keeps the EQ working'
$e = (Ask '/api/devices' '{}').error; Start-Sleep 6
$w = Get-Process DeviceSelector -ErrorAction Ignore
Check (-not $e -and "$($w.MainWindowTitle)" -match 'Device Selector') "Device Selector opens (window '$($w.MainWindowTitle)') $e"
$w | Stop-Process -Force
Start-Process "$apo\DeviceSelector.exe" -WorkingDirectory $env:TEMP; Start-Sleep 5
"started from another folder, its window is '$((Get-Process DeviceSelector -ErrorAction Ignore).MainWindowTitle)'"
Get-Process DeviceSelector -ErrorAction Ignore | Stop-Process -Force

Start-Process "$app\Tonebench.exe" -ArgumentList '--uninstall', '--yes'
for ($i = 0; $i -lt 90 -and (Get-Process Tonebench -ErrorAction Ignore); $i++) { Start-Sleep 1 }
"uninstall took $i s"
Start-Sleep 8
Check (-not (Test-Path $app)) 'Tonebench removed'
Check (-not (Get-Content "$data\state.json" -Raw | ConvertFrom-Json).ownEngine) 'forgot that Equalizer APO was its own'
Check (-not (Test-Path "$apo\EqualizerAPO.dll") -or (Get-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager').PendingFileRenameOperations) 'Equalizer APO removed'
Check (-not (Test-Path 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\EqualizerAPO')) 'Equalizer APO no longer listed'
$left = Get-ChildItem 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\MMDevices\Audio\Render' | ForEach-Object { Get-ItemProperty "$($_.PSPath)\FxProperties" -ErrorAction Ignore } | Out-String
Check ($left -notmatch 'EACD2258|EC1CC9CE') 'headphones back to normal'
$t = Get-Date
do {
  $svc = (Get-Service AudioSrv, AudioEndpointBuilder | ForEach-Object { "$($_.Name) $($_.Status)" }) -join ', '
  $seen = python -c "import sounddevice as s; print(len(s.query_devices()))"
  "after $([int]((Get-Date) - $t).TotalSeconds) s: $svc, $seen sound devices"
  if ([int]$seen -gt 0) { break }
  Start-Sleep 3
} while (((Get-Date) - $t).TotalSeconds -lt 60)
if ([int]$seen -eq 0) {
  Get-WinEvent -FilterHashtable @{ LogName = 'System', 'Application'; StartTime = (Get-Date).AddMinutes(-3) } -ErrorAction Ignore | Select-Object -First 25 | Format-List TimeCreated, ProviderName, Message | Out-String -Width 200
}
Check ([Math]::Abs((Level 1000) - $flat) -lt 1) 'sound still plays'
