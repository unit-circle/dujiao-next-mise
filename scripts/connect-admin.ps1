#Requires -Version 5.1
[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [ValidatePattern('^(?!-)[A-Za-z0-9][A-Za-z0-9.:-]{0,252}\z')]
    [string]$HostName,
    [ValidatePattern('^[a-z_][a-z0-9_-]{0,31}\$?\z')]
    [string]$User = 'root',
    [ValidateRange(1, 65535)][int]$SshPort = 22,
    [ValidateRange(1, 65535)][int]$LocalPort = 18080,
    [ValidateRange(1, 65535)][int]$AppPort = 8080,
    [Parameter(Mandatory = $true)]
    [ValidatePattern('^/?[A-Za-z0-9._~@-]+(?:/[A-Za-z0-9._~@-]+)*/?\z')]
    [ValidateScript({ ($_.Trim('/').Split('/') -notcontains '.') -and ($_.Trim('/').Split('/') -notcontains '..') })]
    [string]$AdminPath,
    [string]$IdentityFile,
    [switch]$DryRun
)
$ErrorActionPreference = 'Stop'
$adminURL = 'http://127.0.0.1:{0}/{1}/' -f $LocalPort, $AdminPath.Trim('/')
# Ignore unrelated SSH config forwarding. Default keys and ssh-agent remain usable.
$sshArguments = @('-F', 'none', '-N', '-T', '-x', '-o', 'ForwardAgent=no',
    '-o', 'StrictHostKeyChecking=ask', '-o', 'ExitOnForwardFailure=yes',
    '-o', 'ServerAliveInterval=30', '-o', 'ServerAliveCountMax=3',
    '-L', ('127.0.0.1:{0}:127.0.0.1:{1}' -f $LocalPort, $AppPort),
    '-p', [string]$SshPort, '-l', $User)
if ($IdentityFile) {
    if (!(Test-Path -LiteralPath $IdentityFile -PathType Leaf)) { throw 'IdentityFile does not exist.' }
    $sshArguments += @('-i', (Resolve-Path -LiteralPath $IdentityFile).Path)
}
$sshArguments += @('--', $HostName)
if ($DryRun) {
    [pscustomobject]@{ Program = 'ssh'; Arguments = $sshArguments; AdminURL = $adminURL; NetworkOpened = $false }
    return
}
$ssh = Get-Command ssh -CommandType Application -ErrorAction Stop
Write-Host ('After SSH authentication, open: {0}' -f $adminURL)
Write-Host 'Keep this window open. Ctrl+C closes only this tunnel. Password prompts are handled by OpenSSH.'
& $ssh.Source @sshArguments
if ($LASTEXITCODE -ne 0) { throw ('SSH tunnel exited with code {0}.' -f $LASTEXITCODE) }
