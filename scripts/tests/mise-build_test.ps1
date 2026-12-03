# Isolated path-guard regression; does not invoke Go, pnpm, or asset deletion.
$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
$tokens = $null; $errors = $null
$ast = [Management.Automation.Language.Parser]::ParseFile((Join-Path $repo 'scripts\mise-build.ps1'),[ref]$tokens,[ref]$errors)
if ($errors.Count) { throw 'Build script syntax is invalid.' }
$guard = $ast.Find({param($node) $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq 'Assert-SafeEmbeddedAssetPath'},$true)
if (!$guard) { throw 'Asset path guard is missing.' }
. ([scriptblock]::Create($guard.Extent.Text))
$fixture = Join-Path $repo ('.cache\asset-path-guard-' + [Guid]::NewGuid().ToString('N'))
$outside = Join-Path $fixture 'outside'
New-Item -ItemType Directory -Path $outside -Force | Out-Null
$sentinel = Join-Path $outside 'preserve.txt'
[IO.File]::WriteAllText($sentinel,'must remain unchanged')
$sentinelHash = (Get-FileHash -LiteralPath $sentinel -Algorithm SHA256).Hash
$passed = [Collections.Generic.List[string]]::new()
function Assert-Rejected([string]$Path,[string]$Name) {
  $rejected = $false
  try { Assert-SafeEmbeddedAssetPath $Path | Out-Null }
  catch { if ($_.Exception.Message -notmatch 'Unsafe generated asset|Refusing linked generated asset') { throw }; $rejected = $true }
  if (!$rejected) { throw "Path unexpectedly accepted: $Name" }
  $passed.Add($Name)
}
$sourceRoot = Join-Path $fixture 'ordinary'
New-Item -ItemType Directory -Path $sourceRoot -Force | Out-Null
$valid = Join-Path $sourceRoot 'internal\web\dist\admin'
if ((Assert-SafeEmbeddedAssetPath $valid) -ne [IO.Path]::GetFullPath($valid)) { throw 'Normal missing target rejected.' }
$passed.Add('ordinary missing directories allowed')
New-Item -ItemType Directory -Path $valid -Force | Out-Null
Assert-SafeEmbeddedAssetPath $valid | Out-Null
$passed.Add('ordinary existing target allowed')
Assert-Rejected (Join-Path $sourceRoot 'internal\web\dist\..\private') 'parent traversal rejected'
Assert-Rejected (Join-Path $sourceRoot 'internal\web\dist-elsewhere\admin') 'prefix sibling rejected'
Assert-Rejected (Join-Path $outside 'admin') 'outside checkout rejected'
$linkType = if ([Environment]::OSVersion.Platform -eq [PlatformID]::Win32NT) { 'Junction' } else { 'SymbolicLink' }
foreach ($level in @('internal','internal\web','internal\web\dist','internal\web\dist\admin')) {
  $sourceRoot = Join-Path $fixture ('linked-' + $passed.Count)
  $linkPath = Join-Path $sourceRoot $level
  New-Item -ItemType Directory -Path (Split-Path $linkPath -Parent) -Force | Out-Null
  New-Item -ItemType $linkType -Path $linkPath -Target $outside | Out-Null
  Assert-Rejected (Join-Path $sourceRoot 'internal\web\dist\admin') "linked ancestor rejected: $level"
}
$sourceRoot = Join-Path $fixture 'linked-checkout'
New-Item -ItemType $linkType -Path $sourceRoot -Target $outside | Out-Null
Assert-Rejected (Join-Path $sourceRoot 'internal\web\dist\admin') 'linked checkout rejected'
if ((Get-FileHash -LiteralPath $sentinel -Algorithm SHA256).Hash -ne $sentinelHash) { throw 'Outside sentinel changed.' }
$passed.Add('outside data unchanged')
[pscustomobject]@{passed=$true;count=$passed.Count;checks=$passed;fixture=$fixture} | ConvertTo-Json -Depth 4
