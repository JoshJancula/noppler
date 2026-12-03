# Install Noppler for the current Windows user:
#
#   irm https://raw.githubusercontent.com/JoshJancula/noppler/main/install.ps1 | iex
#   & ([scriptblock]::Create((irm https://raw.githubusercontent.com/JoshJancula/noppler/main/install.ps1))) -Desktop
#
# Set $env:NOPPLER_VERSION to pin a release.
param([switch]$Desktop)
$ErrorActionPreference = 'Stop'
$repo = 'JoshJancula/noppler'
$arch = if ([Environment]::Is64BitOperatingSystem) { if ($env:PROCESSOR_ARCHITECTURE -match 'ARM') { 'arm64' } else { 'amd64' } } else { throw 'Noppler requires 64-bit Windows' }
$version = if ($env:NOPPLER_VERSION) { $env:NOPPLER_VERSION.TrimStart('v') } else { (Invoke-RestMethod "https://api.github.com/repos/$repo/releases/latest").tag_name.TrimStart('v') }
$kind = if ($Desktop) { 'noppler-desktop' } else { 'noppler' }
$archive = "${kind}_${version}_windows_${arch}.zip"
$base = "https://github.com/$repo/releases/download/v$version"
$tmp = Join-Path ([IO.Path]::GetTempPath()) ("noppler-" + [guid]::NewGuid())
New-Item -ItemType Directory -Path $tmp | Out-Null
try {
  Invoke-WebRequest "$base/$archive" -OutFile (Join-Path $tmp $archive)
  Invoke-WebRequest "$base/checksums.txt" -OutFile (Join-Path $tmp 'checksums.txt')
  $line = (Get-Content (Join-Path $tmp 'checksums.txt')) | Where-Object { $f = $_ -split '\s+'; $f.Count -ge 2 -and $f[1].TrimStart('*') -eq $archive } | Select-Object -First 1
  $expected = if ($line) { ($line -split '\s+')[0] } else { '' }
  if (-not $expected -or (Get-FileHash (Join-Path $tmp $archive) -Algorithm SHA256).Hash.ToLower() -ne $expected.ToLower()) { throw 'checksum verification failed' }
  $dest = if ($env:NOPPLER_HOME) { $env:NOPPLER_HOME } else { Join-Path $env:LOCALAPPDATA 'Programs\Noppler' }
  if (Test-Path $dest) { Remove-Item -Recurse -Force $dest }
  Expand-Archive (Join-Path $tmp $archive) -DestinationPath $dest -Force
  $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
  if (-not (($userPath -split ';') -contains $dest)) {
    $newPath = if ($userPath) { "$userPath;$dest" } else { $dest }
    [Environment]::SetEnvironmentVariable('Path', $newPath, 'User')
    Write-Host "Added $dest to your PATH; open a new terminal to use noppler."
  }
  if ($Desktop) {
    $shell = New-Object -ComObject WScript.Shell
    $link = $shell.CreateShortcut((Join-Path ([Environment]::GetFolderPath('Programs')) 'Noppler.lnk'))
    $link.TargetPath = Join-Path $dest 'noppler-desktop.exe'
    $link.Save()
    Write-Host "Noppler v$version app installed; find it in the Start menu."
  }
  Write-Host "Noppler v$version CLI installed to $dest\noppler.exe"
  Write-Host 'Get started: noppler doctor'
} finally { Remove-Item -Recurse -Force $tmp }
