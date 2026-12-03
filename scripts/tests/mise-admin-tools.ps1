#Requires -Version 5.1
# Offline contract tests; no SSH, downloads or installation are performed.
[CmdletBinding()]
param()
$ErrorActionPreference = 'Stop'
$scriptDirectory = Split-Path -Parent $PSScriptRoot
$connectScript = Join-Path $scriptDirectory 'connect-admin.ps1'
$deployScript = Join-Path $scriptDirectory 'deploy-remote.ps1'
$script:checks = 0
function Assert-True([bool]$Condition, [string]$Message) {
    if (!$Condition) { throw $Message }
    $script:checks++
}
function Assert-Rejected([scriptblock]$Action, [string]$Message) {
    $rejected = $false
    try { & $Action | Out-Null } catch { $rejected = $true }
    Assert-True $rejected $Message
}
foreach ($file in @($connectScript, $deployScript, $PSCommandPath)) {
    $parseTokens = $null
    $parseErrors = $null
    [System.Management.Automation.Language.Parser]::ParseFile($file, [ref]$parseTokens, [ref]$parseErrors) | Out-Null
    Assert-True ($parseErrors.Count -eq 0) ('Invalid PowerShell syntax: ' + $file)
}
$tunnel = & $connectScript -HostName 'vps.example.com' -AdminPath '/private/admin/' -DryRun
Assert-True (!$tunnel.NetworkOpened) 'DryRun must not connect.'
Assert-True ($tunnel.AdminURL -ceq 'http://127.0.0.1:18080/private/admin/') 'Nested admin path must match the browser URL.'
Assert-True ($tunnel.Arguments -contains '127.0.0.1:18080:127.0.0.1:8080') 'Tunnel must bind both ends to loopback.'
Assert-True ($tunnel.Arguments[-1] -ceq 'vps.example.com' -and $tunnel.Arguments[-2] -ceq '--') 'Destination must be one argument after --.'
foreach ($option in @('-N', '-T', 'ExitOnForwardFailure=yes', 'ForwardAgent=no', 'StrictHostKeyChecking=ask')) {
    Assert-True ($tunnel.Arguments -contains $option) ('Required tunnel option: ' + $option)
}
$custom = & $connectScript -HostName '192.0.2.10' -User 'operator' -SshPort 2222 -LocalPort 18090 -AppPort 8180 -AdminPath 'secret' -DryRun
Assert-True ($custom.AdminURL -ceq 'http://127.0.0.1:18090/secret/') 'Custom local port mismatch.'
Assert-True ($custom.Arguments -contains '127.0.0.1:18090:127.0.0.1:8180') 'Custom remote port mismatch.'
Assert-True ($custom.Arguments -contains '2222' -and $custom.Arguments -contains 'operator') 'Custom SSH options mismatch.'
foreach ($validPath in @('/admin.v2', '/private~admin', '/ops@shop/panel.v2', '/.admin/.../a..b/')) {
    $validPreview = & $connectScript -HostName example.com -AdminPath $validPath -DryRun
    Assert-True ($validPreview.AdminURL -ceq ('http://127.0.0.1:18080/' + $validPath.Trim('/') + '/')) 'Installer-compatible admin path was rejected or changed.'
}
foreach ($invalid in @('-oProxyCommand=bad', 'host;echo bad', 'host name', "host`nname", "host`n", 'host$(bad)')) {
    Assert-Rejected { & $connectScript -HostName $invalid -AdminPath admin -DryRun } 'Unsafe host accepted by tunnel.'
    Assert-Rejected { & $deployScript -HostName $invalid -DryRun } 'Unsafe host accepted by deployment.'
}
foreach ($invalid in @('../admin', 'a/../b', 'a?x=1', 'admin#fragment', '//host/path', 'a;bad', '/', "admin`n", '.', '..', '/./admin', '/admin/.', '/admin/..', '/admin//panel')) {
    Assert-Rejected { & $connectScript -HostName example.com -AdminPath $invalid -DryRun } 'Unsafe admin path accepted.'
}
foreach ($invalid in @(0, 65536)) {
    Assert-Rejected { & $connectScript -HostName example.com -AdminPath admin -LocalPort $invalid -DryRun } 'Invalid local port accepted.'
    Assert-Rejected { & $connectScript -HostName example.com -AdminPath admin -AppPort $invalid -DryRun } 'Invalid app port accepted.'
    Assert-Rejected { & $deployScript -HostName example.com -SshPort $invalid -DryRun } 'Invalid SSH port accepted.'
}
Assert-Rejected { & $deployScript -HostName example.com -User 'root;bad' -DryRun } 'Unsafe username accepted.'
Assert-Rejected { & $deployScript -HostName example.com -User "root`n" -DryRun } 'Username with a trailing newline accepted.'
foreach ($invalid in @('latest', 'v1.6.1', 'v1.6.1+mise.5;bad', "v1.6.1+mise.5`n")) {
    Assert-Rejected { & $deployScript -HostName example.com -ReleaseVersion $invalid -DryRun } 'Unsafe release tag accepted.'
}
$install = & $deployScript -HostName 'vps.example.com' -SshPort 2222 -ReleaseVersion 'v1.6.1+mise.5' -DryRun
Assert-True (!$install.NetworkOpened) 'Deployment preview must not connect.'
Assert-True ($install.Arguments[-2] -ceq 'vps.example.com') 'Deployment destination must remain separate from the command.'
foreach ($option in @('-t', 'ClearAllForwardings=yes', 'ForwardAgent=no', 'StrictHostKeyChecking=ask')) {
    Assert-True ($install.Arguments -contains $option) ('Required install option: ' + $option)
}
$bootstrap = [regex]::Match($install.Arguments[-1], '^printf %s ([A-Za-z0-9+/=]+) \| base64 --decode \| bash$')
Assert-True $bootstrap.Success 'Bootstrap must contain only the encoded script, without interpolated shell arguments.'
$decoded = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($bootstrap.Groups[1].Value))
Assert-True ($decoded -ceq $install.RemoteScript.Replace("`r`n", "`n")) 'Bootstrap round-trip mismatch.'
Assert-True ($decoded.Contains("release_tag='v1.6.1+mise.5'") -and $decoded.Contains("release_version='1.6.1+mise.5'")) 'Installer and checksum versions must agree.'
Assert-True ($decoded.Contains('https://github.com/unit-circle/dujiao-next-mise/releases/download/')) 'Wrong release repository.'
Assert-True ($decoded.Contains('if (count != 1) exit 1') -and $decoded.Contains('sha256sum --check --strict manager.sha256')) 'Checksum selection must require exactly one verified installer.'
Assert-True ($decoded.IndexOf('sha256sum --check') -lt $decoded.IndexOf('bash ./dujiao-next-manager.sh install')) 'Installer must not execute before checksum verification.'
Assert-True ($decoded.Contains('install --release-tag "$release_tag" </dev/tty')) 'Pinned installer must read interactive input from the terminal.'
$temporaryKey = Join-Path ([IO.Path]::GetTempPath()) ('mise synthetic key ' + [Guid]::NewGuid().ToString('N') + '.txt')
try {
    [IO.File]::WriteAllText($temporaryKey, 'synthetic fixture; not a private key')
    $keyPreview = & $connectScript -HostName example.com -AdminPath admin -IdentityFile $temporaryKey -DryRun
    Assert-True ($keyPreview.Arguments -contains $temporaryKey) 'Key paths with spaces must be a single argument.'
    Assert-True ([IO.File]::ReadAllText($temporaryKey) -ceq 'synthetic fixture; not a private key') 'Key fixture was changed.'
} finally {
    if (Test-Path -LiteralPath $temporaryKey) { Remove-Item -LiteralPath $temporaryKey }
}
Assert-Rejected { & $connectScript -HostName example.com -AdminPath admin -IdentityFile $temporaryKey -DryRun } 'Missing identity file accepted.'
[pscustomobject]@{ Passed = $true; Checks = $script:checks; NetworkOpened = $false }
