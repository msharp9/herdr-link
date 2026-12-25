# Install herdr-link on Windows and run it at sign-in, without administrator rights:
#   irm https://github.com/msharp9/herdr-link/releases/latest/download/install.ps1 | iex
# Settings, from the environment:
#   HERDR_LINK_PORT          the link's port (default 2222; never 22)
#   HERDR_LINK_DIR           where herdr-link goes (default %LOCALAPPDATA%\Programs\herdr-link)
#   HERDR_LINK_NO_SERVICE=1  install only; don't run it at sign-in
#   HERDR_LINK_SKIP_CORE=1   don't install herdr-core when it's missing
#   HERDR_LINK_RELEASE_URL   where to download from (default: this script's own release)
& {
  $ErrorActionPreference = 'Stop'
  $ProgressPreference = 'SilentlyContinue'
  [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

  $version = '@VERSION@'
  $releaseUrl = if ($env:HERDR_LINK_RELEASE_URL) { $env:HERDR_LINK_RELEASE_URL } else { "https://github.com/msharp9/herdr-link/releases/download/$version" }
  $portSetting = if ($env:HERDR_LINK_PORT) { $env:HERDR_LINK_PORT } else { '2222' }
  $dir = if ($env:HERDR_LINK_DIR) { $env:HERDR_LINK_DIR } else { Join-Path $env:LOCALAPPDATA 'Programs\herdr-link' }
  $taskName = 'herdr-link'
  $coreInstaller = 'https://releases.herdr.dev/core/install.ps1'

  $port = 0
  if (-not [int]::TryParse($portSetting, [ref]$port) -or $port -lt 1 -or $port -gt 65535) {
    throw "HERDR_LINK_PORT=$portSetting is not a TCP port"
  }
  if ($port -eq 22) { throw "port 22 belongs to this computer's own SSH server; choose another" }

  $machineArch = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
  $arch = switch ($machineArch) {
    'AMD64' { 'amd64' }
    'ARM64' { 'arm64' }
    default { throw "no herdr-link build for $machineArch" }
  }
  $asset = "herdr-link-windows-$arch.exe"

  function Get-Sha256([string]$path) {
    $stream = [IO.File]::OpenRead($path)
    try {
      $hash = [Security.Cryptography.SHA256]::Create().ComputeHash($stream)
    } finally {
      $stream.Dispose()
    }
    -join ($hash | ForEach-Object { $_.ToString('x2') })
  }

  function Save-Url([string]$url, [string]$path) {
    if ($url -like 'file:*') {
      Copy-Item ([Uri]$url).LocalPath $path
    } else {
      Invoke-WebRequest -UseBasicParsing -Uri $url -OutFile $path
    }
  }

  $download = Join-Path ([IO.Path]::GetTempPath()) ("herdr-link-" + [Guid]::NewGuid())
  New-Item -ItemType Directory -Path $download | Out-Null
  try {
    Write-Host "Installing herdr-link $version for Windows ($arch)"
    Save-Url "$releaseUrl/checksums.txt" (Join-Path $download 'checksums.txt')
    Save-Url "$releaseUrl/$asset" (Join-Path $download $asset)
    $expected = Get-Content (Join-Path $download 'checksums.txt') |
      ForEach-Object { $fields = $_ -split '\s+'; if ($fields.Count -ge 2 -and $fields[1].TrimStart('*') -eq $asset) { $fields[0] } } |
      Select-Object -First 1
    if (-not $expected) { throw "checksums.txt has no entry for $asset" }
    if ((Get-Sha256 (Join-Path $download $asset)) -ne $expected) {
      throw "$asset doesn't match its checksum; nothing was installed"
    }

    New-Item -ItemType Directory -Force -Path $dir | Out-Null
    $link = Join-Path $dir 'herdr-link.exe'
    Get-ChildItem $dir -Filter 'herdr-link.old-*.exe' -ErrorAction SilentlyContinue |
      Remove-Item -Force -ErrorAction SilentlyContinue
    if ($env:HERDR_LINK_NO_SERVICE -ne '1') {
      Stop-ScheduledTask -TaskName $taskName -ErrorAction SilentlyContinue
      Get-CimInstance Win32_Process -Filter "Name = 'herdr-link.exe'" |
        Where-Object { $_.CommandLine -match '\sserve(\s|$)' } |
        ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }
    }
    if (Test-Path $link) {
      try {
        Remove-Item $link -Force
      } catch {
        Move-Item $link (Join-Path $dir ("herdr-link.old-" + [DateTime]::UtcNow.Ticks + ".exe"))
      }
    }
    Move-Item (Join-Path $download $asset) $link
  } finally {
    Remove-Item -Recurse -Force $download -ErrorAction SilentlyContinue
  }
  Write-Host "  - Downloaded $asset and checked it against checksums.txt"
  Write-Host "  - Installed $(& $link version) at $link"

  $core = Get-Command herdr-core -ErrorAction SilentlyContinue
  $installedCore = Join-Path $env:LOCALAPPDATA 'Programs\herdr-core\herdr-core.exe'
  if ($core -or (Test-Path $installedCore)) {
    Write-Host '  - herdr-core: already installed'
  } elseif ($env:HERDR_LINK_SKIP_CORE -eq '1') {
    Write-Host '  - herdr-core: not installed (HERDR_LINK_SKIP_CORE=1)'
  } else {
    $coreLog = Join-Path $env:LOCALAPPDATA 'herdr-link\herdr-core-install.log'
    New-Item -ItemType Directory -Force -Path (Split-Path $coreLog) | Out-Null
    $coreInstall = Start-Process -FilePath 'powershell' -NoNewWindow -Wait -PassThru `
      -ArgumentList '-NoProfile', '-ExecutionPolicy', 'Bypass', '-Command', "irm $coreInstaller | iex" `
      -RedirectStandardOutput $coreLog -RedirectStandardError "$coreLog.err"
    if ($coreInstall.ExitCode -eq 0) {
      Write-Host "  - herdr-core: installed from herdr.dev (its output: $coreLog)"
    } else {
      Write-Warning "herdr-core didn't install (see $coreLog and $coreLog.err). Install it from https://herdr.dev/core/, then run this again"
    }
  }

  if ($env:HERDR_LINK_NO_SERVICE -eq '1') {
    Write-Host "  - Not started at sign-in (HERDR_LINK_NO_SERVICE=1). To run it: `"$link`" serve --port $port"
    return
  }

  $log = Join-Path $env:LOCALAPPDATA 'herdr-link\herdr-link.log'
  $launcher = Join-Path $dir 'herdr-link.vbs'
  Set-Content -Path $launcher -Encoding Unicode -Value @(
    'Set shell = CreateObject("WScript.Shell")'
    'Do'
    "  shell.Run """"""$link"""" serve --port $port --log """"$log"""""", 0, True"
    '  WScript.Sleep 30000'
    'Loop'
  )
  $action = New-ScheduledTaskAction -Execute 'wscript.exe' -Argument "//B //NoLogo `"$launcher`""
  $trigger = New-ScheduledTaskTrigger -AtLogOn -User "$env:USERDOMAIN\$env:USERNAME"
  $principal = New-ScheduledTaskPrincipal -UserId "$env:USERDOMAIN\$env:USERNAME" -LogonType Interactive -RunLevel Limited
  $settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -StartWhenAvailable `
    -ExecutionTimeLimit ([TimeSpan]::Zero) -RestartCount 999 -RestartInterval (New-TimeSpan -Minutes 1) -Priority 5
  Register-ScheduledTask -TaskName $taskName -Action $action -Trigger $trigger -Principal $principal -Settings $settings `
    -Description 'herdr-link: your other devices reach herdr here over Tailscale' -Force | Out-Null
  Start-ScheduledTask -TaskName $taskName
  Write-Host "  - Runs at sign-in (scheduled task $taskName), port $port"
  Write-Host "  - Log: $log"
  Write-Host ''
  Write-Host 'Next:'
  Write-Host '  1. If Windows asks whether herdr-link may communicate on networks, allow it.'
  Write-Host "  2. In the herdr phone app, add this computer with port $port."
  Write-Host '  3. The herdr desktop app, if you want it here: https://herdr.dev/download/'
  Write-Host ''
}
