param(
  [string]$ToolsDirectory = '',
  [string]$GoExecutable = '',
  [string]$NodeExecutable = 'node',
  [string]$PnpmExecutable = '',
  [string]$OutputDirectory = (Join-Path $PSScriptRoot '..\dist\builds'),
  [switch]$SkipTests,
  [switch]$UseInstalledDependencies,
  [ValidatePattern('^v[0-9]+\.[0-9]+\.[0-9]+\+mise\.[0-9]+$')]
  [string]$ReleaseVersion = 'v1.6.1+mise.14'
)
$ErrorActionPreference = 'Stop'
$sourceRoot = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
# Explicit executable parameters win; a normal installation needs no portable folder.
if ($ToolsDirectory) {
  $toolsRoot = (Resolve-Path -LiteralPath $ToolsDirectory).Path
  if (!$GoExecutable) { $GoExecutable = Join-Path $toolsRoot 'go\bin\go.exe' }
  if (!$PnpmExecutable) { $PnpmExecutable = Join-Path $toolsRoot 'pnpm-10.34.3\package\bin\pnpm.cjs' }
}
if (!$GoExecutable) { $GoExecutable = 'go' }
if (!$PnpmExecutable) { $PnpmExecutable = 'pnpm' }
function Resolve-BuildTool([string]$Name) {
  if (Test-Path -LiteralPath $Name -PathType Leaf) { return (Resolve-Path -LiteralPath $Name).Path }
  $command = Get-Command $Name -CommandType Application,ExternalScript -ErrorAction SilentlyContinue | Select-Object -First 1
  if (!$command) { throw "Build tool not found: $Name. Install the documented version or pass its executable path." }
  return $command.Source
}
$go = Resolve-BuildTool $GoExecutable
$node = Resolve-BuildTool $NodeExecutable
$pnpm = Resolve-BuildTool $PnpmExecutable
function Invoke-Pnpm {
  if ([IO.Path]::GetExtension($pnpm) -in @('.js','.cjs','.mjs')) { & $node $pnpm @args }
  else { & $pnpm @args }
  if ($LASTEXITCODE) { throw 'pnpm command failed.' }
}
function Assert-SafeEmbeddedAssetPath([string]$Target) {
  $resolvedTarget = [IO.Path]::GetFullPath($Target)
  $sourceBoundary = [IO.Path]::GetFullPath($sourceRoot).TrimEnd([IO.Path]::DirectorySeparatorChar)
  $expectedRoot = [IO.Path]::GetFullPath((Join-Path $sourceRoot 'internal\web\dist')) + [IO.Path]::DirectorySeparatorChar
  if (!$resolvedTarget.StartsWith($expectedRoot,[StringComparison]::OrdinalIgnoreCase)) { throw 'Unsafe generated asset path.' }
  # GetFullPath normalizes text only: a junction in any existing ancestor can
  # otherwise redirect recursive deletion outside this checkout.
  $probe = $resolvedTarget
  while ($true) {
    $item = $null
    try { $item = Get-Item -LiteralPath $probe -Force -ErrorAction Stop }
    catch [System.Management.Automation.ItemNotFoundException] { }
    if ($item -and ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw "Refusing linked generated asset path: $probe" }
    if ($probe.Equals($sourceBoundary,[StringComparison]::OrdinalIgnoreCase)) { break }
    $probe = [IO.Path]::GetDirectoryName($probe)
    if (!$probe -or (!$probe.Equals($sourceBoundary,[StringComparison]::OrdinalIgnoreCase) -and !$probe.StartsWith($sourceBoundary + [IO.Path]::DirectorySeparatorChar,[StringComparison]::OrdinalIgnoreCase))) { throw 'Unsafe generated asset ancestor.' }
  }
  return $resolvedTarget
}
$names = @('GOOS','GOARCH','GOAMD64','CGO_ENABLED','GOTOOLCHAIN','GOCACHE','GOMODCACHE','VITE_FULLSTACK')
$old = @{}; foreach ($name in $names) { $old[$name] = [Environment]::GetEnvironmentVariable($name,'Process') }
Push-Location $sourceRoot
try {
  $env:GOTOOLCHAIN='local'
  if ((& $go version) -notmatch '^go version go1\.26\.5 ') { throw 'Go 1.26.5 is required.' }
  if ((& $node --version) -notmatch '^v24\.') { throw 'Node.js 24 is required.' }
  if ((Invoke-Pnpm --version) -ne '10.34.3') { throw 'pnpm 10.34.3 is required.' }
  if (!$env:GOCACHE) { $env:GOCACHE = Join-Path $sourceRoot '.cache\go-build' }
  if (!$env:GOMODCACHE) { $env:GOMODCACHE = Join-Path $sourceRoot '.cache\go-mod' }
  $env:GOOS = (& $go env GOHOSTOS).Trim()
  $env:GOARCH = (& $go env GOHOSTARCH).Trim()
  Remove-Item Env:CGO_ENABLED -ErrorAction SilentlyContinue
  $outputRoot = [IO.Path]::GetFullPath($OutputDirectory)
  New-Item -ItemType Directory -Path $outputRoot -Force | Out-Null
  $release = Join-Path $outputRoot ('build-' + (Get-Date).ToUniversalTime().ToString('yyyyMMddTHHmmssfffZ'))
  New-Item -ItemType Directory -Path $release | Out-Null
  if (!$UseInstalledDependencies) { & $go mod download; if ($LASTEXITCODE) { throw 'Go dependency download failed.' } }
  & $go mod verify; if ($LASTEXITCODE) { throw 'Go dependency verification failed.' }
  if (!$SkipTests) {
    & $go vet ./...; if ($LASTEXITCODE) { throw 'Go vet failed.' }
    & $go test ./...; if ($LASTEXITCODE) { throw 'Go tests failed. Run Linux verification for upstream Windows file-lock cleanup failures.' }
  }
  foreach ($frontend in @('admin','user')) {
    Push-Location (Join-Path $sourceRoot "frontend\$frontend")
    try {
      if (!$UseInstalledDependencies) { Invoke-Pnpm install --frozen-lockfile --store-dir (Join-Path $sourceRoot '.cache\pnpm-store') }
      if (!$SkipTests) { Invoke-Pnpm run test }
      if ($frontend -eq 'admin') { $env:VITE_FULLSTACK='1' } else { Remove-Item Env:VITE_FULLSTACK -ErrorAction SilentlyContinue }
      Invoke-Pnpm run build
      $target=Join-Path $sourceRoot "internal\web\dist\$frontend"
      $resolvedTarget=Assert-SafeEmbeddedAssetPath $target
      if (Test-Path -LiteralPath $resolvedTarget) { Remove-Item -LiteralPath $resolvedTarget -Recurse -Force }
      New-Item -ItemType Directory -Path $target -Force | Out-Null
      Copy-Item -Path '.\dist\*' -Destination $target -Recurse -Force
    } finally { Pop-Location }
  }
  $env:GOOS='linux';$env:GOARCH='amd64';$env:GOAMD64='v1';$env:CGO_ENABLED='0'
  $binary=Join-Path $release 'dujiao-next-linux-amd64'
  # Source flavor keeps the existing self-update guard active: an official
  # binary would erase the Mise integration. Version metadata still identifies the base.
  & $go build -mod=readonly -trimpath -buildvcs=false -tags release,fullstack -ldflags "-X github.com/dujiao-next/internal/version.Version=$ReleaseVersion -X github.com/dujiao-next/internal/version.BuildType=source" -o $binary ./cmd/server
  if ($LASTEXITCODE) { throw 'Fullstack build failed.' }
  $hash=(Get-FileHash -LiteralPath $binary -Algorithm SHA256).Hash.ToLowerInvariant()
  [IO.File]::WriteAllText((Join-Path $release 'SHA256SUMS'),"$hash  dujiao-next-linux-amd64`n",[Text.UTF8Encoding]::new($false))
  [pscustomobject]@{release=$release;sha256=$hash;tests_skipped=[bool]$SkipTests} | ConvertTo-Json
} finally {
  Pop-Location
  foreach ($name in $names) {
    if ($null -eq $old[$name]) { Remove-Item -LiteralPath ('Env:' + $name) -ErrorAction SilentlyContinue }
    else { [Environment]::SetEnvironmentVariable($name,$old[$name],'Process') }
  }
}
