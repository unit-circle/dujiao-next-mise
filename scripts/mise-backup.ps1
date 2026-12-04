param(
  [string]$OutputDirectory = (Join-Path $PSScriptRoot '..\..\dujiao-next-mise-backups'),
  [switch]$InventoryOnly
)
$ErrorActionPreference = 'Stop'
$sourceRoot = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$backupRoot = [IO.Path]::GetFullPath($OutputDirectory)
if ($backupRoot.Equals($sourceRoot, [StringComparison]::OrdinalIgnoreCase) -or $backupRoot.StartsWith($sourceRoot + [IO.Path]::DirectorySeparatorChar, [StringComparison]::OrdinalIgnoreCase)) { throw 'Backup directory must be outside the source tree.' }
$stamp = (Get-Date).ToUniversalTime().ToString('yyyyMMddTHHmmssfffZ')
$archivePath = Join-Path $backupRoot "dujiao-next-mise-source-$stamp.zip"
Push-Location $sourceRoot
try {
  function Get-SourceInventory {
    $candidates = @(& git -c core.quotepath=false ls-files --cached --others --exclude-standard)
    if ($LASTEXITCODE -ne 0) { throw 'Cannot enumerate source files.' }
    $selected = [Collections.Generic.List[string]]::new()
    foreach ($relative in ($candidates | Sort-Object -Unique)) {
      if ([IO.Path]::IsPathRooted($relative) -or $relative -match '(^|/)\.\.(/|$)|[\\\x00\r\n:]') { throw 'Unsafe source path.' }
      # Include ordinary synthetic test fixtures and the deployable example,
      # but never exempt real credential paths merely because Git tracks them.
      $example = $relative -ceq 'config.yml.example'
      if (!$example -and ($relative -match '(^|/)(node_modules|dist|db|uploads|logs|\.git|credentials?|secrets?|\.ssh|backups?)/|(^|/)\.env($|\.)|(^|/)(config|app)\.ya?ml$|\.(cred|key|pem|p12|pfx|jks|keystore|db|sqlite|sqlite3)(-(wal|shm))?$|(^|/)(id_rsa|id_ecdsa|id_ed25519|authorized_keys|known_hosts)($|\.)|(^|/)(credentials?|secrets?|tokens?|cookies?|passwords?)\.(json|txt|ya?ml)$')) { continue }
      $full = [IO.Path]::GetFullPath((Join-Path $sourceRoot $relative))
      if (!$full.StartsWith($sourceRoot + [IO.Path]::DirectorySeparatorChar, [StringComparison]::OrdinalIgnoreCase)) { throw 'Unsafe source path.' }
      # GetFullPath alone does not resolve junctions or symbolic links. Reject
      # every reparse ancestor before following it or reading any file bytes.
      $cursor = $sourceRoot
      foreach ($component in $relative.Split('/')) {
        $cursor = Join-Path $cursor $component
        $item = Get-Item -LiteralPath $cursor -Force -ErrorAction SilentlyContinue
        if ($null -ne $item -and ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw 'Reparse paths are not permitted in source backups.' }
      }
      if (!(Test-Path -LiteralPath $full -PathType Leaf)) { continue }
      if ($relative -ceq 'SOURCE-MANIFEST.json') { throw 'Reserved source manifest filename.' }
      $selected.Add($relative)
    }
    return $selected.ToArray()
  }
  $paths = @(Get-SourceInventory)
  if ($InventoryOnly) {
    [Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
    @{policy='mise.7';files=$paths} | ConvertTo-Json -Depth 4 -Compress
    return
  }
  New-Item -ItemType Directory -Path $backupRoot -Force | Out-Null
  $baseCommit = (& git rev-parse HEAD).Trim()
  if ($LASTEXITCODE -ne 0) { throw 'Cannot determine base commit.' }
  $manifest = [Collections.Generic.List[object]]::new()
  Add-Type -AssemblyName System.IO.Compression
  $archive = [IO.Compression.ZipFile]::Open($archivePath, [IO.Compression.ZipArchiveMode]::Create)
  try {
    foreach ($relative in $paths) {
      $full = [IO.Path]::GetFullPath((Join-Path $sourceRoot $relative))
      $content = [IO.File]::ReadAllBytes($full)
      $entry = $archive.CreateEntry($relative,[IO.Compression.CompressionLevel]::Optimal)
      $stream = $entry.Open()
      try { $stream.Write($content,0,$content.Length) } finally { $stream.Dispose() }
      $algorithm = [Security.Cryptography.SHA256]::Create()
      try { $digest = ([BitConverter]::ToString($algorithm.ComputeHash($content))).Replace('-','').ToLowerInvariant() } finally { $algorithm.Dispose() }
      $manifest.Add([pscustomobject]@{path=$relative;sha256=$digest})
    }
    if (@(Compare-Object -ReferenceObject $paths -DifferenceObject @(Get-SourceInventory)).Count -gt 0) { throw 'Source inventory changed during backup.' }
    foreach ($file in $manifest) {
      if ((Get-FileHash -LiteralPath (Join-Path $sourceRoot $file.path) -Algorithm SHA256).Hash.ToLowerInvariant() -ne $file.sha256) { throw 'Source changed during backup.' }
    }
    $entry = $archive.CreateEntry('SOURCE-MANIFEST.json')
    $writer = [IO.StreamWriter]::new($entry.Open(),[Text.UTF8Encoding]::new($false))
    try { $writer.Write((@{base_commit=$baseCommit;created_utc=$stamp;files=$manifest;sensitive_paths_excluded=$true;source_inventory_policy='mise.7'} | ConvertTo-Json -Depth 6)) } finally { $writer.Dispose() }
  } finally { $archive.Dispose() }
  $hash = (Get-FileHash -LiteralPath $archivePath -Algorithm SHA256).Hash.ToLowerInvariant()
  [IO.File]::WriteAllText($archivePath+'.sha256',"$hash  $([IO.Path]::GetFileName($archivePath))`n",[Text.UTF8Encoding]::new($false))
  [pscustomobject]@{archive=$archivePath;sha256=$hash;files=$manifest.Count;base_commit=$baseCommit} | ConvertTo-Json
} finally { Pop-Location }
