# Installs, updates and uninstalls the real exe next to a pretend Equalizer APO.
$ErrorActionPreference = 'Stop'
$apo = "$env:ProgramFiles\EqualizerAPO"
$app = "$env:LOCALAPPDATA\Programs\Tonebench"
$data = "$env:APPDATA\Tonebench"
$key = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\Tonebench'
$sid = [System.Security.Principal.WindowsIdentity]::GetCurrent().User.Value
$theirs = 'Preamp: -2 dB'

function Check($ok, $what) { if ($ok) { "ok: $what" } else { Get-Content "$data\tonebench.log" -ErrorAction Ignore; throw "FAILED: $what" } }
# Starts the app and waits until a new copy is answering.
function Run($exe, $list) {
  $old = Get-Content "$data\session" -ErrorAction Ignore
  Start-Process $exe -ArgumentList $list
  for ($i = 0; $i -lt 60; $i++) {
    Start-Sleep 1
    $new = Get-Content "$data\session" -ErrorAction Ignore
    if ($new -and $new -ne $old) { try { Ask '/api/state' | Out-Null; break } catch {} }
  }
  Start-Sleep 2
}
function Ask($path, $body) {
  $s = (Get-Content "$data\session") -split ' '
  Invoke-RestMethod "http://$($s[1])$path" -Method Post -Headers @{ 'X-Token' = $s[0] } -Body $body
}

New-Item "$apo\config" -ItemType Directory -Force | Out-Null
Set-Content "$apo\config\config.txt" $theirs
Set-Content "$apo\DeviceSelector.exe" "" # 1.4 or later has this
New-Item 'HKLM:\SOFTWARE\EqualizerAPO' -Force | Out-Null
Set-ItemProperty 'HKLM:\SOFTWARE\EqualizerAPO' InstallPath $apo

Run "$PWD\dist\Tonebench.exe" '--background', '--yes'
Check (Test-Path "$app\Tonebench.exe") 'installed'
Check (Test-Path $key) 'listed in Windows Settings'
Check (Test-Path "$env:APPDATA\Microsoft\Windows\Start Menu\Programs\Tonebench.lnk") 'Start menu entry'
Check (-not (Ask '/api/state').autostart) 'does not start with Windows by itself'
Check ((Get-Content "$apo\config\config.txt" -Raw).Trim() -eq $theirs) 'existing Equalizer APO settings untouched'

$p = Start-Process "$app\Tonebench.exe" -ArgumentList '--setup', $sid -Wait -PassThru
Check ($p.ExitCode -eq 0 -and (Test-Path "$apo\VSTPlugins\Tonebench\*.dll")) 'setup'
Ask '/api/link' '{"keep":true}' | Out-Null
$c = Get-Content "$apo\config\config.txt" -Raw
Check ($c.Contains($theirs) -and $c.Contains('Include: Tonebench.txt')) 'runs after the existing settings'

Start-Process "$app\Tonebench.exe" -ArgumentList '--background'; Start-Sleep 8
Check (@(Get-Process Tonebench).Count -eq 1) 'only one at a time'
Run "$PWD\dist\Tonebench.exe" '--background', '--yes'
Check (@(Get-Process Tonebench).Count -eq 1 -and (Ask '/api/state').apo.link -eq 'ok') 'updates a running copy'

Start-Process "$app\Tonebench.exe" -ArgumentList '--uninstall', '--yes' -Wait
Start-Sleep 8
Check (-not (Test-Path $app)) 'app removed'
Check (-not (Test-Path $key)) 'no longer listed'
Check (-not (Get-Process Tonebench -ErrorAction Ignore)) 'not running'
Check ((Get-Content "$apo\config\config.txt" -Raw).Trim() -eq $theirs) 'Equalizer APO settings restored'
Check (-not (Test-Path "$apo\VSTPlugins\Tonebench")) 'compressor removed'
Check (-not ((icacls "$apo\config") -match [regex]::Escape("$env:USERNAME") -match '\(M\)')) 'write access removed'

# The update button, with the real releases: an old version finds the newest one,
# downloads it, checks it and becomes it.
Start-Process "$PWD\old\Tonebench.exe" -ArgumentList '--yes', '--background'
for ($i = 0; $i -lt 60; $i++) { Start-Sleep 1; try { $r = Ask '/api/state'; if ($r.appVersion -eq '2.0.0-beta.1') { break } } catch {} }
$r = Ask '/api/update/check'
"offers $($r.update.version) to $($r.appVersion)"
Check ($r.update.version -and $r.update.notes) 'finds an update'
$want = $r.update.version
Ask '/api/update/install' | Out-Null
for ($i = 0; $i -lt 90; $i++) { Start-Sleep 1; try { $r = Ask '/api/state'; if ($r.appVersion -eq $want) { break } } catch {} }
Check ($r.appVersion -eq $want) "is now $($r.appVersion)"
Start-Process "$app\Tonebench.exe" -ArgumentList '--uninstall', '--yes'; Start-Sleep 12
Check (-not (Test-Path $app)) 'and uninstalls'
