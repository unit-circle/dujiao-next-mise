param([string]$OutputDirectory = (Join-Path $PSScriptRoot '..\..\dujiao-next-mise-backups'))
$ErrorActionPreference = 'Stop'
$sourceRoot = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$backupRoot = [IO.Path]::GetFullPath($OutputDirectory)
if ($backupRoot.StartsWith($sourceRoot + [IO.Path]::DirectorySeparatorChar, [StringComparison]::OrdinalIgnoreCase)) { throw 'Backup directory must be outside the source tree.' }
New-Item -ItemType Directory -Path $backupRoot -Force | Out-Null
$stamp = (Get-Date).ToUniversalTime().ToString('yyyyMMddTHHmmssfffZ')
$archivePath = Join-Path $backupRoot "dujiao-next-mise-source-$stamp.zip"
Push-Location $sourceRoot
try {
  $paths = @(& git -c core.quotepath=false ls-files --cached --others --exclude-standard) | Sort-Object -Unique
  if ($LASTEXITCODE -ne 0) { throw 'Cannot enumerate source files.' }
  $baseCommit = (& git rev-parse HEAD).Trim()
  $manifest = [Collections.Generic.List[object]]::new()
  Add-Type -AssemblyName System.IO.Compression
  $archive = [IO.Compression.ZipFile]::Open($archivePath, [IO.Compression.ZipArchiveMode]::Create)
  try {
    foreach ($relative in $paths) {
      if ($relative -match '(^|/)(node_modules|dist|db|uploads|logs|\.git)/|(^|/)\.env($|\.)|(^|/)config\.yml$|\.(cred|key)$') { continue }
      $full = [IO.Path]::GetFullPath((Join-Path $sourceRoot $relative))
      if (!$full.StartsWith($sourceRoot + [IO.Path]::DirectorySeparatorChar, [StringComparison]::OrdinalIgnoreCase)) { throw 'Unsafe source path.' }
      if (!(Test-Path -LiteralPath $full -PathType Leaf)) { continue }
      [IO.Compression.ZipFileExtensions]::CreateEntryFromFile($archive,$full,$relative.Replace('\','/'),[IO.Compression.CompressionLevel]::Optimal) | Out-Null
      $manifest.Add([pscustomobject]@{path=$relative;sha256=(Get-FileHash -LiteralPath $full -Algorithm SHA256).Hash.ToLowerInvariant()})
    }
    $entry = $archive.CreateEntry('SOURCE-MANIFEST.json')
    $writer = [IO.StreamWriter]::new($entry.Open(),[Text.UTF8Encoding]::new($false))
    try { $writer.Write((@{base_commit=$baseCommit;created_utc=$stamp;files=$manifest;contains_production_credentials=$false} | ConvertTo-Json -Depth 6)) } finally { $writer.Dispose() }
  } finally { $archive.Dispose() }
  $hash = (Get-FileHash -LiteralPath $archivePath -Algorithm SHA256).Hash.ToLowerInvariant()
  [IO.File]::WriteAllText($archivePath+'.sha256',"$hash  $([IO.Path]::GetFileName($archivePath))`n",[Text.UTF8Encoding]::new($false))
  [pscustomobject]@{archive=$archivePath;sha256=$hash;files=$manifest.Count;base_commit=$baseCommit} | ConvertTo-Json
} finally { Pop-Location }
