#Requires -Version 5.1
[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [string]$Executable,
    [string]$StaticDir,
    [Parameter(Mandatory = $true)]
    [ValidatePattern('^/?[A-Za-z0-9._~@-]+(?:/[A-Za-z0-9._~@-]+)*/?\z')]
    [ValidateScript({ ($_.Trim('/').Split('/') -notcontains '.') -and ($_.Trim('/').Split('/') -notcontains '..') })]
    [string]$AdminPath
)
$ErrorActionPreference = 'Stop'
if (!(Test-Path -LiteralPath $Executable -PathType Leaf)) { throw 'Build cmd/admin-local first.' }
$exe = (Resolve-Path -LiteralPath $Executable).Path
$name = 'Mise-LocalAdmin-18081'
if (Get-ScheduledTask -TaskName $name -ErrorAction SilentlyContinue) { throw 'Task already registered.' }
function Test-LocalAdminListener {
    $listeners = [System.Net.NetworkInformation.IPGlobalProperties]::GetIPGlobalProperties().GetActiveTcpListeners()
    return @($listeners | Where-Object { $_.Port -eq 18081 -and $_.Address.ToString() -eq '127.0.0.1' }).Count -gt 0
}
if (Test-LocalAdminListener) { throw 'Port 18081 in use.' }

$user = [System.Security.Principal.WindowsIdentity]::GetCurrent().Name
$arguments = '-admin-path /' + $AdminPath.Trim('/')
if ($StaticDir) {
    $root = (Resolve-Path -LiteralPath $StaticDir).Path.TrimEnd('\')
    if (!(Test-Path -LiteralPath (Join-Path $root 'assets') -PathType Container)) { throw 'Missing assets directory.' }
    $arguments += ' -static-dir "' + $root + '"'
}
$action = New-ScheduledTaskAction -Execute $exe -Argument $arguments
$trigger = New-ScheduledTaskTrigger -AtLogOn -User $user
$principal = New-ScheduledTaskPrincipal -UserId $user -LogonType Interactive -RunLevel Limited
$settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) -MultipleInstances IgnoreNew `
    -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -RestartCount 3 -RestartInterval (New-TimeSpan -Minutes 1)
Register-ScheduledTask -TaskName $name -Action $action -Trigger $trigger -Principal $principal -Settings $settings | Out-Null
Start-ScheduledTask -TaskName $name
Start-Sleep -Seconds 2
if (!(Test-LocalAdminListener) -or (Get-ScheduledTask -TaskName $name).State -ne 'Running') {
    $result = (Get-ScheduledTaskInfo -TaskName $name).LastTaskResult
    throw "Task registered but listener unavailable. Check the executable path in Task Scheduler. LastTaskResult=$result"
}
