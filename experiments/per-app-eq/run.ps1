$ErrorActionPreference = 'Stop'
$data = "$env:APPDATA\Tonebench"
Start-Process "$PWD\dist\Tonebench.exe"
for ($i = 0; $i -lt 60 -and -not (Test-Path "$data\session"); $i++) { Start-Sleep 1 }
Start-Sleep 3
$s = (Get-Content "$data\session") -split ' '
$r = Invoke-RestMethod "http://$($s[1])/api/install" -Method Post -Headers @{ 'X-Token' = $s[0] } -Body '{"autostart":false,"autoSwitch":false}' -TimeoutSec 400
"on for $($r.device.name): $($r.device.attached)"
Get-Content "$env:ProgramFiles\EqualizerAPO\Tonebench-setup.log"
Set-Location experiments/per-app-eq
g++ -O2 -std=c++17 -static -o perapp.exe perapp.cpp -lole32 -lavrt -luuid
if ($LASTEXITCODE) { throw 'compile' }
g++ -std=c++17 -O2 -Wno-unused-function -static -s -o mixer.exe ../../mixer/mixer.cpp -lole32 -lavrt -lversion
if ($LASTEXITCODE) { throw 'compile mixer' }
python -u test.py
if ($LASTEXITCODE) { throw 'test' }
