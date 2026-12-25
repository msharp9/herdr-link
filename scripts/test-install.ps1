param([Parameter(Mandatory)][string]$Release)
$ErrorActionPreference = 'Stop'
$release = (Resolve-Path $Release).Path
$installer = Join-Path $release 'install.ps1'
$work = Join-Path ([IO.Path]::GetTempPath()) ("herdr-link-test-" + [Guid]::NewGuid())
New-Item -ItemType Directory -Path $work | Out-Null
$failures = 0

function Check([string]$name, [scriptblock]$test) {
  try {
    if (& $test) { Write-Host "ok: $name" } else { Write-Host "FAIL: $name"; $script:failures++ }
  } catch {
    Write-Host "FAIL: $name ($_)"
    $script:failures++
  }
}

function Install([hashtable]$settings) {
  $environment = @{
    HERDR_LINK_RELEASE_URL = ([Uri]$release).AbsoluteUri
    HERDR_LINK_SKIP_CORE = '1'
    HERDR_LINK_NO_SERVICE = '1'
    HERDR_LINK_DIR = (Join-Path $work 'bin')
    HERDR_LINK_PORT = '2300'
  }
  foreach ($key in $settings.Keys) { $environment[$key] = $settings[$key] }
  foreach ($key in $environment.Keys) { [Environment]::SetEnvironmentVariable($key, $environment[$key]) }
  $ErrorActionPreference = 'Continue'
  try {
    $output = powershell -NoProfile -ExecutionPolicy Bypass -File $installer 2>&1 | Out-String
    $script:lastOutput = $output
    return $LASTEXITCODE -eq 0
  } finally {
    foreach ($key in $environment.Keys) { [Environment]::SetEnvironmentVariable($key, $null) }
  }
}

$link = Join-Path $work 'bin\herdr-link.exe'

Check "installs the release's binary" {
  (Install @{}) -and ((& $link version) -eq 'v9.9.9-test')
}

Check 'replaces a binary that is running' {
  $running = Start-Process -FilePath $link -ArgumentList 'dial', 'unused', 'unused' -PassThru -WindowStyle Hidden
  Copy-Item (Join-Path $env:SystemRoot 'System32\timeout.exe') (Join-Path $work 'timeout.exe')
  $running.WaitForExit()
  Remove-Item $link
  Copy-Item (Join-Path $work 'timeout.exe') $link
  $holder = Start-Process -FilePath $link -ArgumentList '/t', '120', '/nobreak' -PassThru -WindowStyle Hidden
  try {
    (Install @{}) -and ((& $link version) -eq 'v9.9.9-test') -and
      @(Get-ChildItem (Join-Path $work 'bin') -Filter 'herdr-link.old-*.exe').Count -eq 1
  } finally {
    Stop-Process -Id $holder.Id -Force -ErrorAction SilentlyContinue
    $holder.WaitForExit()
  }
}

Check 'cleans up the binary it moved aside' {
  (Install @{}) -and @(Get-ChildItem (Join-Path $work 'bin') -Filter 'herdr-link.old-*.exe').Count -eq 0
}

Check 'refuses port 22' {
  -not (Install @{ HERDR_LINK_PORT = '22' }) -and $script:lastOutput -match 'port 22'
}

Check 'refuses a binary that does not match its checksum' {
  $tampered = Join-Path $work 'tampered'
  Copy-Item -Recurse $release $tampered
  $arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
  Add-Content -Path (Join-Path $tampered "herdr-link-windows-$arch.exe") -Value 'x'
  $dir = Join-Path $work 'fresh'
  -not (Install @{ HERDR_LINK_RELEASE_URL = ([Uri]$tampered).AbsoluteUri; HERDR_LINK_DIR = $dir }) -and
    $script:lastOutput -match 'checksum' -and -not (Test-Path (Join-Path $dir 'herdr-link.exe'))
}

Check 'registers a sign-in task that serves on the chosen port' {
  $taskName = 'herdr-link'
  try {
    $installed = Install @{ HERDR_LINK_NO_SERVICE = '' }
    $task = Get-ScheduledTask -TaskName $taskName
    $launcher = Get-Content (Join-Path $work 'bin\herdr-link.vbs') -Raw
    $installed -and $task.Actions[0].Execute -eq 'wscript.exe' -and $launcher -match 'serve --port 2300 --log' -and
      $launcher -match '(?s)Do.*shell\.Run.*WScript\.Sleep.*Loop' -and $task.Settings.Priority -eq 5
  } finally {
    Unregister-ScheduledTask -TaskName $taskName -Confirm:$false -ErrorAction SilentlyContinue
    Get-CimInstance Win32_Process -Filter "Name = 'herdr-link.exe'" |
      ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }
  }
}

Remove-Item -Recurse -Force $work -ErrorAction SilentlyContinue
if ($failures -ne 0) {
  Write-Host "$failures failed"
  exit 1
}
