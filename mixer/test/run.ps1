$ErrorActionPreference = 'Stop'
$data = "$env:APPDATA\Tonebench"
Start-Process "$PWD\dist\Tonebench.exe"
for ($i = 0; $i -lt 60 -and -not (Test-Path "$data\session"); $i++) { Start-Sleep 1 }
Start-Sleep 3
$s = (Get-Content "$data\session") -split ' '
$r = Invoke-RestMethod "http://$($s[1])/api/install" -Method Post -Headers @{ 'X-Token' = $s[0] } -Body '{"autostart":false,"autoSwitch":false}' -TimeoutSec 400
"on for $($r.device.name): $($r.device.attached)"
Get-Content "$env:ProgramFiles\EqualizerAPO\Tonebench-setup.log"
Set-Location mixer/test
g++ -O2 -std=c++17 -static -o player.exe player.cpp -lole32 -lavrt -luuid
if ($LASTEXITCODE) { throw 'compile' }
Copy-Item ../../app/assets/TonebenchMixer.exe mixer.exe
python -u test.py
if ($LASTEXITCODE) { Get-Content "$data\tonebench.log", "$data\tonebench.old.log" -ErrorAction Ignore; throw 'test' }
