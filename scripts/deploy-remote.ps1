#Requires -Version 5.1
[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [ValidatePattern('^(?!-)[A-Za-z0-9][A-Za-z0-9.:-]{0,252}\z')]
    [string]$HostName,
    [ValidatePattern('^[a-z_][a-z0-9_-]{0,31}\$?\z')]
    [string]$User = 'root',
    [ValidateRange(1, 65535)][int]$SshPort = 22,
    [ValidatePattern('^v[0-9]+\.[0-9]+\.[0-9]+\+mise\.[0-9]+\z')]
    [string]$ReleaseVersion = 'v1.6.1+mise.14',
    [string]$IdentityFile,
    [switch]$DryRun
)
$ErrorActionPreference = 'Stop'
# Only the validated release tag is substituted. No password or private key is sent.
$remoteScript = @'
set -eu
umask 077
for tool in bash curl sha256sum mktemp awk; do
  command -v "$tool" >/dev/null 2>&1 || { printf 'Missing required command: %s\n' "$tool" >&2; exit 1; }
done
release_tag='__RELEASE_TAG__'
release_version='__RELEASE_VERSION__'
base_url="https://github.com/unit-circle/dujiao-next-mise/releases/download/$release_tag"
work_dir="$(mktemp -d "${TMPDIR:-/tmp}/dujiao-mise-install.XXXXXXXX")"
printf 'Installer download directory: %s\n' "$work_dir"
cd "$work_dir"
curl --fail --show-error --location --proto '=https' --tlsv1.2 --connect-timeout 20 --retry 2 \
  "$base_url/dujiao-next-manager.sh" -o dujiao-next-manager.sh
curl --fail --show-error --location --proto '=https' --tlsv1.2 --connect-timeout 20 --retry 2 \
  "$base_url/dujiao-next_${release_version}_checksums.txt" -o checksums.txt
awk '$2 == "dujiao-next-manager.sh" && length($1) == 64 && $1 !~ /[^0-9a-fA-F]/ {print; count++} END {if (count != 1) exit 1}' \
  checksums.txt > manager.sha256
sha256sum --check --strict manager.sha256
printf 'Verified installer for release %s. Interactive installation starts now.\n' "$release_tag"
if [ "$(id -u)" -eq 0 ]; then
  bash ./dujiao-next-manager.sh install --release-tag "$release_tag" </dev/tty
else
  command -v sudo >/dev/null 2>&1 || { printf 'Run as root or install sudo first.\n' >&2; exit 1; }
  sudo bash ./dujiao-next-manager.sh install --release-tag "$release_tag" </dev/tty
fi
'@
$remoteScript = $remoteScript.Replace('__RELEASE_TAG__', $ReleaseVersion).Replace('__RELEASE_VERSION__', $ReleaseVersion.Substring(1))
# No embedded command-line quotes: compatible with Windows PowerShell's native argv.
# The decoded installer explicitly reads /dev/tty, not this bootstrap script pipe.
$encoded = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($remoteScript.Replace("`r`n", "`n")))
$remoteCommand = 'printf %s {0} | base64 --decode | bash' -f $encoded
$sshArguments = @('-F', 'none', '-t', '-x', '-o', 'ForwardAgent=no',
    '-o', 'ClearAllForwardings=yes', '-o', 'StrictHostKeyChecking=ask',
    '-o', 'ServerAliveInterval=30', '-o', 'ServerAliveCountMax=3',
    '-p', [string]$SshPort, '-l', $User)
if ($IdentityFile) {
    if (!(Test-Path -LiteralPath $IdentityFile -PathType Leaf)) { throw 'IdentityFile does not exist.' }
    $sshArguments += @('-i', (Resolve-Path -LiteralPath $IdentityFile).Path)
}
$sshArguments += @('--', $HostName, $remoteCommand)
if ($DryRun) {
    [pscustomobject]@{ Program = 'ssh'; Arguments = $sshArguments; RemoteScript = $remoteScript; ReleaseVersion = $ReleaseVersion; NetworkOpened = $false }
    return
}
$ssh = Get-Command ssh -CommandType Application -ErrorAction Stop
Write-Host 'This installs a new shop on the selected VPS. Complete the installer prompts in this terminal.'
Write-Host 'OpenSSH handles authentication; this script does not save passwords or copy private keys.'
& $ssh.Source @sshArguments
if ($LASTEXITCODE -ne 0) { throw ('Remote installer exited with code {0}.' -f $LASTEXITCODE) }
