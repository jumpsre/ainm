# 3x-ui on the Windows test node (docs/plan/M4b-plan.md section 8), for tun.py.
#
#   powershell -NoProfile -ExecutionPolicy Bypass -File xui.ps1 -Action <action> [-Zip <path>] [-Sha256 <hex>]
#
# Actions:
#   state    prints one JSON line: the installed version, whether the task runs,
#            the addresses the panel listens on, and whether port 9443 is in use
#   ensure   installs the release in -Zip (checked against -Sha256) under
#            C:\ainm\x-ui unless that version is there, binds the panel to
#            127.0.0.1:2053 only, and keeps it running as the scheduled task
#            "ainm-3x-ui" (SYSTEM, at startup, restarted on failure); idempotent
#   tokens   prints a fresh admin token and a fresh node-sync token (the names
#            are this script's own; earlier tokens of those names stop working)
#
# The panel's login password is random and never printed: only the API tokens are used.
param(
    [Parameter(Mandatory = $true)][ValidateSet("state", "ensure", "tokens")][string]$Action,
    [string]$Zip = "",
    [string]$Sha256 = ""
)
$ErrorActionPreference = "Stop"
$Root = "C:\ainm"
$Dir = "C:\ainm\x-ui"
$Exe = "C:\ainm\x-ui\3x-ui.exe"
$Task = "ainm-3x-ui"
$Version = "3.12.0"

function Installed {
    if (-not (Test-Path $Exe)) { return "" }
    Push-Location $Dir
    try { return ((& $Exe -v) | Out-String).Trim().TrimStart("v") } finally { Pop-Location }
}

function Listening([int]$Port) {
    @(Get-NetTCPConnection -State Listen -LocalPort $Port -ErrorAction SilentlyContinue | ForEach-Object { $_.LocalAddress } | Sort-Object -Unique)
}

function State {
    $t = Get-ScheduledTask -TaskName $Task -ErrorAction SilentlyContinue
    [pscustomobject]@{
        version   = (Installed)
        task      = $(if ($t) { [string]$t.State } else { "absent" })
        panel     = @(Listening 2053)
        port9443  = @(Listening 9443)
    } | ConvertTo-Json -Compress
}

function Ensure {
    if ((Installed) -ne $Version) {
        if (-not $Zip -or -not (Test-Path $Zip)) { throw "3x-ui $Version is not installed and no release archive was given" }
        $hash = (Get-FileHash -Algorithm SHA256 $Zip).Hash.ToLower()
        if ($hash -ne $Sha256.ToLower()) { throw "the archive's SHA-256 is $hash, not the pinned $Sha256" }
        $old = Get-ScheduledTask -TaskName $Task -ErrorAction SilentlyContinue
        if ($old) { Stop-ScheduledTask -TaskName $Task; Start-Sleep -Seconds 2 }
        Get-Process -Name "3x-ui", "xray-windows-amd64" -ErrorAction SilentlyContinue | Stop-Process -Force
        New-Item -ItemType Directory -Force -Path $Root | Out-Null
        Expand-Archive -Path $Zip -DestinationPath $Root -Force
        if ((Installed) -ne $Version) { throw "the unpacked 3x-ui reports version '$(Installed)'" }
        Push-Location $Dir
        try {
            $secret = [guid]::NewGuid().ToString("N") + [guid]::NewGuid().ToString("N")
            & $Exe setting -username ("ainm-" + [guid]::NewGuid().ToString("N").Substring(0, 8)) -password $secret -port 2053 -listenIP 127.0.0.1 -webBasePath / | Out-Null
        } finally { Pop-Location }
    }
    $t = Get-ScheduledTask -TaskName $Task -ErrorAction SilentlyContinue
    if (-not $t) {
        $action = New-ScheduledTaskAction -Execute $Exe -WorkingDirectory $Dir
        $trigger = New-ScheduledTaskTrigger -AtStartup
        $principal = New-ScheduledTaskPrincipal -UserId "SYSTEM" -LogonType ServiceAccount -RunLevel Highest
        $settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) -RestartCount 999 -RestartInterval (New-TimeSpan -Minutes 1) -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries
        Register-ScheduledTask -TaskName $Task -Action $action -Trigger $trigger -Principal $principal -Settings $settings | Out-Null
    }
    if ((Get-ScheduledTask -TaskName $Task).State -ne "Running") { Start-ScheduledTask -TaskName $Task }
    $deadline = (Get-Date).AddSeconds(60)
    while (-not (Listening 2053)) {
        if ((Get-Date) -gt $deadline) { throw "the panel does not listen on port 2053" }
        Start-Sleep -Seconds 1
    }
    $panel = @(Listening 2053)
    if ($panel.Count -ne 1 -or $panel[0] -ne "127.0.0.1") { throw "the panel listens on $($panel -join ', '), not on 127.0.0.1 only" }
    State
}

function Tokens {
    Push-Location $Dir
    try {
        $out = @{}
        foreach ($scope in "admin", "node-sync") {
            $line = (& $Exe setting -getApiToken -tokenName "ainm-e2e-$scope" -tokenScope $scope) | Where-Object { $_ -match "^\s*apiToken:\s*\S" } | Select-Object -First 1
            if (-not $line) { throw "no $scope token was printed" }
            $out[$scope] = ($line -split ":", 2)[1].Trim()
        }
        $out | ConvertTo-Json -Compress
    } finally { Pop-Location }
}

switch ($Action) {
    "state" { State }
    "ensure" { Ensure }
    "tokens" { Tokens }
}
