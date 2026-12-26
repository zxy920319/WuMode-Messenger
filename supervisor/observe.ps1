# Optional operator-side sampler. Writes only status and UTC time, never credentials.
param(
    [Parameter(Mandatory)][string]$Pi4,
    [Parameter(Mandatory)][string]$Pi5,
    [Parameter(Mandatory)][string]$Directory,
    [Parameter(Mandatory)][string]$Messenger,
    [Parameter(Mandatory)][string]$Broker,
    [int]$Samples = 1
)
$ErrorActionPreference = 'Stop'
if ($Directory -notmatch '^/(?!.*\.\.)[a-zA-Z0-9_./-]+$' -or
    $Pi4 -notmatch '^[a-zA-Z0-9_][a-zA-Z0-9_.@-]*$' -or
    $Pi5 -notmatch '^[a-zA-Z0-9_][a-zA-Z0-9_.@-]*$') { throw 'Check SSH targets and absolute directory' }
$options = @('-o','BatchMode=yes','-o','StrictHostKeyChecking=yes','-o','ConnectTimeout=6','-o','ServerAliveInterval=8','-o','ServerAliveCountMax=2')
for ($i=0; $i -lt $Samples; $i++) {
    $time = [DateTimeOffset]::UtcNow.ToUnixTimeSeconds()
    $states = @{
        deck = [bool](Get-Process -Name WuMode -ErrorAction SilentlyContinue)
        agent = [bool](Get-CimInstance Win32_Process -Filter "Name='pythonw.exe' OR Name='python.exe'" |
            Where-Object { $_.CommandLine -match 'host-integration[\\/]agent\.py' -and $_.CommandLine -match '--node\s+pc' })
    }
    $running = @(ssh @options $Pi5 "docker ps --filter status=running --format '{{.Names}}'")
    if ($LASTEXITCODE -eq 0) {
        $states.messenger = $running -contains $Messenger
        $states.broker = $running -contains $Broker
    } else { Write-Warning 'Pi 5 observation unavailable' }
    $receiver = @"
import sys,json,os,tempfile
data=json.load(sys.stdin)
for key in ('agent','deck','messenger','broker'):
    if key not in data: continue
    with tempfile.NamedTemporaryFile(mode='w',dir='.',delete=False) as f:
        json.dump(dict(at=data['at'],state='ok' if data[key] else 'fail'),f)
    os.replace(f.name,key+'.json')
"@
    $states.at=$time
    $states | ConvertTo-Json -Compress | ssh @options $Pi4 "cd $Directory && python3 -c `"$receiver`""
    if ($LASTEXITCODE -ne 0) { Write-Warning 'Unable to send observations' }
    if ($i+1 -lt $Samples) { Start-Sleep -Seconds 30 }
}
